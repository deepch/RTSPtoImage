package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/av/relay"

	"github.com/deepch/RTSPtoImage/internal/fixture"
)

// source is a fake relay.Source that loops the fixture in real time.
type source struct {
	f       fixture.Clip
	packets chan *av.Packet
	signals chan int
	done    chan struct{}
	once    sync.Once
}

func newSource(f fixture.Clip) *source {
	s := &source{f: f, packets: make(chan *av.Packet), signals: make(chan int), done: make(chan struct{})}
	go func() {
		var offset time.Duration
		start := time.Now()
		for {
			for _, p := range f.Packets {
				p := p
				p.Time += offset
				// fast: 4x real time
				if d := time.Until(start.Add(p.Time / 4)); d > 0 {
					select {
					case <-time.After(d):
					case <-s.done:
						return
					}
				}
				select {
				case s.packets <- &p:
				case <-s.done:
					return
				}
			}
			offset += 12 * 40 * time.Millisecond
		}
	}()
	return s
}
func (s *source) Codecs() []av.CodecData     { return s.f.Codecs }
func (s *source) Packets() <-chan *av.Packet { return s.packets }
func (s *source) Signals() <-chan int        { return s.signals }
func (s *source) Close()                     { s.once.Do(func() { close(s.done) }) }

type env struct {
	t     *testing.T
	srv   *httptest.Server
	hub   *relay.Hub
	s     *Server
	dials *atomic.Int32
}

func newEnv(t *testing.T, opts Options, streams map[string]relay.Config) *env {
	t.Helper()
	return newEnvClip(t, opts, streams, fixture.Load(t, false))
}

func newEnvClip(t *testing.T, opts Options, streams map[string]relay.Config, f fixture.Clip) *env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dials := new(atomic.Int32)
	hub := relay.NewHub(ctx, relay.Options{
		Dial: func(cfg relay.Config) (relay.Source, error) {
			dials.Add(1)
			if strings.Contains(cfg.URL, "offline") {
				return nil, errors.New("dial tcp: connection refused")
			}
			return newSource(f), nil
		},
		RetryDelay:   20 * time.Millisecond,
		CodecTimeout: 300 * time.Millisecond,
		IdleTimeout:  200 * time.Millisecond,
		Logf:         t.Logf,
	})
	for name, c := range streams {
		if err := hub.Add(name, c); err != nil {
			t.Fatal(err)
		}
	}
	if opts.Web == nil {
		opts.Web = os.DirFS("../../web")
	}
	if opts.Default.FPS == 0 {
		opts.Default.FPS = 25
	}
	s, err := New(ctx, hub, opts)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s)
	t.Cleanup(func() {
		srv.Close()
		cancel()
		s.Wait()
		hub.Wait()
	})
	return &env{t: t, srv: srv, hub: hub, s: s, dials: dials}
}

func (e *env) get(path string) (int, string, http.Header) {
	e.t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Get(e.srv.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

// parts reads n pictures from an MJPEG response.
func (e *env) parts(path string, n int) []image.Image {
	e.t.Helper()
	res, err := http.Get(e.srv.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		e.t.Fatalf("%s: %d %s", path, res.StatusCode, b)
	}
	_, params, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || params["boundary"] == "" {
		e.t.Fatalf("Content-Type %q", res.Header.Get("Content-Type"))
	}
	mr := multipart.NewReader(res.Body, params["boundary"])
	var out []image.Image
	for len(out) < n {
		p, err := mr.NextPart()
		if err != nil {
			e.t.Fatal(err)
		}
		if p.Header.Get("Content-Type") != "image/jpeg" || p.Header.Get("Content-Length") == "" {
			e.t.Fatalf("part header %v", p.Header)
		}
		img, err := jpeg.Decode(p)
		if err != nil {
			e.t.Fatal(err)
		}
		out = append(out, img)
	}
	return out
}

func (e *env) jpeg(path string) image.Image {
	e.t.Helper()
	code, body, h := e.get(path)
	if code != http.StatusOK || h.Get("Content-Type") != "image/jpeg" {
		e.t.Fatalf("%s: %d %s", path, code, body)
	}
	img, err := jpeg.Decode(strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	return img
}

func TestMJPEG(t *testing.T) {
	e := newEnv(t, Options{}, map[string]relay.Config{"cam": {URL: "rtsp://cam/1"}})
	start := time.Now()
	imgs := e.parts("/stream/mjpeg/cam", 5)
	if b := imgs[0].Bounds(); b.Dx() < 64 || b.Dy() < 64 {
		t.Fatalf("picture %v", b)
	}
	t.Logf("5 pictures in %v", time.Since(start))
	// the address of earlier versions
	e.parts("/play/mjpeg/cam", 1)
}

func TestSnapshot(t *testing.T) {
	for _, h265 := range []bool{false, true} {
		e := newEnvClip(t, Options{}, map[string]relay.Config{"cam": {URL: "rtsp://cam/1", OnDemand: true}}, fixture.Load(t, h265))
		img := e.jpeg("/stream/snapshot/cam")
		if b := img.Bounds(); b.Dx() < 64 {
			t.Fatalf("h265 %v: picture %v", h265, b)
		}
		e.jpeg("/snapshot/cam")
	}
}

func TestErrors(t *testing.T) {
	e := newEnv(t, Options{}, map[string]relay.Config{"down": {URL: "rtsp://offline/1"}})
	for _, p := range []string{"/stream/mjpeg/nope", "/stream/snapshot/nope", "/stream/poster/nope"} {
		if code, _, _ := e.get(p); code != http.StatusNotFound {
			t.Errorf("%s: %d", p, code)
		}
	}
	code, body, _ := e.get("/stream/snapshot/down")
	if code != http.StatusBadGateway || !strings.Contains(body, "connection refused") {
		t.Errorf("offline camera: %d %s", code, body)
	}
	// answered from memory, without dialing again
	n := e.dials.Load()
	if code, _, _ := e.get("/stream/mjpeg/down"); code != http.StatusBadGateway || e.dials.Load() > n+1 {
		t.Errorf("cached error: %d, %d more dials", code, e.dials.Load()-n)
	}
	if code, _, _ := e.get("/stream/url"); code != http.StatusBadRequest {
		t.Errorf("no url: %d", code)
	}
}

func TestNoVideo(t *testing.T) {
	a, ap := fixture.AAC(t)
	for i := range ap {
		ap[i].Idx = 0
	}
	e := newEnvClip(t, Options{}, map[string]relay.Config{"radio": {URL: "rtsp://cam/1"}}, fixture.Clip{Codecs: []av.CodecData{a}, Packets: ap})
	if code, body, _ := e.get("/stream/snapshot/radio"); code != http.StatusUnsupportedMediaType && code != http.StatusBadGateway {
		t.Errorf("audio only: %d %s", code, body)
	}
}

func TestByURL(t *testing.T) {
	e := newEnv(t, Options{}, nil)
	code, body, _ := e.get("/stream/url?url=rtsp%3A%2F%2Fuser%3Apass%40cam%2F9")
	var res struct{ MJPEG, Snapshot string }
	if code != 200 || json.Unmarshal([]byte(body), &res) != nil || !strings.HasPrefix(res.MJPEG, "/stream/mjpeg/url-") {
		t.Fatalf("/stream/url: %d %s", code, body)
	}
	if strings.Contains(body, "pass") {
		t.Errorf("credentials in the addresses: %s", body)
	}
	e.parts(res.MJPEG, 2)
	e.jpeg(res.Snapshot)
	if _, list, _ := e.get("/streams"); list != "[]\n" {
		t.Errorf("/streams = %s", list)
	}
}

func TestPoster(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cam.jpg")
	e := newEnv(t, Options{Streams: map[string]StreamOptions{"cam": {Poster: path, Background: true}}},
		map[string]relay.Config{"cam": {URL: "rtsp://cam/1"}, "other": {URL: "rtsp://cam/2"}})
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil {
			if _, err := jpeg.Decode(bytes.NewReader(b)); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no poster")
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.jpeg("/stream/poster/cam")
	if code, _, _ := e.get("/stream/poster/other"); code != http.StatusNotFound {
		t.Errorf("stream without poster: %d", code)
	}
	// the background session keeps running without viewers
	time.Sleep(300 * time.Millisecond)
	if n := e.s.sessions.count(); n != 1 {
		t.Errorf("%d sessions", n)
	}
	var list []StreamInfo
	_, body, _ := e.get("/streams")
	if json.Unmarshal([]byte(body), &list) != nil || len(list) != 2 || list[0].Poster != "/stream/poster/cam" || list[1].Poster != "" {
		t.Errorf("/streams = %s", body)
	}
}

func TestSessionStopsWhenIdle(t *testing.T) {
	e := newEnv(t, Options{IdleTimeout: 300 * time.Millisecond}, map[string]relay.Config{"lazy": {URL: "rtsp://cam/1", OnDemand: true}})
	e.jpeg("/stream/snapshot/lazy")
	if n := e.s.sessions.count(); n != 1 {
		t.Fatalf("%d sessions", n)
	}
	deadline := time.Now().Add(5 * time.Second)
	for e.s.sessions.count() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("session still running without requests")
		}
		time.Sleep(50 * time.Millisecond)
	}
	st, _ := e.hub.Get("lazy")
	for st.Running() {
		if time.Now().After(deadline) {
			t.Fatal("on-demand camera still connected")
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.jpeg("/stream/snapshot/lazy")
}

// An MJPEG viewer keeps the session alive past the idle timeout.
func TestViewerKeepsSession(t *testing.T) {
	e := newEnv(t, Options{IdleTimeout: 200 * time.Millisecond}, map[string]relay.Config{"cam": {URL: "rtsp://cam/1", OnDemand: true}})
	res, err := http.Get(e.srv.URL + "/stream/mjpeg/cam")
	if err != nil {
		t.Fatal(err)
	}
	go io.Copy(io.Discard, res.Body)
	time.Sleep(700 * time.Millisecond)
	if n := e.s.sessions.count(); n != 1 {
		t.Fatalf("%d sessions while watched", n)
	}
	res.Body.Close()
}

func TestPages(t *testing.T) {
	e := newEnv(t, Options{}, map[string]relay.Config{
		"b": {URL: "rtsp://cam/1", OnDemand: true},
		"a": {URL: "rtsp://cam/2", OnDemand: true},
	})
	if code, _, h := e.get("/"); code != http.StatusFound || h.Get("Location") != "/stream/player/a" {
		t.Errorf("/ -> %d %s", code, h.Get("Location"))
	}
	if code, _, h := e.get("/player/b"); code != http.StatusFound || h.Get("Location") != "/stream/player/b" {
		t.Errorf("legacy player -> %d %s", code, h.Get("Location"))
	}
	for path, want := range map[string]string{
		"/stream/player/a":         `window.MJPEG = "/stream/mjpeg/a"`,
		"/stream/player/a?embed=1": "overflow-hidden",
		"/?url=rtsp%3A%2F%2Fx%2F1": `window.RTSP_URL = "rtsp://x/1"`,
		"/grid":                    `/stream/player/b?embed=1`,
		"/static/js/app.js":        "multipart",
		"/static/css/app.css":      "tailwindcss",
	} {
		code, body, _ := e.get(path)
		if code != http.StatusOK || !strings.Contains(body, want) {
			t.Errorf("%s: %d, no %q", path, code, want)
		}
	}
	if code, _, _ := e.get("/stream/player/nope"); code != http.StatusNotFound {
		t.Errorf("unknown player: %d", code)
	}
	var list []StreamInfo
	_, body, _ := e.get("/streams")
	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list) != 2 || list[0].MJPEG != "/stream/mjpeg/a" || list[0].Snapshot != "/stream/snapshot/a" {
		t.Errorf("/streams = %s", body)
	}
}

func TestCORS(t *testing.T) {
	e := newEnv(t, Options{CORSOrigins: []string{"https://app.example"}}, map[string]relay.Config{"cam": {URL: "rtsp://cam/1"}})
	for origin, want := range map[string]string{"https://app.example": "https://app.example", "https://evil.example": ""} {
		req, _ := http.NewRequest(http.MethodGet, e.srv.URL+"/streams", nil)
		req.Header.Set("Origin", origin)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got := res.Header.Get("Access-Control-Allow-Origin"); got != want {
			t.Errorf("origin %s: Allow-Origin %q", origin, got)
		}
	}
	e2 := newEnv(t, Options{}, nil)
	_, _, h := e2.get("/streams")
	if h.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("default CORS: %v", h)
	}
}

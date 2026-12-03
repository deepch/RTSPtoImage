package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestIndexRendersStreams(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"yard": {viewers: map[string]chan []byte{}},
		"gate": {viewers: map[string]chan []byte{}},
	}})
	body := getPage(t, "/")
	if !strings.Contains(body, `class="active">gate</a>`) {
		t.Fatalf("first stream should be active:\n%s", body)
	}
	if !strings.Contains(body, `href="/player/yard"`) || !strings.Contains(body, "/play/mjpeg/gate") {
		t.Fatalf("links missing:\n%s", body)
	}
	if strings.Contains(body, "bootstrap") || strings.Contains(body, "jquery") {
		t.Fatal("page still pulls in the old static kit")
	}
	if strings.Contains(body, `width="800"`) || strings.Contains(body, `height="600"`) {
		t.Fatal("picture is forced into a fixed box")
	}
	if !strings.Contains(body, "object-fit: contain") {
		t.Fatal("picture can be stretched to its box")
	}

	one := getPage(t, "/player/yard")
	if !strings.Contains(one, `class="active">yard</a>`) || !strings.Contains(one, "Live view of yard") {
		t.Fatalf("player page:\n%s", one)
	}
	if !strings.Contains(one, "Waiting for a frame.") || !strings.Contains(one, "naturalWidth") {
		t.Fatalf("waiting state:\n%s", one)
	}

	missing := getPage(t, "/player/nope")
	if !strings.Contains(missing, "nope is not in config.json") {
		t.Fatalf("unknown stream:\n%s", missing)
	}
}

func TestIndexEscapesStreamName(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		`<img src=x>`: {viewers: map[string]chan []byte{}},
	}})
	body := getPage(t, "/")
	if strings.Contains(body, "<img src=x>") {
		t.Fatalf("stream name was not escaped:\n%s", body)
	}
	if !strings.Contains(body, "&lt;img src=x&gt;") {
		t.Fatalf("escaped name missing:\n%s", body)
	}
}

func TestIndexEmpty(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{}})
	body := getPage(t, "/")
	if !strings.Contains(body, "No cameras yet") || !strings.Contains(body, "no streams") {
		t.Fatalf("empty page:\n%s", body)
	}
}

func TestDebugRouterStillServesThePage(t *testing.T) {
	useConfig(t, &ConfigST{Server: ServerST{Debug: true}, Streams: map[string]StreamST{}})
	t.Cleanup(func() { gin.SetMode(gin.ReleaseMode) })
	body := getPage(t, "/")
	if !strings.Contains(body, "No cameras yet") {
		t.Fatalf("debug page:\n%s", body)
	}
}

func TestMJPEGIdleAndClosedViewer(t *testing.T) {
	prevIdle, prevTick := mjpegIdle, idleTick
	mjpegIdle = 20 * time.Millisecond
	idleTick = 5 * time.Millisecond
	t.Cleanup(func() { mjpegIdle, idleTick = prevIdle, prevTick })
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {viewers: map[string]chan []byte{}},
	}})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/play/mjpeg/cam", nil)
	testRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("idle status %d", rec.Code)
	}

	mjpegIdle = time.Second
	idleTick = time.Hour
	go func() {
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			Config.mutex.Lock()
			for _, ch := range Config.Streams["cam"].viewers {
				close(ch)
				Config.mutex.Unlock()
				return
			}
			Config.mutex.Unlock()
			time.Sleep(5 * time.Millisecond)
		}
	}()
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/play/mjpeg/cam", nil)
	testRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("closed status %d", rec.Code)
	}
}

func TestMJPEGWriteError(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {viewers: map[string]chan []byte{}},
	}})
	go func() {
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if Config.HasViewer("cam") {
				Config.Broadcast("cam", []byte{1, 2, 3})
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	w := &failResponse{header: http.Header{}}
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/play/mjpeg/cam", nil)
	c.Params = gin.Params{{Key: "suuid", Value: "cam"}}
	playMJPEG(c)
	if !w.failed {
		t.Fatal("writer error was ignored")
	}
}

func TestSnapshotArrivesAndCancel(t *testing.T) {
	prevWait, prevTick := snapshotWait, snapshotTick
	snapshotWait = time.Second
	snapshotTick = 5 * time.Millisecond
	t.Cleanup(func() { snapshotWait, snapshotTick = prevWait, prevTick })
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {viewers: map[string]chan []byte{}},
	}})

	go func() {
		time.Sleep(20 * time.Millisecond)
		Config.Broadcast("cam", []byte{0xff, 0xd8, 0xff, 0xd9})
	}()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/snapshot/cam", nil)
	testRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "\xff\xd8") {
		t.Fatalf("snapshot %d %q", rec.Code, rec.Body.String())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/snapshot/cam", nil).WithContext(ctx)
	Config.Streams["cam"] = StreamST{viewers: map[string]chan []byte{}}
	testRouter().ServeHTTP(rec, req)
	if rec.Body.Len() != 0 {
		t.Fatalf("cancelled snapshot wrote %q", rec.Body.String())
	}
}

func TestFlushAndWriteMJPEGError(t *testing.T) {
	flush(httptest.NewRecorder())
	flush(plainWriter{})
	err := writeMJPEG(failWriter{}, []byte("jpeg"))
	if err == nil {
		t.Fatal("expected write error")
	}
}

func getPage(t *testing.T, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	newRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s status %d", path, rec.Code)
	}
	return rec.Body.String()
}

type failResponse struct {
	header http.Header
	failed bool
	code   int
}

func (f *failResponse) Header() http.Header  { return f.header }
func (f *failResponse) WriteHeader(code int) { f.code = code }
func (f *failResponse) Write([]byte) (int, error) {
	f.failed = true
	return 0, errors.New("client gone")
}

type plainWriter struct{}

func (plainWriter) Header() http.Header       { return http.Header{} }
func (plainWriter) Write([]byte) (int, error) { return 0, nil }
func (plainWriter) WriteHeader(int)           {}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

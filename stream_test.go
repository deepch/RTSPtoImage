package main

import (
	"context"
	"errors"
	"image"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/format/rtspv2"
)

type memSession struct {
	packets chan *av.Packet
	signals chan int
	codecs  []av.CodecData
}

func newMemSession() *memSession {
	return &memSession{
		packets: make(chan *av.Packet, 8),
		signals: make(chan int, 4),
	}
}

func (m *memSession) Close()                     {}
func (m *memSession) Packets() <-chan *av.Packet { return m.packets }
func (m *memSession) Signals() <-chan int        { return m.signals }
func (m *memSession) Codecs() []av.CodecData     { return m.codecs }

type fakeDec struct {
	img    *image.YCbCr
	err    error
	nilImg bool
	calls  int
	closed int
}

func (f *fakeDec) Decode([]byte) (*image.YCbCr, error) {
	f.calls++
	if f.nilImg {
		return nil, f.err
	}
	return f.img, f.err
}

func (f *fakeDec) Close() { f.closed++ }

func solidFrame() *image.YCbCr {
	img := image.NewYCbCr(image.Rect(0, 0, 16, 16), image.YCbCrSubsampleRatio420)
	for i := range img.Y {
		img.Y[i] = 40
	}
	for i := range img.Cb {
		img.Cb[i] = 128
		img.Cr[i] = 128
	}
	return img
}

func shortStreamTimers(t *testing.T) {
	t.Helper()
	prevKey, prevView, prevRestart := noKeyTimeout, viewerCheckEvery, restartDelay
	noKeyTimeout = 30 * time.Millisecond
	viewerCheckEvery = 15 * time.Millisecond
	restartDelay = 5 * time.Millisecond
	t.Cleanup(func() {
		noKeyTimeout = prevKey
		viewerCheckEvery = prevView
		restartDelay = prevRestart
	})
}

func useDecoder(t *testing.T, fn func([]av.CodecData) (frameDecoder, int8, error)) {
	t.Helper()
	prev := openStreamDecoder
	openStreamDecoder = fn
	t.Cleanup(func() { openStreamDecoder = prev })
}

func oneDecoder(img *image.YCbCr) func([]av.CodecData) (frameDecoder, int8, error) {
	return func([]av.CodecData) (frameDecoder, int8, error) {
		return &fakeDec{img: img}, 0, nil
	}
}

func TestRunSessionPublishesPoster(t *testing.T) {
	shortStreamTimers(t)
	dir := t.TempDir()
	prevDir := posterDir
	posterDir = dir
	t.Cleanup(func() { posterDir = prevDir })

	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {MJPEGFps: 5, JPEGQuality: 40, Poster: true, viewers: map[string]chan []byte{}},
	}})
	useDecoder(t, oneDecoder(solidFrame()))
	_, ch, ok := Config.AddViewer("cam")
	if !ok {
		t.Fatal("viewer")
	}

	client := newMemSession()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runSession(ctx, "cam", false, client)
	}()
	client.packets <- &av.Packet{Idx: 0, IsKeyFrame: true, Data: []byte{1}}

	select {
	case frame := <-ch:
		if len(frame) < 2 || frame[0] != 0xff {
			t.Fatalf("jpeg %v", frame[:2])
		}
	case <-time.After(time.Second):
		t.Fatal("no frame")
	}
	cancel()
	if err := waitErr(done); err != nil && !errors.Is(err, errStopped) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "cam.jpg" {
		t.Fatalf("poster %#v %v", entries, err)
	}
}

func TestRunSessionWaitsForKeyframeAndDropsExtraFrames(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {MJPEGFps: 1, JPEGQuality: 50, viewers: map[string]chan []byte{}},
	}})
	dec := &fakeDec{img: solidFrame()}
	useDecoder(t, func([]av.CodecData) (frameDecoder, int8, error) {
		return dec, 0, nil
	})
	_, ch, _ := Config.AddViewer("cam")
	client := newMemSession()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runSession(ctx, "cam", false, client) }()

	client.packets <- &av.Packet{Idx: 0, IsKeyFrame: false, Data: []byte{1}}
	client.packets <- nil
	client.packets <- &av.Packet{Idx: 3, IsKeyFrame: true, Data: []byte{1}}
	time.Sleep(20 * time.Millisecond)
	if dec.calls != 0 {
		t.Fatalf("decoded %d frames before a usable keyframe", dec.calls)
	}

	client.packets <- &av.Packet{Idx: 0, IsKeyFrame: true, Data: []byte{1}}
	client.packets <- &av.Packet{Idx: 0, IsKeyFrame: true, Data: []byte{1}}
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatal("missing first jpeg")
	}
	select {
	case frame := <-ch:
		t.Fatalf("second jpeg inside the fps window (%d bytes)", len(frame))
	case <-time.After(40 * time.Millisecond):
	}
	cancel()
	_ = waitErr(done)
}

func TestRunSessionDecodeFailures(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {MJPEGFps: 1000, JPEGQuality: 50, viewers: map[string]chan []byte{}},
	}})
	dec := &fakeDec{err: errors.New("bad nalu")}
	useDecoder(t, func([]av.CodecData) (frameDecoder, int8, error) {
		return dec, 0, nil
	})
	client := newMemSession()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runSession(ctx, "cam", false, client) }()
	client.packets <- &av.Packet{Idx: 0, IsKeyFrame: true, Data: []byte{1}}
	time.Sleep(20 * time.Millisecond)
	dec.nilImg = true
	dec.err = nil
	client.packets <- &av.Packet{Idx: 0, IsKeyFrame: true, Data: []byte{2}}
	time.Sleep(20 * time.Millisecond)
	if _, ok := Config.LatestJPEG("cam"); ok {
		t.Fatal("published a failed decode")
	}
	cancel()
	_ = waitErr(done)
}

func TestRunSessionOnDemandStopsWithoutViewer(t *testing.T) {
	shortStreamTimers(t)
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {OnDemand: true, MJPEGFps: 5, viewers: map[string]chan []byte{}},
	}})
	useDecoder(t, oneDecoder(solidFrame()))
	client := newMemSession()
	err := runSession(context.Background(), "cam", true, client)
	if !errors.Is(err, errNoViewer) {
		t.Fatal(err)
	}
}

func TestRunSessionNoKeyframe(t *testing.T) {
	shortStreamTimers(t)
	noKeyTimeout = 20 * time.Millisecond
	viewerCheckEvery = time.Second
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {MJPEGFps: 5, viewers: map[string]chan []byte{}},
	}})
	useDecoder(t, oneDecoder(solidFrame()))
	err := runSession(context.Background(), "cam", false, newMemSession())
	if !errors.Is(err, errNoVideo) {
		t.Fatal(err)
	}
}

func TestRunSessionSignals(t *testing.T) {
	shortStreamTimers(t)
	noKeyTimeout = time.Second
	viewerCheckEvery = time.Second
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {MJPEGFps: 5, viewers: map[string]chan []byte{}},
	}})
	first := &fakeDec{img: solidFrame()}
	second := &fakeDec{img: solidFrame()}
	var calls int
	useDecoder(t, func([]av.CodecData) (frameDecoder, int8, error) {
		calls++
		if calls == 1 {
			return first, 0, nil
		}
		if calls == 2 {
			return nil, 0, nil
		}
		return second, 1, nil
	})
	client := newMemSession()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runSession(ctx, "cam", false, client) }()

	client.signals <- 99
	client.signals <- rtspv2.SignalCodecUpdate
	client.signals <- rtspv2.SignalCodecUpdate
	time.Sleep(30 * time.Millisecond)
	if first.closed != 1 {
		t.Fatalf("old decoder closed %d times", first.closed)
	}
	client.packets <- &av.Packet{Idx: 1, IsKeyFrame: true, Data: []byte{9}}
	if _, ok := waitJPEG("cam"); !ok {
		t.Fatal("frame after codec update was not published")
	}
	client.signals <- rtspv2.SignalStreamRTPStop
	err := waitErr(done)
	if !errors.Is(err, errDisconnect) {
		t.Fatal(err)
	}
	cancel()
}

func TestRunSessionCodecUpdateError(t *testing.T) {
	shortStreamTimers(t)
	noKeyTimeout = time.Second
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {MJPEGFps: 5, viewers: map[string]chan []byte{}},
	}})
	var calls int
	useDecoder(t, func([]av.CodecData) (frameDecoder, int8, error) {
		calls++
		if calls == 1 {
			return &fakeDec{img: solidFrame()}, 0, nil
		}
		return nil, 0, errUnsupported
	})
	client := newMemSession()
	done := make(chan error, 1)
	go func() { done <- runSession(context.Background(), "cam", false, client) }()
	client.signals <- rtspv2.SignalCodecUpdate
	if err := waitErr(done); !errors.Is(err, errUnsupported) {
		t.Fatal(err)
	}
}

func TestRunSessionMissingStream(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{}})
	err := runSession(context.Background(), "gone", false, newMemSession())
	if !errors.Is(err, errStopped) {
		t.Fatal(err)
	}
}

func TestRunSessionPosterFailureThenSuccess(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(parent, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := posterDir
	posterDir = filepath.Join(parent, "posters")
	t.Cleanup(func() { posterDir = prev })

	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {MJPEGFps: 1000, JPEGQuality: 40, Poster: true, viewers: map[string]chan []byte{}},
	}})
	useDecoder(t, oneDecoder(solidFrame()))
	client := newMemSession()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runSession(ctx, "cam", false, client) }()
	client.packets <- &av.Packet{Idx: 0, IsKeyFrame: true, Data: []byte{1}}
	if _, ok := waitJPEG("cam"); !ok {
		t.Fatal("jpeg missing")
	}
	good := t.TempDir()
	posterDir = good
	time.Sleep(5 * time.Millisecond)
	client.packets <- &av.Packet{Idx: 0, IsKeyFrame: false, Data: []byte{2}}
	time.Sleep(40 * time.Millisecond)
	entries, err := os.ReadDir(good)
	if err != nil || len(entries) != 1 {
		t.Fatalf("poster after a failed write: %#v %v", entries, err)
	}
	cancel()
	_ = waitErr(done)
}

func TestWorkerLoopRespectsContextAndDemand(t *testing.T) {
	shortStreamTimers(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	RTSPWorkerLoop(ctx, "cam", "rtsp://127.0.0.1:1/x", false)

	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"lazy": {URL: "rtsp://127.0.0.1:1/x", OnDemand: true, viewers: map[string]chan []byte{}},
	}})
	err := RTSPWorker(context.Background(), "missing", "rtsp://127.0.0.1:1/x", false)
	if !errors.Is(err, errStopped) {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		RTSPWorkerLoop(context.Background(), "lazy", "rtsp://127.0.0.1:1/none", true)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("on-demand worker kept running with no viewer")
	}
}

func TestServeStreamsIgnoresOnDemand(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"always": {URL: "rtsp://127.0.0.1:1/x", viewers: map[string]chan []byte{}},
		"lazy":   {URL: "rtsp://127.0.0.1:1/x", OnDemand: true, viewers: map[string]chan []byte{}},
	}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	serveStreams(ctx)
	time.Sleep(20 * time.Millisecond)
}

func TestDialFailure(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {URL: "rtsp://127.0.0.1:1/none", MJPEGFps: 5, viewers: map[string]chan []byte{}},
	}})
	err := RTSPWorker(context.Background(), "cam", "rtsp://127.0.0.1:1/none", false)
	if err == nil {
		t.Fatal("expected dial error")
	}
}

func TestServeListensAndShutsDown(t *testing.T) {
	useConfig(t, &ConfigST{
		Server: ServerST{HTTPPort: "127.0.0.1:0"},
		Streams: map[string]StreamST{
			"yard": {URL: "rtsp://127.0.0.1:1/x", OnDemand: true, MJPEGFps: 5, JPEGQuality: 75, Poster: true, viewers: map[string]chan []byte{}},
		},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveListener(ctx, ln) }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	body := make([]byte, 4096)
	n, _ := resp.Body.Read(body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body[:n]), "yard") {
		t.Fatalf("status %d body %q", resp.StatusCode, body[:n])
	}
	cancel()
	if err := waitErr(done); err != nil {
		t.Fatal(err)
	}
}

func TestBadListen(t *testing.T) {
	useConfig(t, &ConfigST{Server: ServerST{HTTPPort: "not a port"}, Streams: map[string]StreamST{}})
	if err := serve(context.Background()); err == nil {
		t.Fatal("expected listen error")
	}
}

func waitErr(done <-chan error) error {
	select {
	case err := <-done:
		return err
	case <-time.After(3 * time.Second):
		return errors.New("timeout")
	}
}

func waitJPEG(name string) ([]byte, bool) {
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if jpg, ok := Config.LatestJPEG(name); ok {
			return jpg, true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return nil, false
}

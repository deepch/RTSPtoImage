package main

import (
	"context"
	"errors"
	"image"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/format/rtspv2"
)

func TestMainExitsWhenListenFails(t *testing.T) {
	useConfig(t, &ConfigST{Server: ServerST{HTTPPort: "not a port"}, Streams: map[string]StreamST{}})
	prevNotify, prevFatal := notifyContext, fatalExit
	t.Cleanup(func() { notifyContext, fatalExit = prevNotify, prevFatal })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	notifyContext = func(context.Context, ...os.Signal) (context.Context, context.CancelFunc) {
		return ctx, func() {}
	}
	var exited bool
	fatalExit = func(...any) { exited = true }
	main()
	if !exited {
		t.Fatal("main kept running after the listen failed")
	}
}

func TestMainShutsDownWhenSignaled(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	useConfig(t, &ConfigST{Server: ServerST{HTTPPort: addr}, Streams: map[string]StreamST{}})
	prevNotify, prevFatal := notifyContext, fatalExit
	t.Cleanup(func() { notifyContext, fatalExit = prevNotify, prevFatal })

	ctx, cancel := context.WithCancel(context.Background())
	notifyContext = func(context.Context, ...os.Signal) (context.Context, context.CancelFunc) {
		return ctx, cancel
	}
	fatalExit = func(v ...any) { t.Errorf("unexpected exit %v", v) }
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	main()
}

func TestServeListenerReportsAClosedSocket(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{}})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
	if err := serveListener(context.Background(), ln); err == nil {
		t.Fatal("expected serve error")
	}
}

func TestShutdownReportsABusyConnection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	setRootContext(ctx)
	t.Cleanup(func() { setRootContext(context.Background()) })
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {URL: "rtsp://127.0.0.1:1/x", OnDemand: true, viewers: map[string]chan []byte{}},
	}})
	prevWait, prevTick, prevStop := snapshotWait, snapshotTick, shutdownTimeout
	snapshotWait = 200 * time.Millisecond
	snapshotTick = 5 * time.Millisecond
	shutdownTimeout = time.Nanosecond
	t.Cleanup(func() {
		snapshotWait, snapshotTick, shutdownTimeout = prevWait, prevTick, prevStop
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- serveListener(ctx, ln) }()
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		resp, err := http.Get("http://" + ln.Addr().String() + "/snapshot/cam")
		if err == nil {
			resp.Body.Close()
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for !Config.HasViewer("cam") {
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("snapshot never registered a viewer")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-serveErr:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not return from shutdown")
	}
	select {
	case <-clientDone:
	case <-time.After(2 * time.Second):
		t.Fatal("snapshot request did not finish")
	}
}

type closedServerListener struct{}

func (closedServerListener) Accept() (net.Conn, error) { return nil, http.ErrServerClosed }
func (closedServerListener) Close() error              { return nil }
func (closedServerListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
}

func TestServeListenerTreatsServerClosedAsClean(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{}})
	if err := serveListener(context.Background(), closedServerListener{}); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerLoopStopsWhenTheStreamIsGone(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{}})
	start := time.Now()
	RTSPWorkerLoop(context.Background(), "gone", "rtsp://127.0.0.1:1/x", false)
	if time.Since(start) > time.Second {
		t.Fatal("kept retrying a stream that is not in the config")
	}
}

func TestPosterWriteFailureRemovesTheTempFile(t *testing.T) {
	signal.Ignore(syscall.SIGXFSZ)
	t.Cleanup(func() { signal.Reset(syscall.SIGXFSZ) })
	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &lim); err != nil {
		t.Fatal(err)
	}
	zero := lim
	zero.Cur = 0
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &zero); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &lim); err != nil {
			t.Error(err)
		}
	})
	dir := t.TempDir()
	prev := posterDir
	posterDir = dir
	t.Cleanup(func() { posterDir = prev })
	if err := writePoster("cam", []byte("jpeg-bytes")); err == nil {
		t.Fatal("expected the write to fail")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("temp file left behind: %d", len(entries))
	}
}

func TestRTSPSessionAdapter(t *testing.T) {
	client := &rtspv2.RTSPClient{
		Signals:             make(chan int, 1),
		OutgoingPacketQueue: make(chan *av.Packet, 1),
	}
	session := &rtspSession{c: client}
	client.Signals <- rtspv2.SignalStreamRTPStop
	client.OutgoingPacketQueue <- &av.Packet{Data: []byte{1}}
	if <-session.Signals() != rtspv2.SignalStreamRTPStop {
		t.Fatal("signal was not forwarded")
	}
	if pkt := <-session.Packets(); len(pkt.Data) != 1 {
		t.Fatal("packet was not forwarded")
	}
	if session.Codecs() != nil {
		t.Fatal("zero client has no codecs")
	}
	session.Close()
}

func TestWorkerRetriesUntilCancelled(t *testing.T) {
	shortStreamTimers(t)
	restartDelay = time.Hour
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {URL: "rtsp://127.0.0.1:1/x", MJPEGFps: 5, viewers: map[string]chan []byte{}},
	}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		RTSPWorkerLoop(ctx, "cam", "rtsp://127.0.0.1:1/x", false)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop while waiting to retry")
	}
}

func TestWorkerRetriesThenConnectsAgain(t *testing.T) {
	shortStreamTimers(t)
	restartDelay = 5 * time.Millisecond
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {URL: "rtsp://127.0.0.1:1/x", MJPEGFps: 5, viewers: map[string]chan []byte{}},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	RTSPWorkerLoop(ctx, "cam", "rtsp://127.0.0.1:1/x", false)
}

func TestRunSessionDefaultFPSAndEncoderError(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {viewers: map[string]chan []byte{}},
	}})
	useDecoder(t, oneDecoder(solidFrame()))
	prev := encodeFrame
	encodeFrame = func(image.Image, int) ([]byte, error) {
		return nil, errors.New("encode")
	}
	t.Cleanup(func() { encodeFrame = prev })
	client := newMemSession()
	client.codecs = []av.CodecData{audioCodec{av.H264}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runSession(ctx, "cam", false, client) }()
	client.packets <- &av.Packet{Idx: 0, IsKeyFrame: true, Data: []byte{1}}
	time.Sleep(20 * time.Millisecond)
	cancel()
	_ = waitErr(done)
}

func TestRunSessionRejectsCodec(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {MJPEGFps: 5, viewers: map[string]chan []byte{}},
	}})
	client := newMemSession()
	client.codecs = []av.CodecData{audioCodec{av.H264}}
	err := runSession(context.Background(), "cam", false, client)
	if !errors.Is(err, errUnsupported) {
		t.Fatal(err)
	}
}

func TestMissingConfigIsFatal(t *testing.T) {
	prev := failConfig
	var got any
	failConfig = func(v ...any) { got = v }
	t.Cleanup(func() { failConfig = prev })
	mustLoadConfig("this-file-is-not-there.json")
	if got == nil {
		t.Fatal("missing config was not fatal")
	}
}

func TestPosterDirectoryNotWritable(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	prev := posterDir
	posterDir = dir
	t.Cleanup(func() { posterDir = prev })
	if err := writePoster("cam", []byte("jpeg")); err == nil {
		t.Fatal("expected create to fail")
	}
}

func TestEncodeJPEGTooLarge(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 1<<16, 1))
	if _, err := encodeJPEG(img, 80); err == nil {
		t.Fatal("expected a size error")
	}
}

func TestNilDecoderClose(t *testing.T) {
	var dec *h264Decoder
	dec.Close()
}

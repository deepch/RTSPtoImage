package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadConfigEdges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	body := []byte(`{"server":{"http_port":":9"},"streams":{"b":{"url":"rtsp://b","jpeg_quality":101,"mjpeg_fps":0,"poster":false},"a":{"url":"rtsp://a","jpeg_quality":0}}}`)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Streams["b"].JPEGQuality != defaultJPEGQuality || cfg.Streams["b"].Poster || cfg.Streams["b"].MJPEGFps != defaultMJPEGFPS {
		t.Fatalf("b %+v", cfg.Streams["b"])
	}
	if cfg.Streams["a"].JPEGQuality != defaultJPEGQuality || !cfg.Streams["a"].Poster {
		t.Fatalf("a %+v", cfg.Streams["a"])
	}
	first, names := cfg.List()
	if first != "a" || len(names) != 2 || names[1] != "b" {
		t.Fatalf("list %q %#v", first, names)
	}
	if _, err := loadConfigFile(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("missing file")
	}
	loaded := mustLoadConfig(path)
	if loaded.Server.HTTPPort != ":9" {
		t.Fatal(loaded.Server.HTTPPort)
	}

	emptyPath := filepath.Join(dir, "empty.json")
	if err := os.WriteFile(emptyPath, []byte(`{"server":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	empty, err := loadConfigFile(emptyPath)
	if err != nil || len(empty.Streams) != 0 || empty.Server.HTTPPort != defaultHTTPPort {
		t.Fatalf("%+v %v", empty, err)
	}
	if _, list := empty.List(); len(list) != 0 {
		t.Fatal(list)
	}
}

func TestViewerBookkeeping(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {URL: "rtsp://cam", MJPEGFps: 5, viewers: nil},
		"hot": {URL: "rtsp://hot", OnDemand: true, viewers: map[string]chan []byte{}},
	}})
	cfg := Config
	if cfg.Has("nope") {
		t.Fatal("missing stream")
	}
	cfg.Broadcast("nope", []byte{1})
	cfg.Broadcast("cam", nil)
	if _, ok := cfg.LatestJPEG("cam"); ok {
		t.Fatal("empty broadcast stored a frame")
	}
	id, _, ok := cfg.AddViewer("cam")
	if !ok || !cfg.HasViewer("cam") {
		t.Fatal("viewer")
	}
	opt, ok := cfg.options("cam")
	if !ok || opt.viewers != nil || !cfg.HasViewer("cam") {
		t.Fatal("options copied the viewer map")
	}
	cfg.RemoveViewer("cam", id)
	cfg.RemoveViewer("nope", "x")
	if cfg.HasViewer("nope") {
		t.Fatal("viewer on missing stream")
	}

	ch := make(chan []byte)
	sendLatest(ch, []byte{1})

	prev := randRead
	randRead = func([]byte) (int, error) { return 0, errors.New("no entropy") }
	if got := pseudoUUID(); len(got) < 7 || got[:7] != "viewer-" {
		t.Fatalf("fallback id %q", got)
	}
	randRead = prev
	if got := pseudoUUID(); len(got) < 8 {
		t.Fatal(got)
	}

	always := cfg.staticStreams()
	if len(always) != 1 || always[0].Name != "cam" {
		t.Fatalf("static %#v", always)
	}
	if _, ok := cfg.options("missing"); ok {
		t.Fatal("options")
	}
	cfg.RunUnlock("missing")
	cfg.RunIFNotRun("missing")
	cfg.RunIFNotRun("cam")
	cfg.mutex.Lock()
	hot := cfg.Streams["hot"]
	hot.RunLock = true
	cfg.Streams["hot"] = hot
	cfg.mutex.Unlock()
	cfg.RunIFNotRun("hot")

	prevCtx := rootCtx
	rootCtx = canceledContext()
	defer func() { rootCtx = prevCtx }()
	cfg.mutex.Lock()
	hot = cfg.Streams["hot"]
	hot.RunLock = false
	cfg.Streams["hot"] = hot
	cfg.mutex.Unlock()
	cfg.RunIFNotRun("hot")
	deadline := time.Now().Add(time.Second)
	var locked bool
	for time.Now().Before(deadline) {
		cfg.mutex.Lock()
		locked = cfg.Streams["hot"].RunLock
		cfg.mutex.Unlock()
		if !locked {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if locked {
		t.Fatal("cancelled worker left the stream locked")
	}
}

func TestPosterErrors(t *testing.T) {
	prev := posterDir
	t.Cleanup(func() { posterDir = prev })

	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	posterDir = filepath.Join(blocked, "posters")
	if err := writePoster("cam", []byte("jpeg")); err == nil {
		t.Fatal("mkdir should fail")
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cam.jpg"), 0o755); err != nil {
		t.Fatal(err)
	}
	posterDir = dir
	if err := writePoster("cam", []byte("jpeg")); err == nil {
		t.Fatal("rename onto a directory should fail")
	}
	if err := writePoster("", []byte("jpeg")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stream.jpg")); err != nil {
		t.Fatal(err)
	}
}

func TestEncodeJPEGRejectsNil(t *testing.T) {
	if _, err := encodeJPEG(nil, 0); err == nil {
		t.Fatal("nil image")
	}
}

func canceledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadConfigDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	body := []byte(`{"server":{},"streams":{"cam":{"url":"rtsp://camera/stream"}}}`)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.HTTPPort != defaultHTTPPort {
		t.Fatalf("port %q", cfg.Server.HTTPPort)
	}
	st := cfg.Streams["cam"]
	if st.MJPEGFps != defaultMJPEGFPS || st.JPEGQuality != defaultJPEGQuality || !st.Poster {
		t.Fatalf("defaults %+v", st)
	}
	if st.viewers == nil {
		t.Fatal("viewers map is nil")
	}
}

func TestLoadConfigExplicit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	body := []byte(`{"server":{"http_port":":9","debug":true},"streams":{"cam":{"url":"rtsp://camera/stream","on_demand":true,"mjpeg_fps":2,"jpeg_quality":40,"poster":false}}}`)
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.HTTPPort != ":9" || !cfg.Server.Debug {
		t.Fatalf("server %+v", cfg.Server)
	}
	st := cfg.Streams["cam"]
	if !st.OnDemand || st.MJPEGFps != 2 || st.JPEGQuality != 40 || st.Poster {
		t.Fatalf("stream %+v", st)
	}
}

func TestLoadConfigRejectsBadJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadConfigFile(path); err == nil {
		t.Fatal("expected error")
	}
}

func TestBroadcastDoesNotBlock(t *testing.T) {
	cfg := &ConfigST{Streams: map[string]StreamST{
		"cam": {viewers: map[string]chan []byte{}},
	}}
	ch := make(chan []byte, 2)
	cfg.Streams["cam"].viewers["a"] = ch
	ch <- []byte{1}
	ch <- []byte{2}

	done := make(chan struct{})
	go func() {
		cfg.Broadcast("cam", []byte{9, 9})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("broadcast blocked")
	}
	got, ok := cfg.LatestJPEG("cam")
	if !ok || len(got) != 2 || got[0] != 9 {
		t.Fatalf("latest %#v %v", got, ok)
	}
}

func TestAddAndRemoveViewer(t *testing.T) {
	cfg := &ConfigST{Streams: map[string]StreamST{
		"cam": {viewers: map[string]chan []byte{}},
	}}
	if _, _, ok := cfg.AddViewer("missing"); ok {
		t.Fatal("missing stream accepted a viewer")
	}
	id, ch, ok := cfg.AddViewer("cam")
	if !ok || id == "" || ch == nil {
		t.Fatal("viewer was not added")
	}
	if !cfg.HasViewer("cam") {
		t.Fatal("viewer not visible")
	}
	cfg.RemoveViewer("cam", id)
	if cfg.HasViewer("cam") {
		t.Fatal("viewer still present")
	}
	cfg.RemoveViewer("missing", "x")
}

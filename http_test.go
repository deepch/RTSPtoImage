package main

import (
	"bytes"
	"context"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestMain(m *testing.M) {
	gin.SetMode(gin.ReleaseMode)
	os.Exit(m.Run())
}

func testRouter() *gin.Engine {
	router := gin.New()
	router.GET("/play/mjpeg/:suuid", playMJPEG)
	router.GET("/snapshot/:suuid", snapshot)
	return router
}

func useConfig(t *testing.T, cfg *ConfigST) {
	t.Helper()
	prev := Config
	Config = cfg
	t.Cleanup(func() { Config = prev })
}

func TestMJPEGUnknownStream(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{}})
	req := httptest.NewRequest(http.MethodGet, "/play/mjpeg/missing", nil)
	rec := httptest.NewRecorder()
	testRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestMJPEGWritesFrameAndStopsOnCancel(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {
			URL:      "rtsp://127.0.0.1/unused",
			OnDemand: false,
			viewers:  map[string]chan []byte{},
		},
	}})
	frame := []byte{0xff, 0xd8, 0xff, 0xd9}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if Config.HasViewer("cam") {
				Config.Broadcast("cam", frame)
				time.Sleep(100 * time.Millisecond)
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	req := httptest.NewRequest(http.MethodGet, "/play/mjpeg/cam", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	testRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("--myboundary")) || !bytes.Contains(rec.Body.Bytes(), frame) {
		t.Fatalf("body %q", rec.Body.String())
	}
}

func TestSnapshotMissingAndEmpty(t *testing.T) {
	prev := snapshotWait
	snapshotWait = 20 * time.Millisecond
	t.Cleanup(func() { snapshotWait = prev })
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {URL: "rtsp://127.0.0.1/unused", viewers: map[string]chan []byte{}},
	}})

	req := httptest.NewRequest(http.MethodGet, "/snapshot/missing", nil)
	rec := httptest.NewRecorder()
	testRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing status %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/snapshot/cam", nil)
	rec = httptest.NewRecorder()
	testRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("empty status %d body %q", rec.Code, rec.Body.String())
	}
}

func TestSnapshotReturnsLatestJPEG(t *testing.T) {
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"cam": {viewers: map[string]chan []byte{}},
	}})
	Config.Broadcast("cam", []byte{0xff, 0xd8, 0xff, 0xd9})
	req := httptest.NewRequest(http.MethodGet, "/snapshot/cam", nil)
	rec := httptest.NewRecorder()
	testRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("content-type %q", rec.Header().Get("Content-Type"))
	}
	if !bytes.HasPrefix(rec.Body.Bytes(), []byte{0xff, 0xd8}) {
		t.Fatalf("body %q", rec.Body.Bytes())
	}
}

func TestWriteMJPEG(t *testing.T) {
	var buf bytes.Buffer
	if err := writeMJPEG(&buf, []byte("jpeg")); err != nil {
		t.Fatal(err)
	}
	want := "\r\n--myboundary\r\nContent-Type: image/jpeg\r\nContent-Length: 4\r\nX-Timestamp: 0.000000\r\n\r\njpeg"
	if buf.String() != want {
		t.Fatalf("got %q", buf.String())
	}
}

func TestEncodeJPEG(t *testing.T) {
	img := image.NewYCbCr(image.Rect(0, 0, 16, 16), image.YCbCrSubsampleRatio420)
	for i := range img.Y {
		img.Y[i] = 40
	}
	for i := range img.Cb {
		img.Cb[i] = 128
		img.Cr[i] = 128
	}
	buf, err := encodeJPEG(img, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(buf) < 2 || buf[0] != 0xff || buf[1] != 0xd8 {
		t.Fatalf("not a jpeg (%d bytes)", len(buf))
	}
}

func TestPosterFile(t *testing.T) {
	prev := posterDir
	posterDir = t.TempDir()
	t.Cleanup(func() { posterDir = prev })
	if err := writePoster("../cam", []byte("jpeg-bytes")); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(posterDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("files %d", len(entries))
	}
	if entries[0].Name() == ".." || entries[0].Name() == "../cam.jpg" {
		t.Fatalf("escaped path %s", entries[0].Name())
	}
}

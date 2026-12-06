package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cfg, warnings, err := Parse([]byte(`{
	  "server": {"http_port": "8083", "cross_origin_domains": ["https://app.example"],
	             "poster_dir": "/var/posters", "debug": true},
	  "streams": {
	    "cam": {"url": "rtsps://user:pass@10.0.0.2/stream1", "on_demand": true,
	            "debug": true, "udp": true, "insecure_tls": true,
	            "mjpeg_fps": 2.5, "jpeg_quality": 90, "poster": false}
	  }
	}`))
	if err != nil || len(warnings) != 0 {
		t.Fatalf("Parse: %v %v", err, warnings)
	}
	if cfg.Server.HTTPPort != ":8083" {
		t.Errorf("bare port not normalized: %q", cfg.Server.HTTPPort)
	}
	if s := cfg.Server; s.CrossOriginDomains[0] != "https://app.example" || s.PosterDir != "/var/posters" || !s.Debug {
		t.Errorf("server = %+v", cfg.Server)
	}
	if c := cfg.Streams["cam"]; !c.OnDemand || !c.Debug || !c.UDP || !c.InsecureTLS || c.URL == "" || c.FPS != 2.5 || c.Quality != 90 || c.WritePoster() {
		t.Errorf("stream = %+v", c)
	}
}

func TestParseWarnsOnUnknownKeys(t *testing.T) {
	_, warnings, err := Parse([]byte(`{"streams": {"cam": {"url": "rtsp://x", "audio": true}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], `"audio"`) {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestParseErrors(t *testing.T) {
	for name, data := range map[string]string{
		"syntax":     `{"streams": }`,
		"no url":     `{"streams": {"cam": {}}}`,
		"empty name": `{"streams": {" ": {"url": "rtsp://x"}}}`,
		"fps":        `{"streams": {"cam": {"url": "rtsp://x", "mjpeg_fps": 60}}}`,
		"quality":    `{"streams": {"cam": {"url": "rtsp://x", "jpeg_quality": 101}}}`,
	} {
		if _, _, err := Parse([]byte(data)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestDefaults(t *testing.T) {
	cfg, _, err := Parse([]byte(`{"streams": {"cam": {"url": "rtsp://x"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s := cfg.Server; s.HTTPPort != DefaultAddr || s.PosterDir != DefaultPosterDir {
		t.Fatalf("defaults = %+v", cfg)
	}
	if c := cfg.Streams["cam"]; c.FPS != DefaultFPS || c.Quality != DefaultQuality || !c.WritePoster() {
		t.Fatalf("stream defaults = %+v", c)
	}
	for in, want := range map[string]string{"": ":8083", "9000": ":9000", ":9000": ":9000", "127.0.0.1:80": "127.0.0.1:80"} {
		if got := NormalizeAddr(in); got != want {
			t.Errorf("NormalizeAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(path, []byte(`{"streams": {"cam": {"url": "rtsp://x"}}}`), 0o600)
	cfg, _, err := Load(path)
	if err != nil || cfg.Streams["cam"].URL != "rtsp://x" {
		t.Fatalf("Load = %+v, %v", cfg, err)
	}
	if _, _, err := Load(filepath.Join(t.TempDir(), "missing.json")); !os.IsNotExist(err) {
		t.Fatalf("missing file: %v", err)
	}
}

func TestShippedConfigIsValid(t *testing.T) {
	_, warnings, err := Load("../../config.json")
	if err != nil || len(warnings) != 0 {
		t.Fatalf("config.json: %v %v", err, warnings)
	}
}

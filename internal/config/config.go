// Package config loads the server settings and the list of RTSP streams.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// Config is the content of config.json.
type Config struct {
	Server  Server            `json:"server"`
	Streams map[string]Stream `json:"streams"`
}

// Server holds the HTTP settings.
type Server struct {
	// HTTPPort is the listen address, ":8083" or "127.0.0.1:8083".
	// A bare port such as "8083" is accepted too.
	HTTPPort string `json:"http_port"`
	// CrossOriginDomains lists origins allowed by CORS, for players on
	// other sites. Empty means any origin.
	CrossOriginDomains []string `json:"cross_origin_domains"`
	// PosterDir is where posters (<name>.jpg) are written. Default
	// DefaultPosterDir.
	PosterDir string `json:"poster_dir"`
	// Debug logs every HTTP request.
	Debug bool `json:"debug"`
}

// Defaults.
const (
	DefaultPosterDir = "posters"
	DefaultFPS       = 5
	DefaultQuality   = 75
)

// Stream describes one RTSP source.
type Stream struct {
	URL      string `json:"url"`
	OnDemand bool   `json:"on_demand"`
	Debug    bool   `json:"debug"`
	// UDP asks the camera for RTP over UDP instead of TCP.
	UDP bool `json:"udp"`
	// InsecureTLS accepts any certificate for rtsps:// (self-signed cameras).
	InsecureTLS bool `json:"insecure_tls"`
	// FPS is how many JPEGs per second MJPEG viewers get. Default
	// DefaultFPS.
	FPS float64 `json:"mjpeg_fps"`
	// Quality is the JPEG quality, 1–100. Default DefaultQuality.
	Quality int `json:"jpeg_quality"`
	// Poster writes poster_dir/<name>.jpg at key frames. Default true.
	Poster *bool `json:"poster"`
}

// WritePoster reports whether posters are written for the stream.
func (s Stream) WritePoster() bool { return s.Poster == nil || *s.Poster }

// DefaultAddr is used when no listen address is configured.
const DefaultAddr = ":8083"

// Load reads and validates a JSON config file. Unknown keys are not an
// error, they are returned as warnings so a typo does not go unnoticed.
func Load(path string) (*Config, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return Parse(data)
}

// Parse decodes and validates config JSON.
func Parse(data []byte) (*Config, []string, error) {
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, nil, fmt.Errorf("config: %w", err)
	}
	var warnings []string
	strict := json.NewDecoder(bytes.NewReader(data))
	strict.DisallowUnknownFields()
	if err := strict.Decode(&Config{}); err != nil {
		warnings = append(warnings, "config: "+err.Error())
	}
	if err := cfg.Normalize(); err != nil {
		return nil, warnings, err
	}
	return &cfg, warnings, nil
}

// Normalize fills defaults and checks the values.
func (c *Config) Normalize() error {
	c.Server.HTTPPort = NormalizeAddr(c.Server.HTTPPort)
	if c.Streams == nil {
		c.Streams = map[string]Stream{}
	}
	if c.Server.PosterDir == "" {
		c.Server.PosterDir = DefaultPosterDir
	}
	var errs []error
	for name, st := range c.Streams {
		if strings.TrimSpace(name) == "" {
			errs = append(errs, errors.New("config: stream with empty name"))
		}
		if strings.TrimSpace(st.URL) == "" {
			errs = append(errs, fmt.Errorf("config: stream %q has no url", name))
		}
		if st.FPS == 0 {
			st.FPS = DefaultFPS
		}
		if st.Quality == 0 {
			st.Quality = DefaultQuality
		}
		if st.FPS < 0.1 || st.FPS > 30 {
			errs = append(errs, fmt.Errorf("config: stream %q: mjpeg_fps %g must be between 0.1 and 30", name, st.FPS))
		}
		if st.Quality < 1 || st.Quality > 100 {
			errs = append(errs, fmt.Errorf("config: stream %q: jpeg_quality %d must be between 1 and 100", name, st.Quality))
		}
		c.Streams[name] = st
	}
	return errors.Join(errs...)
}

// NormalizeAddr turns "8083" into ":8083" and "" into DefaultAddr.
func NormalizeAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return DefaultAddr
	}
	if !strings.Contains(addr, ":") {
		return ":" + addr
	}
	return addr
}

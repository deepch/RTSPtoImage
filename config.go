package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"sort"
	"sync"
)

const (
	defaultHTTPPort    = ":8083"
	defaultMJPEGFPS    = 5
	defaultJPEGQuality = 75
)

var (
	rootCtx    = context.Background()
	randRead   = rand.Read
	failConfig = log.Fatalln
)

func setRootContext(ctx context.Context) {
	rootCtx = ctx
}

// Config is the process-wide stream table loaded from config.json.
var Config = mustLoadConfig("config.json")

// ServerST is the HTTP listener settings.
type ServerST struct {
	HTTPPort string `json:"http_port"`
	Debug    bool   `json:"debug"`
}

// StreamST is one RTSP source and its live viewers.
type StreamST struct {
	URL         string `json:"url"`
	OnDemand    bool   `json:"on_demand"`
	MJPEGFps    int    `json:"mjpeg_fps"`
	JPEGQuality int    `json:"jpeg_quality"`
	Poster      bool   `json:"poster"`
	RunLock     bool   `json:"-"`
	viewers     map[string]chan []byte
	latestJPEG  []byte
}

// ConfigST holds the server and streams.
type ConfigST struct {
	mutex   sync.RWMutex
	Server  ServerST            `json:"server"`
	Streams map[string]StreamST `json:"streams"`
}

type viewer struct {
	c chan []byte
}

type fileStream struct {
	URL         string `json:"url"`
	OnDemand    bool   `json:"on_demand"`
	MJPEGFps    int    `json:"mjpeg_fps"`
	JPEGQuality int    `json:"jpeg_quality"`
	Poster      *bool  `json:"poster"`
}

type fileConfig struct {
	Server  ServerST              `json:"server"`
	Streams map[string]fileStream `json:"streams"`
}

func mustLoadConfig(path string) *ConfigST {
	cfg, err := loadConfigFile(path)
	if err != nil {
		failConfig(err)
	}
	return cfg
}

func loadConfigFile(path string) (*ConfigST, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw fileConfig
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	cfg := &ConfigST{
		Server:  raw.Server,
		Streams: make(map[string]StreamST, len(raw.Streams)),
	}
	if cfg.Server.HTTPPort == "" {
		cfg.Server.HTTPPort = defaultHTTPPort
	}
	for name, in := range raw.Streams {
		poster := true
		if in.Poster != nil {
			poster = *in.Poster
		}
		fps := in.MJPEGFps
		if fps <= 0 {
			fps = defaultMJPEGFPS
		}
		quality := in.JPEGQuality
		if quality <= 0 || quality > 100 {
			quality = defaultJPEGQuality
		}
		cfg.Streams[name] = StreamST{
			URL:         in.URL,
			OnDemand:    in.OnDemand,
			MJPEGFps:    fps,
			JPEGQuality: quality,
			Poster:      poster,
			viewers:     make(map[string]chan []byte),
		}
	}
	return cfg, nil
}

func (c *ConfigST) Has(suuid string) bool {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	_, ok := c.Streams[suuid]
	return ok
}

func (c *ConfigST) List() (string, []string) {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	names := make([]string, 0, len(c.Streams))
	for name := range c.Streams {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "", names
	}
	return names[0], names
}

func (c *ConfigST) options(suuid string) (StreamST, bool) {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	st, ok := c.Streams[suuid]
	if !ok {
		return StreamST{}, false
	}
	// viewers and latestJPEG stay on the stored value; callers use the scalars.
	st.viewers = nil
	st.latestJPEG = nil
	return st, true
}

func (c *ConfigST) staticStreams() []StreamSTNamed {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	out := make([]StreamSTNamed, 0, len(c.Streams))
	for name, st := range c.Streams {
		if st.OnDemand {
			continue
		}
		out = append(out, StreamSTNamed{Name: name, URL: st.URL})
	}
	return out
}

// StreamSTNamed is a stream id and its RTSP URL.
type StreamSTNamed struct {
	Name string
	URL  string
}

func (c *ConfigST) RunIFNotRun(uuid string) {
	c.mutex.Lock()
	st, ok := c.Streams[uuid]
	if !ok || !st.OnDemand || st.RunLock {
		c.mutex.Unlock()
		return
	}
	st.RunLock = true
	c.Streams[uuid] = st
	url := st.URL
	c.mutex.Unlock()
	go RTSPWorkerLoop(rootCtx, uuid, url, true)
}

func (c *ConfigST) RunUnlock(uuid string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	st, ok := c.Streams[uuid]
	if !ok {
		return
	}
	st.RunLock = false
	c.Streams[uuid] = st
}

func (c *ConfigST) HasViewer(uuid string) bool {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	st, ok := c.Streams[uuid]
	return ok && len(st.viewers) > 0
}

func (c *ConfigST) AddViewer(suuid string) (string, chan []byte, bool) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	st, ok := c.Streams[suuid]
	if !ok {
		return "", nil, false
	}
	if st.viewers == nil {
		st.viewers = make(map[string]chan []byte)
	}
	id := pseudoUUID()
	ch := make(chan []byte, 2)
	st.viewers[id] = ch
	c.Streams[suuid] = st
	return id, ch, true
}

func (c *ConfigST) RemoveViewer(suuid, cuuid string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	st, ok := c.Streams[suuid]
	if !ok || st.viewers == nil {
		return
	}
	delete(st.viewers, cuuid)
	c.Streams[suuid] = st
}

func (c *ConfigST) Broadcast(uuid string, frame []byte) {
	if len(frame) == 0 {
		return
	}
	c.mutex.Lock()
	defer c.mutex.Unlock()
	st, ok := c.Streams[uuid]
	if !ok {
		return
	}
	copied := append([]byte(nil), frame...)
	st.latestJPEG = copied
	c.Streams[uuid] = st
	for _, ch := range st.viewers {
		sendLatest(ch, copied)
	}
}

func (c *ConfigST) LatestJPEG(uuid string) ([]byte, bool) {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	st, ok := c.Streams[uuid]
	if !ok || len(st.latestJPEG) == 0 {
		return nil, false
	}
	return st.latestJPEG, true
}

func sendLatest(ch chan []byte, frame []byte) {
	select {
	case ch <- frame:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- frame:
	default:
	}
}

func pseudoUUID() string {
	b := make([]byte, 16)
	if _, err := randRead(b); err != nil {
		return fmt.Sprintf("viewer-%d", os.Getpid())
	}
	return fmt.Sprintf("%X-%X-%X-%X-%X", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

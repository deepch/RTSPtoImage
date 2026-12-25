package server

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/deepch/RTSPtoImage/internal/decode"
	"github.com/deepch/RTSPtoImage/internal/fixture"
	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/av/relay"
)

type changingSource struct {
	*source
	audioOnly atomic.Bool
}

func (c *changingSource) Codecs() []av.CodecData {
	if c.audioOnly.Load() {
		return c.f.Codecs[1:]
	}
	return c.f.Codecs
}

func TestDecoderChangeFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	src := &changingSource{source: newSource(fixture.Load(t, false))}
	hub := relay.NewHub(ctx, relay.Options{Dial: func(relay.Config) (relay.Source, error) { return src, nil }})
	ss := newSessions(ctx, time.Second, time.Second)
	defer func() { cancel(); ss.wait(); hub.Wait(); src.Close() }()
	s, err := ss.open(ctx, "camera", hub.Ephemeral("rtsp://camera"), StreamOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.release(s)
	src.audioOnly.Store(true)
	select {
	case src.signals <- relay.SignalCodecUpdate:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-s.done:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !errors.Is(s.err, decode.ErrCodec) {
		t.Fatalf("expected codec error, got %v", s.err)
	}
}

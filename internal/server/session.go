package server

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/av/relay"

	"github.com/deepch/RTSPtoImage/internal/decode"
)

// StreamOptions are the picture settings of one stream.
type StreamOptions struct {
	// FPS is how many JPEGs per second MJPEG viewers get. Default 5.
	FPS float64
	// Quality is the JPEG quality, 1–100. Default 75.
	Quality int
	// Poster is the file to write the newest key frame to, at most every
	// PosterEvery. Empty: no poster.
	Poster string
	// Background keeps the stream decoded while nobody watches (key frames
	// only), so that the poster stays current.
	Background bool
}

func (o StreamOptions) withDefaults() StreamOptions {
	if o.FPS <= 0 {
		o.FPS = 5
	}
	if o.Quality <= 0 || o.Quality > 100 {
		o.Quality = 75
	}
	return o
}

// PosterEvery is the minimum time between two poster writes.
const PosterEvery = 10 * time.Second

// Frame is one encoded picture.
type Frame struct {
	JPEG          []byte
	Width, Height int
	At            time.Time
}

// Errors of a session.
var (
	ErrNoPackets = errors.New("no packets from the camera")
	ErrNoPicture = errors.New("the camera sends video that could not be decoded")
	errIdle      = errors.New("nobody watches")
)

// session decodes one stream while it is used: by MJPEG viewers, by
// snapshot requests (for idle afterwards) or, for Background streams,
// always. Without viewers it decodes key frames only.
type session struct {
	id     string
	stream *relay.Stream
	opts   StreamOptions
	idle   time.Duration
	silent time.Duration

	mu       sync.Mutex
	running  bool
	ready    chan struct{} // closed at the first picture or on failure
	done     chan struct{} // closed when the run ends
	next     chan struct{} // closed and replaced at every new picture
	cur      *Frame
	err      error
	failedAt time.Time
	users    int // MJPEG viewers
	lastUse  time.Time
}

// sessions holds the sessions by stream id.
type sessions struct {
	ctx    context.Context
	idle   time.Duration
	silent time.Duration

	mu   sync.Mutex
	byID map[string]*session
	wg   sync.WaitGroup
}

func newSessions(ctx context.Context, idle, silent time.Duration) *sessions {
	return &sessions{ctx: ctx, idle: idle, silent: silent, byID: map[string]*session{}}
}

// failCache is how long a failed start is answered from memory.
const failCache = 5 * time.Second

// open returns the session of the stream, starting it if needed, once it
// has a picture. viewer counts the caller as an MJPEG viewer until
// release. The session is returned even with an error, for release.
func (ss *sessions) open(ctx context.Context, id string, st *relay.Stream, opts StreamOptions, viewer bool) (*session, error) {
	ss.mu.Lock()
	s, ok := ss.byID[id]
	if !ok {
		s = &session{id: id, stream: st, opts: opts.withDefaults(), idle: ss.idle, silent: ss.silent}
		ss.byID[id] = s
	}
	s.mu.Lock()
	s.lastUse = time.Now()
	if viewer {
		s.users++
	}
	if !s.running {
		if s.err != nil && time.Since(s.failedAt) < failCache {
			err := s.err
			s.mu.Unlock()
			ss.mu.Unlock()
			return s, err
		}
		s.stream = st // a stream played by URL may have been recreated
		ss.start(s)
	}
	ready, done := s.ready, s.done
	s.mu.Unlock()
	ss.mu.Unlock()

	select {
	case <-ready:
	case <-done:
	case <-ctx.Done():
		return s, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		if s.err == nil {
			return s, context.Canceled
		}
		return s, s.err
	}
	return s, nil
}

// background starts a session that runs until ctx ends.
func (ss *sessions) background(id string, st *relay.Stream, opts StreamOptions) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	opts.Background = true
	s := &session{id: id, stream: st, opts: opts.withDefaults(), idle: ss.idle, silent: ss.silent}
	ss.byID[id] = s
	s.mu.Lock()
	ss.start(s)
	s.mu.Unlock()
}

// start runs s; both locks are held.
func (ss *sessions) start(s *session) {
	s.running = true
	s.ready = make(chan struct{})
	s.done = make(chan struct{})
	s.next = make(chan struct{})
	s.cur, s.err = nil, nil
	ss.wg.Add(1)
	go func() {
		defer ss.wg.Done()
		s.run(ss.ctx)
		ss.mu.Lock()
		s.mu.Lock()
		if !s.running && s.users == 0 && s.err == nil && ss.byID[s.id] == s {
			delete(ss.byID, s.id)
		}
		s.mu.Unlock()
		ss.mu.Unlock()
	}()
}

// release ends an open with viewer set.
func (ss *sessions) release(s *session) {
	s.mu.Lock()
	s.users--
	s.lastUse = time.Now()
	s.mu.Unlock()
}

func (ss *sessions) wait() { ss.wg.Wait() }

// running returns the number of running sessions.
func (ss *sessions) count() int {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	n := 0
	for _, s := range ss.byID {
		s.mu.Lock()
		if s.running {
			n++
		}
		s.mu.Unlock()
	}
	return n
}

// frame returns the newest picture, a channel closed when there is a
// newer one and one closed when the session ends.
func (s *session) frame() (f *Frame, next, done <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cur, s.next, s.done
}

// fresh returns a picture not older than maxAge, waiting for the next one
// if needed.
func (s *session) fresh(ctx context.Context, maxAge time.Duration) (*Frame, error) {
	f, next, done := s.frame()
	if f != nil && time.Since(f.At) <= maxAge {
		return f, nil
	}
	select {
	case <-next:
		f, _, _ = s.frame()
	case <-done:
	case <-ctx.Done():
	}
	if f == nil {
		return nil, ErrNoPicture
	}
	return f, nil
}

func (s *session) run(ctx context.Context) {
	defer func() {
		s.mu.Lock()
		s.running = false
		select {
		case <-s.ready:
		default:
			if s.err == nil {
				s.err = context.Canceled
			}
			close(s.ready)
		}
		close(s.done)
		s.mu.Unlock()
	}()
	for {
		err := s.feed(ctx)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errIdle) {
			log.Printf("stream %q: decoding stopped, nobody watches", s.id)
			return
		}
		log.Printf("stream %q: decoding stopped: %v", s.id, err)
		s.mu.Lock()
		s.err, s.failedAt, s.cur = err, time.Now(), nil
		select {
		case <-s.ready:
		default:
			close(s.ready)
		}
		s.mu.Unlock()
		if !s.opts.Background {
			return
		}
		// A background session keeps trying; requests in between get the
		// error.
		select {
		case <-time.After(3 * time.Second):
		case <-ctx.Done():
			return
		}
		s.mu.Lock()
		s.ready = make(chan struct{})
		s.mu.Unlock()
	}
}

// watched reports whether somebody wants every frame, and whether the
// session should end.
func (s *session) watched() (all, stop bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recent := time.Since(s.lastUse) < s.idle
	all = s.users > 0 || recent
	return all, !all && !s.opts.Background
}

func (s *session) feed(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	codecs, err := s.stream.Codecs(cctx)
	cancel()
	if err != nil {
		return err
	}
	v := s.stream.Subscribe()
	defer v.Close()
	_, gen := v.Codecs()
	dec, idx, err := openDecoder(codecs)
	if err != nil {
		return err
	}
	defer func() { dec.Close() }()

	check := time.NewTicker(time.Second)
	defer check.Stop()
	silence := time.NewTimer(s.silent)
	defer silence.Stop()
	var (
		synced      bool // the decoder has seen a key frame
		all         = true
		nextEncode  time.Time // on a fixed schedule, so jitter does not lower the rate
		lastPoster  time.Time
		pictures    int
		failures    int
		firstFailed time.Time
	)
	interval := time.Duration(float64(time.Second) / s.opts.FPS)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-check.C:
			var stop bool
			if all, stop = s.watched(); stop {
				return errIdle
			}
			// Frames arrive but none decodes: report it instead of
			// waiting forever.
			if pictures == 0 && failures > 0 && time.Since(firstFailed) > 10*time.Second {
				return ErrNoPicture
			}
		case <-silence.C:
			return ErrNoPackets
		case pkt := <-v.Packets():
			silence.Reset(s.silent)
			if now, g := v.Codecs(); g != gen && now != nil {
				gen = g
				next, track, err := openDecoder(now)
				if err != nil {
					return err
				}
				dec.Close()
				dec, idx = next, track
				synced = false
			}
			if int(pkt.Idx) != idx {
				continue
			}
			if !pkt.IsKeyFrame && (!synced || !all) {
				synced = synced && all
				continue
			}
			synced = true
			img, err := dec.Decode(pkt.Data, pkt.IsKeyFrame)
			if err != nil {
				if failures == 0 {
					firstFailed = time.Now()
				}
				failures++
				if failures == 1 || failures%100 == 0 {
					log.Printf("stream %q: %v (%d errors)", s.id, err, failures)
				}
			}
			if img == nil {
				continue
			}
			now := time.Now()
			posterDue := s.opts.Poster != "" && pkt.IsKeyFrame && now.Sub(lastPoster) >= PosterEvery
			if !posterDue && now.Before(nextEncode) && pictures > 0 {
				continue
			}
			pictures++
			if nextEncode.Before(now.Add(-interval)) {
				nextEncode = now
			}
			nextEncode = nextEncode.Add(interval)
			f, err := encode(img, s.opts.Quality)
			if err != nil {
				return err
			}
			s.publish(f)
			if posterDue {
				lastPoster = now
				if err := writeFile(s.opts.Poster, f.JPEG); err != nil {
					log.Printf("stream %q: poster: %v", s.id, err)
				}
			}
		}
	}
}

func (s *session) publish(f *Frame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cur, s.err = f, nil
	select {
	case <-s.ready:
	default:
		close(s.ready)
	}
	close(s.next)
	s.next = make(chan struct{})
}

func openDecoder(codecs []av.CodecData) (*decode.Decoder, int, error) {
	for i, c := range codecs {
		if c != nil && c.Type().IsVideo() {
			d, err := decode.New(c)
			return d, i, err
		}
	}
	return nil, -1, decode.ErrCodec
}

func encode(img image.Image, quality int) (*Frame, error) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	r := img.Bounds()
	return &Frame{JPEG: b.Bytes(), Width: r.Dx(), Height: r.Dy(), At: time.Now()}, nil
}

// writeFile replaces path atomically, so readers never see half a JPEG.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".poster-*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	os.Chmod(tmp.Name(), 0o644)
	return os.Rename(tmp.Name(), path)
}

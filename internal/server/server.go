// Package server is the HTTP side: the viewer pages, the stream list,
// MJPEG, snapshots and posters.
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/deepch/vdk/av/relay"

	"github.com/deepch/RTSPtoImage/internal/decode"
)

// Options configure the server.
type Options struct {
	// Streams are the picture settings by stream name. Streams played by
	// URL use Default.
	Streams map[string]StreamOptions
	Default StreamOptions
	// CORSOrigins are the allowed origins. Empty allows any origin.
	CORSOrigins []string
	// Web holds templates/ and static/. Nil serves the API only.
	Web fs.FS
	// IdleTimeout stops decoding a stream this long after the last viewer
	// or snapshot. Default 10s.
	IdleTimeout time.Duration
	// NoPacketTimeout ends a session whose camera sent nothing for this
	// long. Default 30s.
	NoPacketTimeout time.Duration
	// FirstPicture is how long a request waits for the first picture.
	// Default 20s.
	FirstPicture time.Duration
}

// Server serves HTTP. Create it with New.
type Server struct {
	hub      *relay.Hub
	opts     Options
	tmpl     *template.Template
	mux      *http.ServeMux
	sessions *sessions

	mu   sync.Mutex
	urls map[string]registration // id -> RTSP URL for streams played by URL
}

// New builds the handler and starts the background sessions (streams
// with a poster that are not on demand). Sessions end when ctx is
// cancelled.
func New(ctx context.Context, hub *relay.Hub, opts Options) (*Server, error) {
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = 10 * time.Second
	}
	if opts.NoPacketTimeout <= 0 {
		opts.NoPacketTimeout = 30 * time.Second
	}
	if opts.FirstPicture <= 0 {
		opts.FirstPicture = 20 * time.Second
	}
	s := &Server{
		hub:      hub,
		opts:     opts,
		mux:      http.NewServeMux(),
		sessions: newSessions(ctx, opts.IdleTimeout, opts.NoPacketTimeout),
		urls:     map[string]registration{},
	}
	for name, so := range opts.Streams {
		if st, ok := hub.Get(name); ok && so.Background {
			s.sessions.background(name, st, so)
		}
	}
	s.mux.HandleFunc("GET /streams", s.list)
	s.mux.HandleFunc("GET /stream/url", s.byURL)
	s.mux.HandleFunc("GET /stream/mjpeg/{uuid}", s.mjpeg)
	s.mux.HandleFunc("GET /stream/snapshot/{uuid}", s.snapshot)
	s.mux.HandleFunc("GET /stream/poster/{uuid}", s.poster)
	// The addresses of the previous versions.
	s.mux.HandleFunc("GET /play/mjpeg/{uuid}", s.mjpeg)
	s.mux.HandleFunc("GET /snapshot/{uuid}", s.snapshot)
	if opts.Web != nil {
		tmpl, err := template.ParseFS(opts.Web, "templates/*.tmpl")
		if err != nil {
			return nil, err
		}
		static, err := fs.Sub(opts.Web, "static")
		if err != nil {
			return nil, err
		}
		s.tmpl = tmpl
		s.mux.HandleFunc("GET /{$}", s.index)
		s.mux.HandleFunc("GET /stream/player/{uuid}", s.player)
		s.mux.HandleFunc("GET /player/{uuid}", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/stream/player/"+url.PathEscape(r.PathValue("uuid")), http.StatusFound)
		})
		s.mux.HandleFunc("GET /grid", s.grid)
		s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	}
	s.sessions.wg.Add(1)
	go s.reap()
	return s, nil
}

// Wait returns when every session has stopped (after ctx is cancelled).
func (s *Server) Wait() { s.sessions.wait() }

// ServeHTTP applies CORS and routes the request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	if origin := r.Header.Get("Origin"); len(s.opts.CORSOrigins) == 0 {
		h.Set("Access-Control-Allow-Origin", "*")
	} else if origin != "" && (slices.Contains(s.opts.CORSOrigins, origin) || slices.Contains(s.opts.CORSOrigins, "*")) {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Credentials", "true")
		h.Add("Vary", "Origin")
	}
	h.Set("Access-Control-Allow-Headers", "Origin, X-Requested-With, Content-Type, Accept, Authorization")
	h.Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) names() []string {
	names := s.hub.Names()
	// streams played by URL are not in the list
	names = slices.DeleteFunc(names, func(n string) bool { return strings.Contains(n, "://") })
	sort.Strings(names)
	return names
}

// links are the addresses of a stream's pictures.
func links(id string) (mjpeg, snapshot string) {
	e := url.PathEscape(id)
	return "/stream/mjpeg/" + e, "/stream/snapshot/" + e
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	names := s.names()
	w.Header().Set("Cache-Control", "no-store")
	u := r.URL.Query().Get("url")
	if len(names) > 0 && u == "" {
		// 302, not 301: browsers cache 301 forever and the list may change.
		http.Redirect(w, r, "/stream/player/"+url.PathEscape(names[0]), http.StatusFound)
		return
	}
	s.render(w, "player.tmpl", map[string]any{"URL": u, "Streams": names})
}

func (s *Server) player(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("uuid")
	if _, ok := s.hub.Get(name); !ok {
		http.Error(w, relay.ErrNotFound.Error(), http.StatusNotFound)
		return
	}
	mjpeg, snapshot := links(name)
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, "player.tmpl", map[string]any{
		"Stream":   name,
		"MJPEG":    mjpeg,
		"Snapshot": snapshot,
		"FPS":      s.streamOptions(name).withDefaults().FPS,
		"Streams":  s.names(),
		"Embed":    r.URL.Query().Has("embed"),
	})
}

// grid shows every stream, or those in ?streams=a,b, on one page.
func (s *Server) grid(w http.ResponseWriter, r *http.Request) {
	names := s.names()
	if want := r.URL.Query().Get("streams"); want != "" {
		var picked []string
		for _, n := range strings.Split(want, ",") {
			if _, ok := s.hub.Get(n); ok {
				picked = append(picked, n)
			}
		}
		names = picked
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, "grid.tmpl", map[string]any{"Streams": names})
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("http: render %s: %v", name, err)
	}
}

// StreamInfo is an element of GET /streams.
type StreamInfo struct {
	Name     string `json:"name"`
	MJPEG    string `json:"mjpeg"`
	Snapshot string `json:"snapshot"`
	Poster   string `json:"poster,omitempty"`
	OnDemand bool   `json:"on_demand"`
	Running  bool   `json:"running"`
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	out := []StreamInfo{}
	for _, n := range s.names() {
		st, ok := s.hub.Get(n)
		if !ok {
			continue
		}
		mjpeg, snapshot := links(n)
		info := StreamInfo{Name: n, MJPEG: mjpeg, Snapshot: snapshot, OnDemand: st.OnDemand(), Running: st.Running()}
		if s.streamOptions(n).Poster != "" {
			info.Poster = "/stream/poster/" + url.PathEscape(n)
		}
		out = append(out, info)
	}
	writeJSON(w, http.StatusOK, out)
}

// byURL registers an RTSP URL and returns the addresses of its pictures.
// The id is a hash, which keeps the URL out of logs and links.
func (s *Server) byURL(w http.ResponseWriter, r *http.Request) {
	u := r.URL.Query().Get("url")
	if u == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "url is required"})
		return
	}
	sum := sha256.Sum256([]byte(u))
	id := "url-" + hex.EncodeToString(sum[:8])
	if !s.register(id, u) {
		http.Error(w, "dynamic URL limit reached", http.StatusServiceUnavailable)
		return
	}
	mjpeg, snapshot := links(id)
	writeJSON(w, http.StatusOK, map[string]string{"mjpeg": mjpeg, "snapshot": snapshot})
}

func (s *Server) streamOptions(id string) StreamOptions {
	if o, ok := s.opts.Streams[id]; ok {
		return o
	}
	return s.opts.Default
}

// lookup finds a configured stream or one registered by /stream/url.
func (s *Server) lookup(id string) (*relay.Stream, error) {
	if st, ok := s.hub.Get(id); ok {
		return st, nil
	}
	u, ok := s.resolve(id)
	if !ok {
		return nil, relay.ErrNotFound
	}
	return s.hub.Ephemeral(u), nil
}

// open finds the stream and waits for its first picture.
func (s *Server) open(r *http.Request, viewer bool) (*session, error) {
	id := r.PathValue("uuid")
	st, err := s.lookup(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.opts.FirstPicture)
	defer cancel()
	sess, err := s.sessions.open(ctx, id, st, s.streamOptions(id), viewer)
	if errors.Is(err, context.DeadlineExceeded) && r.Context().Err() == nil {
		err = fmt.Errorf("%w in %v", ErrNoPicture, s.opts.FirstPicture)
	}
	return sess, err
}

// mjpeg streams the pictures as multipart/x-mixed-replace, which <img>
// shows as live video.
func (s *Server) mjpeg(w http.ResponseWriter, r *http.Request) {
	sess, err := s.open(r, true)
	if sess != nil {
		defer s.sessions.release(sess)
	}
	if err != nil {
		http.Error(w, err.Error(), statusOf(err))
		return
	}
	const boundary = "frame"
	h := w.Header()
	h.Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
	rc := http.NewResponseController(w)
	var last *Frame
	for {
		f, next, done := sess.frame()
		if f != nil && f != last {
			last = f
			rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
			_, err := fmt.Fprintf(w, "--%s\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", boundary, len(f.JPEG))
			if err == nil {
				_, err = w.Write(f.JPEG)
			}
			if err == nil {
				_, err = w.Write([]byte("\r\n"))
			}
			if err == nil {
				err = rc.Flush()
			}
			if err != nil {
				return
			}
		}
		select {
		case <-next:
		case <-done:
			return
		case <-r.Context().Done():
			return
		}
	}
}

// snapshot returns one current JPEG.
func (s *Server) snapshot(w http.ResponseWriter, r *http.Request) {
	sess, err := s.open(r, false)
	var f *Frame
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		f, err = sess.fresh(ctx, time.Second)
		cancel()
	}
	if err != nil {
		http.Error(w, err.Error(), statusOf(err))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("Content-Length", strconv.Itoa(len(f.JPEG)))
	h.Set("Cache-Control", "no-store")
	h.Set("Last-Modified", f.At.UTC().Format(http.TimeFormat))
	w.Write(f.JPEG)
}

// poster serves the poster file of a configured stream.
func (s *Server) poster(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("uuid")
	path := s.streamOptions(name).Poster
	if _, ok := s.hub.Get(name); !ok || path == "" {
		http.Error(w, relay.ErrNotFound.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, path)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func statusOf(err error) int {
	switch {
	case errors.Is(err, relay.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, decode.ErrCodec):
		return http.StatusUnsupportedMediaType
	case errors.Is(err, relay.ErrNotReady), errors.Is(err, ErrNoPackets), errors.Is(err, ErrNoPicture):
		return http.StatusBadGateway
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return http.StatusServiceUnavailable
	}
	return http.StatusInternalServerError
}

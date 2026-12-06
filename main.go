// RTSPtoImage serves RTSP cameras as pictures: MJPEG for <img> tags,
// JPEG snapshots and poster files, decoded with FFmpeg's libavcodec.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/deepch/vdk/av/relay"

	"github.com/deepch/RTSPtoImage/internal/config"
	"github.com/deepch/RTSPtoImage/internal/server"
)

//go:embed web
var webFS embed.FS

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

// errExit ends the program without an error (-version, -h).
var errExit = errors.New("exit")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stderr); err != nil && !errors.Is(err, errExit) {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string, stderr io.Writer) error {
	cfg, err := loadConfig(args, stderr)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	hub := relay.NewHub(ctx, relay.Options{})
	for name, s := range cfg.Streams {
		err := hub.Add(name, relay.Config{
			URL:          s.URL,
			OnDemand:     s.OnDemand,
			DisableAudio: true, // pictures only
			Debug:        s.Debug,
			UDP:          s.UDP,
			InsecureTLS:  s.InsecureTLS,
		})
		if err != nil {
			return err
		}
	}

	web, _ := fs.Sub(webFS, "web")
	streams := map[string]server.StreamOptions{}
	for name, s := range cfg.Streams {
		so := server.StreamOptions{FPS: s.FPS, Quality: s.Quality}
		if s.WritePoster() {
			so.Poster = filepath.Join(cfg.Server.PosterDir, posterName(name))
			so.Background = !s.OnDemand
		}
		streams[name] = so
	}
	srv, err := server.New(ctx, hub, server.Options{
		Streams:     streams,
		Default:     server.StreamOptions{FPS: config.DefaultFPS, Quality: config.DefaultQuality},
		CORSOrigins: cfg.Server.CrossOriginDomains,
		Web:         web,
	})
	if err != nil {
		return err
	}
	var handler http.Handler = srv
	if cfg.Server.Debug {
		handler = logRequests(srv)
	}
	httpSrv := &http.Server{Addr: cfg.Server.HTTPPort, Handler: handler, ReadHeaderTimeout: 10 * time.Second}

	errc := make(chan error, 1)
	go func() { errc <- httpSrv.ListenAndServe() }()
	log.Printf("listening on %s, %d stream(s)", cfg.Server.HTTPPort, len(cfg.Streams))

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Print("shutting down")
	cancel()
	shutdownCtx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	err = httpSrv.Shutdown(shutdownCtx)
	srv.Wait()
	hub.Wait()
	return err
}

// loadConfig reads -config, or starts with no streams (play by URL only)
// when the default config.json does not exist.
func loadConfig(args []string, stderr io.Writer) (*config.Config, error) {
	fl := flag.NewFlagSet("rtsptoimage", flag.ContinueOnError)
	fl.SetOutput(stderr)
	path := fl.String("config", "config.json", "path to the config file")
	listen := fl.String("listen", config.DefaultAddr, "HTTP listen address, used without a config file")
	showVersion := fl.Bool("version", false, "print the version and exit")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil, errExit
		}
		return nil, err
	}
	if *showVersion {
		fmt.Println("rtsptoimage", version)
		return nil, errExit
	}
	log.Printf("rtsptoimage %s", version)
	explicit := false
	fl.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "config" })

	cfg, warnings, err := config.Load(*path)
	for _, w := range warnings {
		log.Print(w)
	}
	switch {
	case err == nil:
		return cfg, nil
	case explicit || !errors.Is(err, fs.ErrNotExist):
		return nil, err
	}
	log.Printf("%s not found, using flags", *path)
	cfg = &config.Config{Server: config.Server{HTTPPort: *listen}}
	return cfg, cfg.Normalize()
}

// posterName turns a stream name into a file name.
func posterName(name string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < ' ' {
			return '_'
		}
		return r
	}, name) + ".jpg"
}

// logRequests logs every request ("debug": true).
func logRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		h.ServeHTTP(w, r)
		log.Printf("http: %s %s %s %v", r.RemoteAddr, r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
	})
}

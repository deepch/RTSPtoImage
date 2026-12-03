package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"
)

var (
	notifyContext   = signal.NotifyContext
	fatalExit       = log.Fatalln
	shutdownTimeout = 5 * time.Second
)

func main() {
	ctx, stop := notifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := serve(ctx); err != nil {
		fatalExit(err)
	}
}

func serve(ctx context.Context) error {
	setRootContext(ctx)
	ln, err := net.Listen("tcp", Config.Server.HTTPPort)
	if err != nil {
		return err
	}
	log.Println("http listen", ln.Addr().String())
	return serveListener(ctx, ln)
}

func serveListener(ctx context.Context, ln net.Listener) error {
	go serveStreams(ctx)
	srv := &http.Server{
		Handler:           newRouter(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		log.Println("shutdown")
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Println("http shutdown", err)
	}
	return nil
}

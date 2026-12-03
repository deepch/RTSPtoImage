package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"
)

func TestHoldPlayerForScreenshot(t *testing.T) {
	path := os.Getenv("SHOT")
	if path == "" {
		t.Skip()
	}
	jpg, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	setRootContext(ctx)
	t.Cleanup(func() { setRootContext(context.Background()) })
	useConfig(t, &ConfigST{Streams: map[string]StreamST{
		"gate": {URL: "rtsp://127.0.0.1:1/gate", OnDemand: true, viewers: map[string]chan []byte{}},
		"yard": {URL: "rtsp://127.0.0.1:1/yard", OnDemand: true, viewers: map[string]chan []byte{}},
	}})
	ln, err := net.Listen("tcp", "127.0.0.1:18083")
	if err != nil {
		t.Fatal(err)
	}
	go serveListener(ctx, ln)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			default:
				Config.Broadcast("yard", jpg)
				time.Sleep(80 * time.Millisecond)
			}
		}
	}()
	fmt.Println("READY", ln.Addr().String())
	hold := 40 * time.Second
	if s := os.Getenv("HOLD"); s != "" {
		d, err := time.ParseDuration(s)
		if err != nil {
			t.Fatal(err)
		}
		hold = d
	}
	time.Sleep(hold)
}

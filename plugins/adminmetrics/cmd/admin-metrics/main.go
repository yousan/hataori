package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	metrics "github.com/yousan/hataori/plugins/adminmetrics"
)

func run(ctx context.Context) error {
	f, e := os.Open(os.Getenv("HATAORI_PLUGIN_SETTINGS"))
	if e != nil {
		return e
	}
	s, e := metrics.ReadSettings(f)
	f.Close()
	if e != nil {
		return e
	}
	c, e := metrics.Connect(ctx, os.Getenv("HATAORI_SOCKET"), os.Getenv("HATAORI_TOKEN"))
	if e != nil {
		return e
	}
	defer c.Close()
	h, e := metrics.OpenHistory(os.Getenv("HATAORI_PLUGIN_STATE"), s.Interval, s.Retention)
	if e != nil {
		return e
	}
	defer h.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-c.Done():
			cancel()
		case <-ctx.Done():
		}
	}()
	b := metrics.Builtin{History: h, Clock: metrics.RealClock{}, Collector: &metrics.Collector{ReadHost: metrics.PlatformHost(s.DataDirectory), Threads: c, Interval: time.Duration(s.Interval) * time.Second}}
	e = b.Run(ctx)
	if c.Stopping() {
		return nil
	}
	return e
}
func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if e := run(ctx); e != nil && ctx.Err() == nil {
		log.Print("admin metrics: unavailable; stopped")
		os.Exit(1)
	}
}

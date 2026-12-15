package discord

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/surface"
)

// Replay the real 429 through disgo and a fresh sender/driver. Its in-memory
// buckets must not be the only record of the service's Retry-After.
func TestDecorationRateLimitSurvivesDriverRestart(t *testing.T) {
	r := newFakeREST(t)
	limited := capture(t, "second/rest-rate-limited.json")
	path := limited["request"].(map[string]any)["path"].(string)
	conv := surface.Conversation{Channel: strings.Split(path, "/")[2]}
	r.serve(t, "POST "+path, "second/rest-rate-limited.json")
	r.serve(t, "POST "+path, "second/rest-post-thread.json")
	d := testDriver(t, botID(t), r, nil)
	f, db := frontEndOn(t, d)
	o := f.Outbox
	ctx := context.Background()
	if err := o.Write(ctx, chat.Row{Event: 1, Part: 1 << 30, Conv: conv,
		Card: true, Decoration: true, Message: surface.Message{Text: "Now: Thinking", Quiet: true}}); err != nil {
		t.Fatal(err)
	}
	run := func(o *chat.Outbox) func() {
		ctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); o.Run(ctx) }()
		return func() { cancel(); <-done }
	}
	stop := run(o)
	defer func() { stop() }()
	deadline := time.Now().Add(3 * time.Second)
	var retryAt int64
	for time.Now().Before(deadline) {
		db.QueryRow(`SELECT coalesce(json_extract(message,'$.retry_at'),0) FROM chat_outbox WHERE event=1`).Scan(&retryAt)
		if retryAt > time.Now().UnixMilli() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if retryAt <= time.Now().UnixMilli() {
		t.Fatal("real 429 did not reach the durable retry clock")
	}
	stop()
	stop = func() {}
	// The replacement client has no knowledge of the old client's bucket.
	o = &chat.Outbox{Store: o.Store, Client: Name, Driver: testDriver(t, botID(t), r, nil), Retry: 10 * time.Millisecond}
	stop = run(o)
	time.Sleep(100 * time.Millisecond)
	if got := len(r.requests("POST " + path)); got != 1 {
		t.Fatalf("fresh driver ignored durable cooldown: %d requests", got)
	}
	stop()
	stop = func() {}
	o = &chat.Outbox{Store: o.Store, Client: Name, Driver: testDriver(t, botID(t), r, nil), Retry: 10 * time.Millisecond,
		Now: func() time.Time { return time.UnixMilli(retryAt).Add(time.Second) }}
	stop = run(o)
	deadline = time.Now().Add(3 * time.Second)
	var state string
	for time.Now().Before(deadline) {
		db.QueryRow(`SELECT state FROM chat_outbox WHERE event=1`).Scan(&state)
		if state == "sent" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if state != "sent" || len(r.requests("POST "+path)) != 2 {
		t.Fatalf("card was not retried after cooldown: %s", state)
	}
}

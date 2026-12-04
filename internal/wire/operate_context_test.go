package wire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

func TestReviewAuthorityOperateRequestWriteCancellation(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	defer client.Close()
	o := &clientOp{conn: client, enc: json.NewEncoder(client), pending: map[uint64]chan response{}, done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- o.request(ctx, "End", endArgs{}) }()
	select {
	case <-result:
	case <-time.After(200 * time.Millisecond):
		client.Close()
		<-result
		t.Fatal("request ignored expired context while peer stopped reading; End cannot reach its connection-close fallback")
	}
}

// These fixtures observe bytes emitted by the real client encoder. They do
// not parse invented daemon or agent captures.
type operationWriteConn struct {
	net.Conn
	writes chan struct{}
}

func (c *operationWriteConn) Write(p []byte) (int, error) {
	c.writes <- struct{}{}
	return c.Conn.Write(p)
}

func pipeOperation(t *testing.T) (*clientOp, net.Conn, <-chan struct{}) {
	t.Helper()
	client, server := net.Pipe()
	conn := &operationWriteConn{Conn: client, writes: make(chan struct{}, 64)}
	o := &clientOp{conn: conn, enc: json.NewEncoder(conn), next: 1,
		pending: map[uint64]chan response{}, done: make(chan struct{})}
	go o.read(json.NewDecoder(client), func() bool { return true })
	t.Cleanup(func() {
		client.Close()
		server.Close()
		awaitOperationSignal(t, o.done)
	})
	return o, server, conn.writes
}

func awaitOperationSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("operation did not reach the expected state")
	}
}

func awaitOperationResult(t *testing.T, ch <-chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("operation request did not return")
		return nil
	}
}

func assertNoPendingOperation(t *testing.T, o *clientOp) {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.pending) != 0 {
		t.Errorf("%d pending requests remain", len(o.pending))
	}
}

func TestOperateRequestCanceledDuringWrite(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprint("partial=", partial), func(t *testing.T) {
			o, server, writes := pipeOperation(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- o.Send(ctx, []control.HostKey{{Text: "blocked"}}) }()
			awaitOperationSignal(t, writes)
			if partial {
				server.SetReadDeadline(time.Now().Add(2 * time.Second))
				if _, err := server.Read(make([]byte, 1)); err != nil {
					t.Fatal(err)
				}
			}
			cancel()
			if err := awaitOperationResult(t, result); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled write: %v", err)
			}
			awaitOperationSignal(t, o.Done())
			if err := o.Send(context.Background(), []control.HostKey{{Text: "after"}}); !errors.Is(err, control.ErrEnded) {
				t.Fatalf("send after interrupted record: %v", err)
			}
			if n, err := server.Read(make([]byte, 1)); n != 0 || err != io.EOF {
				t.Fatalf("bytes after cancellation: n=%d err=%v", n, err)
			}
			assertNoPendingOperation(t, o)
		})
	}
}

// Done is observed only when the request reaches its cancellation select.
// This makes the queued-cancellation test independent of goroutine scheduling.
type operationWaitContext struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (c *operationWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestOperateRequestCanceledWaitingForWriter(t *testing.T) {
	o, server, writes := pipeOperation(t)
	first := make(chan error, 1)
	go func() { first <- o.Send(context.Background(), []control.HostKey{{Text: "first"}}) }()
	awaitOperationSignal(t, writes)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &operationWaitContext{Context: base, waiting: make(chan struct{})}
	queued := make(chan error, 1)
	go func() { queued <- o.Send(ctx, []control.HostKey{{Text: "canceled"}}) }()
	awaitOperationSignal(t, ctx.waiting)
	cancel()
	if err := awaitOperationResult(t, queued); !errors.Is(err, context.Canceled) {
		t.Fatalf("queued cancellation: %v", err)
	}
	// Canceling a waiter must leave the active write and the stream usable.
	server.SetDeadline(time.Now().Add(2 * time.Second))
	dec, enc := json.NewDecoder(server), json.NewEncoder(server)
	var req request
	if err := dec.Decode(&req); err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(response{ID: req.ID}); err != nil {
		t.Fatal(err)
	}
	if err := awaitOperationResult(t, first); err != nil {
		t.Fatal(err)
	}
	last := make(chan error, 1)
	go func() { last <- o.Send(context.Background(), []control.HostKey{{Text: "last"}}) }()
	if err := dec.Decode(&req); err != nil {
		t.Fatal(err)
	}
	var args hostKeysArgs
	if err := json.Unmarshal(req.Args, &args); err != nil {
		t.Fatal(err)
	}
	if len(args.Keys) != 1 || args.Keys[0].Text != "last" {
		t.Fatalf("canceled queued keys were emitted: %+v", args.Keys)
	}
	if err := enc.Encode(response{ID: req.ID}); err != nil {
		t.Fatal(err)
	}
	if err := awaitOperationResult(t, last); err != nil {
		t.Fatal(err)
	}
	assertNoPendingOperation(t, o)
}

func TestOperateRequestAlreadyCanceledEmitsNothing(t *testing.T) {
	o, _, writes := pipeOperation(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result := make(chan error, 1)
	go func() { result <- o.Send(ctx, []control.HostKey{{Text: "canceled"}}) }()
	if err := awaitOperationResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("already canceled: %v", err)
	}
	select {
	case <-writes:
		t.Fatal("already canceled request wrote to the stream")
	default:
	}
	assertNoPendingOperation(t, o)
}

func TestOperateEndClosesUnresponsiveConnection(t *testing.T) {
	for _, mode := range []string{"blocked write", "queued write", "unanswered"} {
		t.Run(mode, func(t *testing.T) {
			o, server, writes := pipeOperation(t)
			var first chan error
			if mode == "queued write" {
				first = make(chan error, 1)
				go func() { first <- o.Send(context.Background(), []control.HostKey{{Text: "blocked"}}) }()
				awaitOperationSignal(t, writes)
			}
			ended := make(chan struct{})
			start := time.Now()
			go func() { o.End(); close(ended) }()
			if mode == "unanswered" {
				server.SetReadDeadline(time.Now().Add(2 * time.Second))
				var req request
				if err := json.NewDecoder(server).Decode(&req); err != nil || req.Op != "End" {
					t.Fatalf("End request: %+v, %v", req, err)
				}
				server.SetReadDeadline(time.Time{})
			}
			select {
			case <-ended:
			case <-time.After(6 * time.Second):
				t.Fatal("End exceeded its five-second timeout and scheduling allowance")
			}
			if elapsed := time.Since(start); elapsed < 5*time.Second || elapsed > 6*time.Second {
				t.Errorf("End returned after %s", elapsed)
			}
			awaitOperationSignal(t, o.Done())
			if o.Reason() != "disconnected" {
				t.Errorf("reason: %q", o.Reason())
			}
			if first != nil {
				if err := awaitOperationResult(t, first); !errors.Is(err, control.ErrEnded) {
					t.Errorf("blocked writer after End: %v", err)
				}
			}
			if n, err := server.Read(make([]byte, 1)); n != 0 || err != io.EOF {
				t.Fatalf("End did not close peer connection: n=%d err=%v", n, err)
			}
			assertNoPendingOperation(t, o)
		})
	}
}

func TestOperateConcurrentRequestResponses(t *testing.T) {
	o, server, _ := pipeOperation(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	const count = 16
	results := make([]chan error, count)
	for i := range results {
		results[i] = make(chan error, 1)
		go func(i int) {
			results[i] <- o.Send(ctx, []control.HostKey{{Text: fmt.Sprint(i)}, {Key: "Enter"}})
		}(i)
	}
	server.SetDeadline(time.Now().Add(2 * time.Second))
	dec, enc := json.NewDecoder(server), json.NewEncoder(server)
	replies := make([]response, 0, count)
	ids, texts := map[uint64]bool{}, map[string]bool{}
	for range count {
		var req request
		if err := dec.Decode(&req); err != nil {
			t.Fatal(err)
		}
		var args hostKeysArgs
		if err := json.Unmarshal(req.Args, &args); err != nil {
			t.Fatal(err)
		}
		if req.Op != "HostKeys" || req.ID <= 1 || ids[req.ID] || len(args.Keys) != 2 || args.Keys[1].Key != "Enter" {
			t.Fatalf("invalid or interleaved request: %+v %+v", req, args)
		}
		text := args.Keys[0].Text
		if texts[text] {
			t.Fatalf("duplicate keys: %q", text)
		}
		ids[req.ID], texts[text] = true, true
		replies = append(replies, response{ID: req.ID, Error: encodeError(errors.New(text))})
	}
	// Replies arrive in reverse wire order: each caller still gets its own.
	for i := len(replies) - 1; i >= 0; i-- {
		if err := enc.Encode(replies[i]); err != nil {
			t.Fatal(err)
		}
	}
	for i, result := range results {
		if err := awaitOperationResult(t, result); err == nil || err.Error() != fmt.Sprint(i) {
			t.Errorf("caller %d got %v", i, err)
		}
	}
	assertNoPendingOperation(t, o)
}

func TestOperateRequestCanceledWaitingForResponse(t *testing.T) {
	o, server, _ := pipeOperation(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan error, 1)
	go func() { first <- o.Send(ctx, []control.HostKey{{Text: "first"}}) }()
	server.SetDeadline(time.Now().Add(2 * time.Second))
	dec, enc := json.NewDecoder(server), json.NewEncoder(server)
	var req request
	if err := dec.Decode(&req); err != nil {
		t.Fatal(err)
	}
	// Wait for the write slot to be released, so this cancels the response
	// wait rather than racing the active write (which may close the stream).
	o.mu.Lock()
	slot := o.writeSlot
	o.mu.Unlock()
	select {
	case slot <- struct{}{}:
	case <-time.After(2 * time.Second):
		t.Fatal("completed write retained its slot")
	}
	cancel()
	<-slot
	if err := awaitOperationResult(t, first); !errors.Is(err, context.Canceled) {
		t.Fatalf("response wait cancellation: %v", err)
	}
	if err := enc.Encode(response{ID: req.ID}); err != nil {
		t.Fatalf("late response broke stream: %v", err)
	}
	second := make(chan error, 1)
	go func() { second <- o.Send(context.Background(), []control.HostKey{{Text: "second"}}) }()
	if err := dec.Decode(&req); err != nil {
		t.Fatal(err)
	}
	if err := enc.Encode(response{ID: req.ID}); err != nil {
		t.Fatal(err)
	}
	if err := awaitOperationResult(t, second); err != nil {
		t.Fatal(err)
	}
	assertNoPendingOperation(t, o)
}

package chat

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// Typed normalized facts only; these are not invented service payloads.
type callScanStep struct {
	threads     bool
	threadPage  surface.ThreadPage
	messagePage surface.MessagePage
	err         error
	deny        bool
}

func scanReaderScript(t *testing.T, options callScanOptions, steps []callScanStep) callScanResult {
	t.Helper()
	index, authorized := 0, false
	var authorizedRead callTraversalRead
	callbacks := callScanCallbacks{
		Authorize: func(ctx context.Context, read callTraversalRead) error {
			if index >= len(steps) || authorized {
				t.Fatalf("unexpected authorization %d: %+v", index, read)
			}
			if read.Conv.Channel != "served" || read.Threads != steps[index].threads {
				t.Fatalf("wrong request: %+v", read)
			}
			limit := read.MessageQuery.Limit
			if read.Threads {
				limit = read.ThreadQuery.Limit
			}
			if limit < 1 || limit > options.Page {
				t.Fatalf("unbounded request: %+v", read)
			}
			if steps[index].deny {
				index++
				return errors.New("secret authorization body")
			}
			authorizedRead = read
			authorized = true
			return nil
		},
	}
	take := func(threads bool, read callTraversalRead) callScanStep {
		if !authorized || authorizedRead != read || index >= len(steps) || steps[index].threads != threads {
			t.Fatalf("unauthorized/unexpected read %d: %+v", index, read)
		}
		authorized = false
		step := steps[index]
		index++
		return step
	}
	callbacks.ListThreads = func(_ context.Context, channel string, q surface.ThreadQuery) (surface.ThreadPage, error) {
		step := take(true, callTraversalRead{Conv: surface.Conversation{Channel: channel}, Threads: true, ThreadQuery: q})
		return step.threadPage, step.err
	}
	callbacks.ReadMessages = func(_ context.Context, conv surface.Conversation, q surface.MessageQuery) (surface.MessagePage, error) {
		step := take(false, callTraversalRead{Conv: conv, MessageQuery: q})
		return step.messagePage, step.err
	}
	result, err := readCallScan(context.Background(), options, callbacks)
	if err != nil {
		t.Fatal(err)
	}
	if index != len(steps) || authorized {
		t.Fatalf("consumed %d/%d, outstanding authorization %v", index, len(steps), authorized)
	}
	for _, secret := range []string{"secret body", "secret read error", "secret authorization body"} {
		if strings.Contains(fmt.Sprintf("%+v", result), secret) {
			t.Fatal("retained body/error")
		}
	}
	return result
}

func scanReaderOptions() callScanOptions {
	return callScanOptions{Channel: "served", Threads: 10, Messages: 10, Page: 1}
}
func scanReaderMessage(id string) surface.MessagePage {
	return surface.MessagePage{Type: surface.PublicThread, Messages: []surface.HistoryMessage{{Ref: surface.MessageRef{Conv: traversalThread("a", false).Conv, ID: id}, Type: surface.PublicThread, Text: "secret body"}}}
}
func scanReaderPrefix() []callScanStep {
	return []callScanStep{
		{threads: true, threadPage: surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false)}, Next: "next"}},
		{messagePage: scanReaderMessage("one")},
	}
}
func assertScanStatus(t *testing.T, result callScanResult, reason string, discard bool) {
	t.Helper()
	if result.Status != (callTraversalStatus{Reason: reason, Discard: discard, Exhausted: reason == "exhausted", Unsearched: reason != "exhausted"}) {
		t.Fatalf("status: %+v", result.Status)
	}
	if discard && (len(result.References.Candidates) != 0 || len(result.References.Messages) != 0) {
		t.Fatalf("retained tentative references: %+v", result)
	}
}

func TestCallScanReaderAuthorizesEveryPageAndKeepsOnlyReferences(t *testing.T) {
	steps := append(scanReaderPrefix(), callScanStep{threads: true}, callScanStep{threads: true})
	result := scanReaderScript(t, scanReaderOptions(), steps)
	assertScanStatus(t, result, "exhausted", false)
	want := callTraversalDelta{Candidates: []surface.Conversation{traversalThread("a", false).Conv}, Messages: []surface.MessageRef{scanReaderMessage("one").Messages[0].Ref}}
	if !reflect.DeepEqual(result.References, want) {
		t.Fatal(result)
	}
}

func TestCallScanReaderRefusalStopsAndDiscardsEarlierReferences(t *testing.T) {
	for _, at := range []int{0, 1, 2} {
		t.Run(fmt.Sprint(at), func(t *testing.T) {
			steps := append(scanReaderPrefix()[:at], callScanStep{threads: at != 1, deny: true})
			result := scanReaderScript(t, scanReaderOptions(), steps)
			assertScanStatus(t, result, "authorization", true)
		})
	}
}

func TestCallScanReaderMessageContinuationRequiresCurrentAuthorization(t *testing.T) {
	steps := scanReaderPrefix()
	steps[1].messagePage.Before = "more"
	steps = append(steps, callScanStep{deny: true})
	assertScanStatus(t, scanReaderScript(t, scanReaderOptions(), steps), "authorization", true)
}

func TestCallScanReaderUnsafeAndContradictoryPagesDiscardEverything(t *testing.T) {
	for _, kind := range []string{"cross-channel-thread", "private-thread", "private-message", "cross-channel-message", "oversized-thread", "oversized-message"} {
		t.Run(kind, func(t *testing.T) {
			steps := scanReaderPrefix()
			bad := callScanStep{threads: true, threadPage: surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false)}}}
			reason := "unsafe"
			switch kind {
			case "cross-channel-thread":
				bad.threadPage.Threads[0].Conv.Channel = "other"
			case "private-thread":
				bad.threadPage.Threads[0].Type = surface.PrivateThread
			case "oversized-thread":
				bad.threadPage.Threads = append(bad.threadPage.Threads, traversalThread("b", false))
				reason = "invalid"
			default:
				steps[1].messagePage.Before = "more"
				bad = callScanStep{messagePage: scanReaderMessage("two")}
				switch kind {
				case "private-message":
					bad.messagePage.Type = surface.PrivateThread
				case "cross-channel-message":
					bad.messagePage.Messages[0].Ref.Conv.Channel = "other"
				case "oversized-message":
					bad.messagePage.Messages = append(bad.messagePage.Messages, bad.messagePage.Messages[0])
					reason = "invalid"
				}
			}
			result := scanReaderScript(t, scanReaderOptions(), append(steps, bad))
			assertScanStatus(t, result, reason, true)
		})
	}
}

func TestCallScanReaderReadErrorsStopThroughReadFailed(t *testing.T) {
	for _, threads := range []bool{true, false} {
		t.Run(fmt.Sprint(threads), func(t *testing.T) {
			steps := scanReaderPrefix()
			if !threads {
				steps[1].messagePage.Before = "more"
			}
			result := scanReaderScript(t, scanReaderOptions(), append(steps, callScanStep{threads: threads, err: errors.New("secret read error")}))
			assertScanStatus(t, result, "read_failed", false)
			if len(result.References.Messages) != 1 {
				t.Fatal("ordinary failure lost tentative partial result")
			}
		})
	}
}

func TestCallScanReaderCyclesDiscardEarlierReferences(t *testing.T) {
	for _, threads := range []bool{true, false} {
		t.Run(fmt.Sprint(threads), func(t *testing.T) {
			steps := scanReaderPrefix()
			if threads {
				steps = append(steps, callScanStep{threads: true, threadPage: surface.ThreadPage{Next: "other"}}, callScanStep{threads: true, threadPage: surface.ThreadPage{Next: "next"}})
			} else {
				steps[1].messagePage.Before = "first"
				steps = append(steps, callScanStep{messagePage: surface.MessagePage{Type: surface.PublicThread, Before: "second"}}, callScanStep{messagePage: surface.MessagePage{Type: surface.PublicThread, Before: "first"}})
			}
			assertScanStatus(t, scanReaderScript(t, scanReaderOptions(), steps), "progress", true)
		})
	}
}

func TestCallScanReaderBudgetsEmptyAndDuplicatePages(t *testing.T) {
	for _, mode := range []string{"empty-threads", "duplicate-threads", "empty-messages", "duplicate-messages"} {
		t.Run(mode, func(t *testing.T) {
			options := scanReaderOptions()
			var steps []callScanStep
			reason := "thread_budget"
			if strings.HasSuffix(mode, "threads") {
				options.Threads = 3
				for i := 0; i < 3; i++ {
					page := surface.ThreadPage{Next: fmt.Sprint(i)}
					if mode == "duplicate-threads" {
						page.Threads = []surface.ChatThread{traversalThread("a", false)}
					}
					steps = append(steps, callScanStep{threads: true, threadPage: page})
					if i == 0 && mode == "duplicate-threads" {
						steps = append(steps, callScanStep{messagePage: scanReaderMessage("one")})
					}
				}
			} else {
				reason = "message_budget"
				options.Messages = 3
				steps = append(steps, scanReaderPrefix()[0])
				for i := 0; i < 3; i++ {
					page := surface.MessagePage{Type: surface.PublicThread, Before: fmt.Sprint(i)}
					if mode == "duplicate-messages" {
						page = scanReaderMessage("one")
						page.Before = fmt.Sprint(i)
					}
					steps = append(steps, callScanStep{messagePage: page})
				}
			}
			result := scanReaderScript(t, options, steps)
			assertScanStatus(t, result, reason, false)
			if strings.HasPrefix(mode, "duplicate") && len(result.References.Messages) != 1 {
				t.Fatal(result)
			}
		})
	}
}

func TestCallScanReaderReservesPageCapacity(t *testing.T) {
	options := scanReaderOptions()
	options.Threads = 5
	options.Messages = 3
	options.Page = 2
	threadCapacity, messageCapacity := 0, 0
	callbacks := callScanCallbacks{
		Authorize: func(_ context.Context, read callTraversalRead) error { return nil },
		ListThreads: func(_ context.Context, _ string, q surface.ThreadQuery) (surface.ThreadPage, error) {
			threadCapacity += q.Limit
			if threadCapacity > 5 {
				t.Fatal("thread capacity exceeded")
			}
			if threadCapacity == 2 {
				return surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false)}, Next: "more"}, nil
			}
			return surface.ThreadPage{Next: fmt.Sprint(threadCapacity)}, nil
		},
		ReadMessages: func(_ context.Context, _ surface.Conversation, q surface.MessageQuery) (surface.MessagePage, error) {
			messageCapacity += q.Limit
			if messageCapacity > 3 {
				t.Fatal("message capacity exceeded")
			}
			return surface.MessagePage{Type: surface.PublicThread, Before: fmt.Sprint(messageCapacity)}, nil
		},
	}
	result, err := readCallScan(context.Background(), options, callbacks)
	if err != nil {
		t.Fatal(err)
	}
	assertScanStatus(t, result, "message_budget", false)
	if threadCapacity != 2 || messageCapacity != 3 {
		t.Fatal(threadCapacity, messageCapacity)
	}
	// No candidates: reserve 2+2+1 places even though all pages are empty.
	callbacks.ListThreads = func(_ context.Context, _ string, q surface.ThreadQuery) (surface.ThreadPage, error) {
		threadCapacity += q.Limit
		if threadCapacity > 5 {
			t.Fatal("thread capacity exceeded")
		}
		return surface.ThreadPage{Next: fmt.Sprint(threadCapacity)}, nil
	}
	threadCapacity = 0
	result, err = readCallScan(context.Background(), options, callbacks)
	if err != nil {
		t.Fatal(err)
	}
	assertScanStatus(t, result, "thread_budget", false)
	if threadCapacity != 5 {
		t.Fatal(threadCapacity)
	}
}

func TestCallScanReaderCancellationBarriers(t *testing.T) {
	for _, where := range []string{"before", "authorization", "thread-read", "message-read"} {
		t.Run(where, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			entered, release := make(chan struct{}), make(chan struct{})
			barrier := func() { close(entered); <-release }
			reads := 0
			callbacks := callScanCallbacks{
				Authorize: func(_ context.Context, _ callTraversalRead) error {
					if where == "authorization" {
						barrier()
					}
					return nil
				},
				ListThreads: func(_ context.Context, _ string, _ surface.ThreadQuery) (surface.ThreadPage, error) {
					reads++
					if where == "thread-read" {
						barrier()
					}
					return surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false)}}, nil
				},
				ReadMessages: func(_ context.Context, _ surface.Conversation, _ surface.MessageQuery) (surface.MessagePage, error) {
					reads++
					barrier()
					return scanReaderMessage("one"), nil
				},
			}
			if where == "before" {
				cancel()
			}
			done := make(chan callScanResult, 1)
			go func() {
				result, err := readCallScan(ctx, scanReaderOptions(), callbacks)
				if err != nil {
					t.Error(err)
				}
				done <- result
			}()
			if where != "before" {
				<-entered
				cancel()
				close(release)
			}
			result := <-done
			assertScanStatus(t, result, "cancelled", true)
			want := map[string]int{"before": 0, "authorization": 0, "thread-read": 1, "message-read": 2}[where]
			if reads != want {
				t.Fatalf("reads=%d, want %d", reads, want)
			}
		})
	}
}

func TestCallScanReaderInvalidInputsNeverInvokeCallbacks(t *testing.T) {
	callbacks := callScanCallbacks{
		Authorize: func(context.Context, callTraversalRead) error { t.Fatal("invalid scan authorized"); return nil },
		ListThreads: func(context.Context, string, surface.ThreadQuery) (surface.ThreadPage, error) {
			t.Fatal("invalid scan read")
			return surface.ThreadPage{}, nil
		},
		ReadMessages: func(context.Context, surface.Conversation, surface.MessageQuery) (surface.MessagePage, error) {
			t.Fatal("invalid scan read")
			return surface.MessagePage{}, nil
		},
	}
	for _, field := range []string{"channel", "threads", "messages", "page-zero", "page-large", "authorize", "list", "read", "context"} {
		t.Run(field, func(t *testing.T) {
			options, cb := scanReaderOptions(), callbacks
			ctx := context.Background()
			switch field {
			case "channel":
				options.Channel = ""
			case "threads":
				options.Threads = 0
			case "messages":
				options.Messages = 0
			case "page-zero":
				options.Page = 0
			case "page-large":
				options.Page = 101
			case "authorize":
				cb.Authorize = nil
			case "list":
				cb.ListThreads = nil
			case "read":
				cb.ReadMessages = nil
			case "context":
				ctx = nil
			}
			if _, err := readCallScan(ctx, options, cb); err == nil {
				t.Fatal("invalid inputs accepted")
			}
		})
	}
}

func TestCallScanReaderCancelledReadDiscardsEarlierReferences(t *testing.T) {
	for _, kind := range []string{"thread-error", "message-error", "thread-success", "message-success"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			entered, release := make(chan struct{}), make(chan struct{})
			threadReads, messageReads := 0, 0
			complete := func() error {
				close(entered)
				<-release
				if strings.HasSuffix(kind, "error") {
					return fmt.Errorf("secret read error: %w", ctx.Err())
				}
				return nil
			}
			callbacks := callScanCallbacks{
				Authorize: func(context.Context, callTraversalRead) error { return nil },
				ListThreads: func(context.Context, string, surface.ThreadQuery) (surface.ThreadPage, error) {
					threadReads++
					if threadReads == 1 {
						return surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("a", false)}, Next: "more"}, nil
					}
					if threadReads != 2 || !strings.HasPrefix(kind, "thread") {
						t.Error("unexpected subsequent thread read")
						return surface.ThreadPage{}, errors.New("unexpected")
					}
					return surface.ThreadPage{Threads: []surface.ChatThread{traversalThread("b", false)}}, complete()
				},
				ReadMessages: func(context.Context, surface.Conversation, surface.MessageQuery) (surface.MessagePage, error) {
					messageReads++
					if messageReads == 1 {
						page := scanReaderMessage("one")
						if strings.HasPrefix(kind, "message") {
							page.Before = "more"
						}
						return page, nil
					}
					if messageReads != 2 || !strings.HasPrefix(kind, "message") {
						t.Error("unexpected subsequent message read")
						return surface.MessagePage{}, errors.New("unexpected")
					}
					return scanReaderMessage("two"), complete()
				},
			}
			done := make(chan callScanResult, 1)
			go func() {
				result, err := readCallScan(ctx, scanReaderOptions(), callbacks)
				if err != nil {
					t.Error(err)
				}
				done <- result
			}()
			<-entered
			cancel()
			close(release)
			assertScanStatus(t, <-done, "cancelled", true)
			if threadReads+messageReads != 3 {
				t.Fatal(threadReads, messageReads)
			}
		})
	}
}

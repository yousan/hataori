package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// Only the envelope and ACK bytes are replayed service facts. Presses below
// are explicitly normalized test facts, not evidence of author admission,
// payload-to-choice decoding, replay suppression or a Slack UI time guarantee.
func interactiveACKWriter(t *testing.T, pair socketAckPair) func(context.Context) error {
	t.Helper()
	env := decodeSocketCapture(t, pair.frame)
	if env.Kind != socketEnvelopeInteractive {
		t.Fatal("fixture is not a button envelope")
	}
	want, err := json.Marshal(socketAckWire{EnvelopeID: readSocketAckRecord(t, pair.ack)})
	if err != nil {
		t.Fatal(err)
	}
	return func(context.Context) error {
		frame, err := encodeSocketAck(env)
		if err != nil {
			return err
		}
		if !bytes.Equal(frame, want) {
			t.Errorf("ACK bytes = %s, want recorded delivery ACK %s", frame, want)
			return errors.New("ACK differs from recording")
		}
		return nil
	}
}

var interactiveACKPairs = []socketAckPair{
	{"person-2026-11-28/00031-envelope.json", "person-2026-11-28/00032-ack.json"},
	{"person-2026-11-28/00034-envelope.json", "person-2026-11-28/00035-ack.json"},
	{"person-2026-11-28/00037-envelope.json", "person-2026-11-28/00052-ack.json"},
}

func interactiveNormalizedPress(token string) choicePress {
	return choicePress{
		Author: surface.Author{Kind: surface.Person, ID: "normalized-actor"},
		Ref: surface.MessageRef{
			Conv: surface.Conversation{Channel: "normalized-channel", Thread: "normalized-root"},
			ID:   "normalized-choice-message",
		},
		Token: token,
	}
}

type interactiveACKResult struct {
	outcome ackDispatchOutcome
	err     error
}

func startInteractiveACK(ctx context.Context, q *dispatchQueue, press choicePress, writer func(context.Context) error, choose func(surface.Selection)) <-chan interactiveACKResult {
	done := make(chan interactiveACKResult, 1)
	go func() {
		outcome, err := acknowledgeAndDispatch(ctx, q, press.Ref.Conv, writer, func() {
			dispatchChoice(ctx, press, choose)
		})
		done <- interactiveACKResult{outcome, err}
	}()
	return done
}

// This is a bounded test deadline in synctest's virtual clock, not a service
// deadline. A sink-coupled ACK must fail here instead of hanging the suite.
func awaitInteractiveACK(t *testing.T, done <-chan interactiveACKResult) interactiveACKResult {
	t.Helper()
	select {
	case got := <-done:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("ACK dispatch waited for blocked choice completion")
		return interactiveACKResult{}
	}
}

func TestInteractiveACKFinishesBeforeChoiceAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(1)
		defer q.cancel()
		releaseWriter := make(chan struct{})
		defer close(releaseWriter)
		write := interactiveACKWriter(t, interactiveACKPairs[0])
		writerStarted, writerFinished, called := false, false, false
		press := interactiveNormalizedPress("first")
		done := startInteractiveACK(context.Background(), q, press, func(ctx context.Context) error {
			writerStarted = true
			<-releaseWriter
			if err := write(ctx); err != nil {
				return err
			}
			writerFinished = true
			return nil
		}, func(surface.Selection) {
			called = true
			if !writerFinished {
				t.Error("choice sink invoked before recorded ACK finished")
			}
		})
		synctest.Wait()
		q.mu.Lock()
		pending := q.pending
		q.mu.Unlock()
		if !writerStarted || called || pending != 0 {
			t.Fatalf("before writer finishes: started=%v, sink=%v, pending=%d", writerStarted, called, pending)
		}
		releaseWriter <- struct{}{}
		got := awaitInteractiveACK(t, done)
		synctest.Wait()
		if got.err != nil || got.outcome.state != ackAdmitted || !called || !writerFinished {
			t.Fatalf("dispatch = %+v, sink=%v, writer finished=%v", got, called, writerFinished)
		}
		dispatchResult(t, got.outcome.result, nil)
	})
}

func TestInteractiveACKWhileChoiceBlockedPreservesOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.cancel()
		releaseChoice := make(chan struct{})
		defer close(releaseChoice)
		var started, finished []surface.Selection
		choose := func(selection surface.Selection) {
			started = append(started, selection)
			if selection.Token == "first" {
				<-releaseChoice
			}
			finished = append(finished, selection)
		}
		var results []ackDispatchOutcome
		for i, token := range []string{"first", "second", "saturated"} {
			press := interactiveNormalizedPress(token)
			acked := false
			write := interactiveACKWriter(t, interactiveACKPairs[i])
			got := awaitInteractiveACK(t, startInteractiveACK(context.Background(), q, press, func(ctx context.Context) error {
				if err := write(ctx); err != nil {
					return err
				}
				acked = true
				return nil
			}, choose))
			synctest.Wait()
			if !acked || len(started) != 1 || len(finished) != 0 {
				t.Fatalf("press %d: ACK=%v, started=%v, finished=%v", i, acked, started, finished)
			}
			if i == 2 {
				if got.err != errDispatchFull || got.outcome.state != ackUndelivered || got.outcome.result != nil {
					t.Fatalf("saturation after recorded ACK = %+v", got)
				}
				continue
			}
			if got.err != nil || got.outcome.state != ackAdmitted || got.outcome.result == nil {
				t.Fatalf("press %d: dispatch = %+v", i, got)
			}
			select {
			case <-got.outcome.result:
				t.Fatalf("press %d reported completion while first choice blocked", i)
			default:
			}
			results = append(results, got.outcome)
		}
		releaseChoice <- struct{}{}
		synctest.Wait()
		for _, result := range results {
			dispatchResult(t, result.result, nil)
		}
		var want []surface.Selection
		for _, token := range []string{"first", "second"} {
			press := interactiveNormalizedPress(token)
			want = append(want, surface.Selection{Author: press.Author, Ref: press.Ref, Token: press.Token, Tokens: []string{press.Token}})
		}
		if !reflect.DeepEqual(started, want) || !reflect.DeepEqual(finished, want) {
			t.Fatalf("choice order/content: started=%v, finished=%v, want=%v", started, finished, want)
		}
	})
}

func TestInteractiveACKWriterFailureAndPostACKCancellation(t *testing.T) {
	// Synthetic writer failure and cancellation schedules around real frames;
	// these are not captured service failures or service redelivery evidence.
	writeErr := errors.New("synthetic socket writer failure")
	for _, mode := range []string{"writer failure", "context canceled after ACK", "queue canceled after ACK"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := newDispatchQueue(1)
				defer q.cancel()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				write := interactiveACKWriter(t, interactiveACKPairs[0])
				attempted, called := false, false
				got := awaitInteractiveACK(t, startInteractiveACK(ctx, q, interactiveNormalizedPress("refused"), func(ctx context.Context) error {
					attempted = true
					if err := write(ctx); err != nil {
						return err
					}
					switch mode {
					case "writer failure":
						return writeErr
					case "context canceled after ACK":
						cancel()
					case "queue canceled after ACK":
						q.cancel()
					}
					return nil
				}, func(surface.Selection) { called = true }))
				synctest.Wait()
				wantState, wantErr := ackUndelivered, error(context.Canceled)
				if mode == "writer failure" {
					wantState, wantErr = ackUnadmitted, writeErr
				} else if mode == "queue canceled after ACK" {
					wantErr = errDispatchClosed
				}
				if !attempted || called || got.outcome.state != wantState || got.outcome.result != nil || !errors.Is(got.err, wantErr) {
					t.Fatalf("dispatch=%+v, writer attempted=%v, sink=%v; want state=%v, error=%v", got, attempted, called, wantState, wantErr)
				}
			})
		})
	}
}

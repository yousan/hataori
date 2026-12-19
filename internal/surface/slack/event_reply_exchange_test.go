package slack

import (
	"bytes"
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/yousan/hataori/internal/surface"
)

// All correlated identities below belong to person-2026-11-28. Targets are
// explicitly supplied verified fixture facts, not authenticated by this test.
// The post response is replayed as an injected reply outcome; this is not a
// recording of a live event/reply exchange or evidence of driver integration.
func TestEventReplyExchangeCapturedACKsWhilePostWaits(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		name := "accepted"
		if uncertain {
			name = "lost response"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const run = "person-2026-11-28/"
				const workspace = "T0000000022"
				conv := surface.Conversation{Channel: "C0000000005"}
				other := surface.Conversation{Channel: "D0000000007"}
				capture := loadPostAckCapture(t, run+"00006-person-root.json")
				if capture.pending != conv {
					t.Fatal("post capture does not name the verified conversation")
				}
				const key = "event-reply-1"
				content := exchangeContent(t, conv, "reply", key)
				wantBody, err := encodePostRequest(content)
				if err != nil {
					t.Fatal(err)
				}
				inbound, outbound := newDispatchQueue(4), newDeliveryQueue(4)
				executor := &deliveryExecutor{queue: outbound}
				release := make(chan struct{})
				defer func() {
					// Also unblock workers when a named assertion fails.
					select {
					case <-release:
					default:
						close(release)
					}
					inbound.cancel()
					outbound.cancel()
					synctest.Wait()
				}()
				var tr deliveryTrace
				var sinks, independent, reads, posts atomic.Int32
				started := make(chan struct{}, 1)
				type replyResult struct {
					ref surface.MessageRef
					err error
				}
				replied := make(chan replyResult, 2)
				callbacks := deliveryCallbacks{
					// Synthetic normalized complete history, not a Slack capture.
					history: func(_ context.Context, got surface.Conversation, gotKey string) (deliveryHistory, error) {
						reads.Add(1)
						return executorHistory(got, gotKey, surface.MessageRef{}), nil
					},
					post: func(ctx context.Context, got surface.Conversation, gotKey string) (deliveryResult, error) {
						return exchangePost(ctx, func(_ context.Context, body []byte) postHTTPResult {
							posts.Add(1)
							if !bytes.Equal(body, wantBody) {
								t.Error("reply exchange did not receive the bound encoded request")
								return postHTTPResult{Err: errors.New("unexpected request")}
							}
							started <- struct{}{}
							<-release
							if uncertain {
								// Injected transport failure; no fabricated service payload.
								return postHTTPResult{Err: errors.New("reply response lost")}
							}
							return capture.result
						}, got, gotKey, content)
					},
				}
				d := newEventDelivery(inbound, func(item eventDeliveryItem) error {
					if item.Workspace != workspace {
						t.Error("sink workspace differs from verified target")
					}
					if item.EventID == "Ev0000000009" && item.Conversation == other {
						independent.Add(1)
						return nil
					}
					if item.EventID != "Ev0000000019" || item.Conversation != conv {
						t.Error("sink event differs from verified target")
						return errors.New("unexpected event")
					}
					sinks.Add(1)
					ref, err := executor.deliver(context.Background(), item.Conversation, key, callbacks)
					replied <- replyResult{ref, err}
					return err
				})
				type received struct {
					out eventDeliveryOutcome
					err error
				}
				receive := func(envelope, ack string, target surface.Conversation) <-chan received {
					body := socketBody(t, run+envelope)
					writer := socketEventWriter(t, &tr, run+envelope, run+ack, nil)
					done := make(chan received, 1)
					go func() {
						out, err := exchangeSocketEvent(context.Background(), d, workspace, target, body, writer)
						done <- received{out, err}
					}()
					return done
				}
				outcome := func(done <-chan received, status eventDeliveryStatus) eventDeliveryOutcome {
					t.Helper()
					select {
					case got := <-done:
						if got.err != nil || got.out.Status != status {
							t.Fatalf("event exchange = %+v, %v; want %v", got.out, got.err, status)
						}
						return got.out
					default:
						t.Fatal("event exchange waited for sink completion")
						return eventDeliveryOutcome{}
					}
				}
				first := receive("00054-envelope.json", "00057-ack.json", conv)
				synctest.Wait()
				tr.mu.Lock()
				firstACK := len(tr.entries) == 1 && tr.entries[0] == "ack "+readSocketAckRecord(t, run+"00057-ack.json")
				tr.mu.Unlock()
				if !firstACK {
					t.Fatal("initial envelope must ACK before sink completion")
				}
				select {
				case <-started:
				default:
					t.Fatal("post exchange must start while its own inbound sink waits")
				}
				pending := outcome(first, eventDeliveryDispatched)
				deliveryPending(t, pending.Result)
				retry := receive("00056-envelope.json", "00058-ack.json", conv)
				next := receive("00028-envelope.json", "00029-ack.json", other)
				synctest.Wait()
				if dup := outcome(retry, eventDeliveryDuplicate); dup.Receipt != eventReceiptInFlight {
					t.Fatalf("blocked reply retry receipt = %v", dup.Receipt)
				}
				deliveryEnded(t, outcome(next, eventDeliveryDispatched).Result, eventDeliveryCompleted)
				// Concurrent envelopes may ACK in either order. Require each exact
				// frame before the original sink completes, without a timing sleep.
				tr.mu.Lock()
				entries := append([]string(nil), tr.entries...)
				tr.mu.Unlock()
				for _, ack := range []string{"00057-ack.json", "00058-ack.json", "00029-ack.json"} {
					want, count := "ack "+readSocketAckRecord(t, run+ack), 0
					for _, entry := range entries {
						if entry == want {
							count++
						}
					}
					if count != 1 {
						t.Errorf("each envelope must ACK before sink completion: %s occurred %d times", ack, count)
					}
				}
				deliveryPending(t, pending.Result)
				if len(replied) != 0 || sinks.Load() != 1 || independent.Load() != 1 || posts.Load() != 1 || reads.Load() != 1 {
					t.Fatal("blocked post must leave one sink pending and an independent conversation runnable")
				}
				close(release)
				synctest.Wait()
				wantStatus, wantReceipt := eventDeliveryCompleted, eventReceiptDelivered
				wantRef := surface.MessageRef{Conv: conv, ID: "1000000000.527729"}
				var wantErr error
				if uncertain {
					wantStatus, wantReceipt = eventDeliveryUnresolved, eventReceiptInFlight
					wantRef, wantErr = surface.MessageRef{}, errPostAckTransport
				}
				deliveryEnded(t, pending.Result, wantStatus)
				select {
				case got := <-replied:
					if got.ref != wantRef || got.err != wantErr {
						t.Fatalf("reply after release = %+v; want %+v, %v", got, wantRef, wantErr)
					}
				default:
					t.Fatal("same-conversation reply must complete after post release")
				}
				last := receive("00059-envelope.json", "00060-ack.json", conv)
				synctest.Wait()
				if dup := outcome(last, eventDeliveryDuplicate); dup.Receipt != wantReceipt {
					t.Fatalf("reply retry receipt = %v; want %v", dup.Receipt, wantReceipt)
				}
				if sinks.Load() != 1 || posts.Load() != 1 || reads.Load() != 1 {
					t.Fatal("duplicate inbound delivery must not retry the sink, reconcile or repost its reply")
				}
			})
		})
	}
}

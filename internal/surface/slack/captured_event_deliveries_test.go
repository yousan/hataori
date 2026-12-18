package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// capturedSinkHold is how long the sink stays blocked in synctest time.
const capturedSinkHold = 10 * time.Second

// capturedEventDelivery is one recorded events_api frame of a run.
type capturedEventDelivery struct {
	name string // capture path under socketCaptures
	env  socketEnvelope
	conv surface.Conversation
	ack  string // the run's recorded ACK for this envelope ID, or ""
}

// capturedEventDeliveries returns every events_api frame the run received, in
// recorded order, with the conversation its event names and the ACK the run
// recorded for its envelope ID. Every frame must verify against team.
func capturedEventDeliveries(t *testing.T, run, team string) []capturedEventDelivery {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(socketCaptures, run, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("%s: no captures", run)
	}
	recorded := map[string]string{} // envelope ID -> first recorded ACK
	var received []string
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			Source string `json:"source"`
		}
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatal(err)
		}
		name := strings.TrimPrefix(filepath.ToSlash(path), socketCaptures)
		switch record.Source {
		case "socket-send":
			if id := readSocketAckRecord(t, name); recorded[id] == "" {
				recorded[id] = name
			}
		case "socket-receive":
			received = append(received, name)
		}
	}
	var out []capturedEventDelivery
	for _, name := range received {
		env := decodeSocketCapture(t, name)
		if env.Kind != socketEnvelopeEvent {
			continue
		}
		facts, err := decodeEventCallbackWire(team, socketBody(t, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var event struct {
			Channel string `json:"channel"`
		}
		if err := json.Unmarshal(facts.Event, &event); err != nil || event.Channel == "" {
			t.Fatalf("%s: event names no channel", name)
		}
		out = append(out, capturedEventDelivery{
			name: name, env: env, conv: surface.Conversation{Channel: event.Channel}, ack: recorded[env.AckID],
		})
	}
	return out
}

// Every committed events_api delivery of each run goes through the verified
// exchange in recorded order, on one coordinator per run, while the sink is
// blocked for capturedSinkHold. Each delivery is acknowledged with its own
// envelope ID before the exchange returns, within a second, and, while the
// sink is blocked, before any sink call completes. Each distinct event reaches
// the sink exactly once with its first delivery's payload.
//
// In the person run, Slack resent the never-acknowledged retry-1 frame byte for
// byte (00063, 00064). Both copies are acknowledged with that one envelope ID
// and reported in flight; the retry-2 frame (00065) arrives only after the sink
// is released and reports delivered.
func TestVerifiedEventExchangeEveryCapturedDelivery(t *testing.T) {
	for _, run := range []struct {
		name, team                       string
		deliveries, events, recordedACKs int
		repeated                         [2]string // one frame Slack resent unchanged
		afterRelease                     string    // received after the sink is released
	}{
		{name: "ack-2026-11-28", team: "T0000000008", deliveries: 6, events: 2, recordedACKs: 3},
		{name: "bot-2026-11-28", team: "T0000000058", deliveries: 50, events: 50, recordedACKs: 50},
		{name: "formats-2026-11-28", team: "T0000000015", deliveries: 9, events: 9, recordedACKs: 9},
		{name: "person-2026-11-28", team: "T0000000022", deliveries: 19, events: 14, recordedACKs: 15,
			repeated:     [2]string{"person-2026-11-28/00063-envelope.json", "person-2026-11-28/00064-envelope.json"},
			afterRelease: "person-2026-11-28/00065-envelope.json"},
		{name: "webhooks-2026-11-28", team: "T0000000012", deliveries: 4, events: 4, recordedACKs: 4},
	} {
		t.Run(run.name, func(t *testing.T) {
			deliveries := capturedEventDeliveries(t, run.name, run.team)
			first := map[string]capturedEventDelivery{}
			recordedACKs := 0
			for _, c := range deliveries {
				if _, seen := first[c.env.Event.ID]; !seen {
					first[c.env.Event.ID] = c
				}
				if c.ack != "" {
					recordedACKs++
				}
			}
			if len(deliveries) != run.deliveries || len(first) != run.events || recordedACKs != run.recordedACKs {
				t.Fatalf("corpus: %d deliveries, %d distinct events, %d recorded ACKs; want %d, %d, %d",
					len(deliveries), len(first), recordedACKs, run.deliveries, run.events, run.recordedACKs)
			}
			if run.repeated[0] != "" && !bytes.Equal(socketBody(t, run.repeated[0]), socketBody(t, run.repeated[1])) {
				t.Fatalf("%s and %s are not one repeated frame", run.repeated[0], run.repeated[1])
			}

			synctest.Test(t, func(t *testing.T) {
				// Made inside the bubble, so a blocked sink is durably blocked.
				release := make(chan struct{})
				block := map[string]chan struct{}{}
				for id := range first {
					block[id] = release
				}
				q := newDispatchQueue(64)
				defer q.close()
				var tr deliveryTrace
				d := newEventDelivery(q, tr.sink(block, nil))
				ctx := context.Background()
				start := time.Now()
				released := false
				defer func() {
					if !released {
						close(release) // let q.close return after a failure
					}
				}()
				results := map[string]<-chan eventDeliveryResult{}
				acks := map[string]int{} // envelope ID -> ACKs written
				// ended checks that every dispatched event has completed.
				ended := func() {
					synctest.Wait()
					for id, result := range results {
						select {
						case got, ok := <-result:
							if !ok || got.Status != eventDeliveryCompleted || got.Obligation != nil {
								t.Fatalf("result of %s = %+v, open = %v; want completed", id, got, ok)
							}
						default:
							t.Fatalf("no result for %s after the sink was released", id)
						}
						delete(results, id)
					}
				}
				releaseSink := func() {
					if time.Since(start) >= capturedSinkHold {
						t.Fatalf("replay outlasted the sink hold: %v", time.Since(start))
					}
					time.Sleep(time.Until(start.Add(capturedSinkHold)))
					close(release)
					released = true
					ended()
				}

				for _, c := range deliveries {
					if c.name == run.afterRelease {
						releaseSink()
					}
					synctest.Wait()
					tr.mu.Lock()
					before := len(tr.entries)
					tr.mu.Unlock()
					// The exchange runs beside this goroutine, so an ACK that
					// waits for the blocked sink fails here, not as a deadlock.
					type exchanged struct {
						out  eventDeliveryOutcome
						err  error
						took time.Duration
					}
					returned := make(chan exchanged, 1)
					frame, write := socketBody(t, c.name), socketEventWriter(t, &tr, c.name, c.ack, nil)
					go func() {
						sent := time.Now()
						out, err := exchangeVerifiedSocketEvent(ctx, d, run.team, c.conv, frame, write)
						returned <- exchanged{out, err, time.Since(sent)}
					}()
					synctest.Wait()
					var r exchanged
					select {
					case r = <-returned:
					default:
						t.Fatalf("%s: ACK within one second: the exchange has not returned while the sink is blocked", c.name)
					}
					if r.took >= time.Second {
						t.Fatalf("%s: ACK within one second: took %v", c.name, r.took)
					}
					out, err := r.out, r.err

					// ACK before the next delivery and before any sink call completes.
					tr.mu.Lock()
					added := append([]string(nil), tr.entries[before:]...)
					var done []string
					for _, e := range tr.entries {
						if strings.HasPrefix(e, "done ") {
							done = append(done, e)
						}
					}
					tr.mu.Unlock()
					var ackEntries []string
					for _, e := range added {
						if strings.HasPrefix(e, "ack ") {
							ackEntries = append(ackEntries, e)
						}
					}
					if len(ackEntries) != 1 || len(added) == 0 || added[0] != "ack "+c.env.AckID {
						t.Fatalf("%s: one own ACK per delivery: trace added %q, want first and only ACK %q",
							c.name, added, "ack "+c.env.AckID)
					}
					acks[c.env.AckID]++
					if !released && len(done) != 0 {
						t.Fatalf("%s: ACK before any sink call completes: sink completed %q while blocked", c.name, done)
					}

					// Duplicate event IDs never reach the sink again.
					id := c.env.Event.ID
					if first[id].name == c.name {
						if err != nil || out.Status != eventDeliveryDispatched || out.Result == nil {
							t.Fatalf("%s: first delivery of %s: outcome %+v, %v; want dispatched", c.name, id, out, err)
						}
						if !released {
							deliveryPending(t, out.Result)
						}
						results[id] = out.Result
						continue
					}
					want := eventReceiptInFlight
					if released {
						want = eventReceiptDelivered
					}
					if err != nil || out.Status != eventDeliveryDuplicate || out.Receipt != want || out.Result != nil || out.Obligation != nil {
						t.Fatalf("%s: duplicate of %s: outcome %+v, %v; want duplicate with receipt %v", c.name, id, out, err, want)
					}
				}
				if !released {
					releaseSink()
				}
				ended() // first deliveries received after the release, if any

				if run.repeated[0] != "" {
					id := decodeSocketCapture(t, run.repeated[0]).AckID
					if acks[id] != 2 {
						t.Fatalf("repeated frame %s acknowledged %d times, want 2", id, acks[id])
					}
				}
				total := 0
				for _, n := range acks {
					total += n
				}
				if total != len(deliveries) {
					t.Fatalf("%d ACKs for %d deliveries", total, len(deliveries))
				}

				// One sink item per distinct event, with the first delivery's payload.
				tr.mu.Lock()
				items := append([]eventDeliveryItem(nil), tr.items...)
				tr.mu.Unlock()
				if len(items) != len(first) {
					t.Fatalf("sink received %d items for %d distinct events", len(items), len(first))
				}
				sunk := map[string]bool{}
				for _, item := range items {
					f, ok := first[item.EventID]
					if !ok || sunk[item.EventID] {
						t.Fatalf("sink item for %s is unexpected or repeated", item.EventID)
					}
					sunk[item.EventID] = true
					if item.Workspace != run.team || item.Conversation != f.conv || !bytes.Equal(item.Payload, f.env.Payload) {
						t.Fatalf("sink item for %s is not its first delivery %s: %+v", item.EventID, f.name, item)
					}
				}
			})
		})
	}
}

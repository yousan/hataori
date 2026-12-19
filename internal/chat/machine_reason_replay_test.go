package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/wire/golden"
)

// These are application-owned protocol goldens, not invented service output.
// Mutations below model old/future producers and opaque values explicitly.
func machineReasonEvent(t *testing.T, version, name string, mutate func(map[string]string)) control.Event {
	t.Helper()
	messages, err := golden.Read("../wire/testdata/protocol/" + version + ".jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var message struct{ Event control.Event }
	if err := json.Unmarshal(messages[name], &message); err != nil {
		t.Fatal(err)
	}
	e := message.Event
	if e.Kind != "machine_action" {
		t.Fatalf("golden %s/%s is not a machine_action", version, name)
	}
	if mutate != nil {
		var data map[string]string
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatal(err)
		}
		mutate(data)
		e.Data, err = json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
	}
	// newThread supplies thread 7 in c1; keep the golden's payload intact.
	e.Scope = channel
	return e
}

func TestMachineReasonDurableReplay(t *testing.T) {
	const (
		pendingEN = "The machine is unavailable; accepted actions wait for reconciliation. No pending stop has stopped anything."
		pendingJA = "マシンを利用できません。受け付けた操作は、状態の照合が済むまで待機します。保留中の停止は、まだ何も停止していません。"
		refusedEN = "Queued machine action refused: "
		refusedJA = "キューに入っていたマシン操作は拒否されました: "
	)
	for _, tc := range []struct {
		name, version, golden string
		mutate                func(map[string]string)
		en, ja                string
	}{
		{"pending", "4.21", "event-machine_action-pending.json", nil, pendingEN, pendingJA},
		{"refused", "4.17", "event-machine_action.json", nil,
			refusedEN + "the original request is no longer open", refusedJA + "元のリクエストはすでに終了しています"},
		{"historical_pending", "3.47", "event-machine_action.json", nil,
			"No stop has been performed; waiting for reconciliation.", "No stop has been performed; waiting for reconciliation."},
		{"historical_refused", "4.17", "event-machine_action.json", func(d map[string]string) { delete(d, "reason_code") },
			refusedEN + "the original request is no longer open", refusedJA + "the original request is no longer open"},
		{"opaque_pending_reason", "3.47", "event-machine_action.json", func(d map[string]string) { d["reason"] = "pendingreason.machine_unavailable" },
			"pendingreason.machine_unavailable", "pendingreason.machine_unavailable"},
		{"opaque_refused_reason", "4.17", "event-machine_action.json", func(d map[string]string) {
			delete(d, "reason_code")
			d["reason"] = "actionreason.held.not_open"
		}, refusedEN + "actionreason.held.not_open", refusedJA + "actionreason.held.not_open"},
		{"unknown_pending_code", "4.21", "event-machine_action-pending.json", func(d map[string]string) { d["reason_code"] = "future_pending_code" },
			"An accepted machine action is waiting.", "受け付けたマシン操作は待機しています。"},
		{"catalog_id_as_pending_code", "4.21", "event-machine_action-pending.json", func(d map[string]string) { d["reason_code"] = "pendingreason.machine_unavailable" },
			"An accepted machine action is waiting.", "受け付けたマシン操作は待機しています。"},
		{"unknown_refused_code", "4.17", "event-machine_action.json", func(d map[string]string) { d["reason_code"] = "future_refused_code" },
			refusedEN + "the queued action was refused", refusedJA + "キューに入っていた操作は拒否されました"},
		{"catalog_id_as_refused_code", "4.17", "event-machine_action.json", func(d map[string]string) { d["reason_code"] = "actionreason.held.not_open" },
			refusedEN + "the queued action was refused", refusedJA + "キューに入っていた操作は拒否されました"},
	} {
		for _, language := range []string{"", "en", "ja"} {
			t.Run(tc.name+"/language="+language, func(t *testing.T) {
				source := machineReasonEvent(t, tc.version, tc.golden, tc.mutate)
				want := tc.en
				if language == "ja" {
					want = tc.ja
				}
				root := t.TempDir()
				conv := surface.Conversation{Channel: channel, Thread: "a"}
				st := newThread(t, root, map[string][]surface.Conversation{"chat": {conv}})
				t.Cleanup(func() { st.Close() })
				appendEvent := func(e control.Event) uint64 {
					t.Helper()
					var pos uint64
					if err := st.Update(context.Background(), func(tx *store.Tx) (err error) {
						pos, err = tx.Append(context.Background(), e)
						return err
					}); err != nil {
						t.Fatal(err)
					}
					return pos
				}
				pos := appendEvent(source)
				// No presentation language or front end exists at append time.
				if err := st.Close(); err != nil {
					t.Fatal(err)
				}
				st = openStore(t, root)
				driver := newFlaky() // counts attempts even if the fake deduplicates
				for restart := 0; restart < 3; restart++ {
					if restart == 2 {
						// Exercise actual replay as well as ordinary cursor recovery.
						if _, err := st.DB.Exec(`DELETE FROM chat_cursors WHERE client = 'chat'`); err != nil {
							t.Fatal(err)
						}
					}
					// A dispatched machine action emits no notice. Its committed
					// cursor proves this reader has processed all prior events.
					barrier := machineReasonEvent(t, "4.17", "event-machine_action.json", func(d map[string]string) {
						d["state"], d["reason"] = "dispatched", ""
						delete(d, "reason_code")
					})
					last := appendEvent(barrier)
					c := &core.Core{Store: st, People: testPeople(), Log: slog.Default(),
						Scopes: map[string]core.Scope{channel: {Enabled: true, Owner: "chat"}}}
					o := &Outbox{Store: st, Client: "chat", Driver: driver, Retry: time.Millisecond}
					fe := &FrontEnd{Name: "chat", API: c.As, People: testPeople(), Driver: driver, Outbox: o,
						Scopes: map[string]Scope{channel: {Enabled: true, Language: language}}}
					// An explicit English scope must override a Japanese instance.
					if language == "en" {
						fe.Language = "ja"
					}
					stop := (&front{fe: fe}).showing(t)
					waitFor(t, fmt.Sprintf("reader cursor at barrier %d", last), func() bool {
						var cursor uint64
						return st.DB.QueryRow(`SELECT pos FROM chat_cursors WHERE client = 'chat'`).Scan(&cursor) == nil && cursor >= last
					})
					stop()
					var encoded []byte
					if err := st.DB.QueryRow(`SELECT message FROM chat_outbox WHERE client = 'chat' AND event = ? AND part = 0`, pos).Scan(&encoded); err != nil {
						t.Fatalf("notice_exists_before_cursor_advance: restart %d: %v", restart, err)
					}
					var message surface.Message
					if err := json.Unmarshal(encoded, &message); err != nil {
						t.Fatal(err)
					}
					if message.Text != want {
						t.Fatalf("notice_uses_retained_code_and_current_language: restart %d: got %q, want %q", restart, message.Text, want)
					}
					if n := countRows(t, st); n != 1 {
						t.Fatalf("one_durable_notice: restart %d: %d rows", restart, n)
					}
					// Reopen again before sending: the outbox row must itself be
					// durable, independent of the reader's in-memory objects.
					if err := st.Close(); err != nil {
						t.Fatal(err)
					}
					st = openStore(t, root)
					o = &Outbox{Store: st, Client: "chat", Driver: driver, Retry: time.Millisecond}
					stop = run(t, o)
					waitFor(t, "notice sent after reopening", func() bool {
						_, sent, err := o.Sent(context.Background(), pos, 0)
						return err == nil && sent
					})
					stop()
					if posts := postsIn(driver.Driver, conv); len(posts) != 1 || posts[0] != want || len(driver.tries(conv)) != 1 {
						t.Fatalf("one_notice_across_reader_restarts: restart %d: posts %q, attempts %v", restart, posts, driver.tries(conv))
					}
					events, err := st.Events(context.Background(), control.Filter{Thread: source.Thread}, pos-1, 1)
					if err != nil || len(events) != 1 {
						t.Fatalf("retained source event: %v, %v", events, err)
					}
					if events[0].Pos != pos || events[0].Kind != source.Kind || !bytes.Equal(events[0].Data, source.Data) {
						t.Fatalf("source_keeps_codes_and_opaque_fields: restart %d: got %s, want %s", restart, events[0].Data, source.Data)
					}
					if err := st.Close(); err != nil {
						t.Fatal(err)
					}
					st = openStore(t, root)
				}
			})
		}
	}
}

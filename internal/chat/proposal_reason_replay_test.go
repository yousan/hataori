package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/wire/golden"
)

// The proposal_answered events below come from the committed protocol
// goldens, which are application-owned, not service output. Every change
// made to one is a labelled mutation: the goldens since 4.12 show a
// deferred proposal, so "non-deferred" drops "deferred" to give the
// shape the core writes for an ordinary send; the other mutations model
// old or future producers and opaque values.

// proposalReasonEvent is golden name of protocol version, a
// proposal_answered, with mutate applied to its data, in thread 7 of
// scope c1 as newThread makes them.
func proposalReasonEvent(t *testing.T, version, name string, mutate ...func(map[string]any)) control.Event {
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
	if e.Kind != "proposal_answered" || e.Thread != 7 {
		t.Fatalf("golden %s/%s is not a proposal_answered of thread 7", version, name)
	}
	if len(mutate) > 0 {
		var data map[string]any
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatal(err)
		}
		for _, m := range mutate {
			m(data)
		}
		if e.Data, err = json.Marshal(data); err != nil {
			t.Fatal(err)
		}
	}
	e.Scope = channel
	return e
}

// nonDeferred is the golden as the core writes an ordinary, not deferred,
// proposal's answer.
func nonDeferred(d map[string]any) { delete(d, "deferred") }

// withReason replaces the golden's reason with code, its parameters and
// its English words.
func withReason(code string, params map[string]string, reason string) func(map[string]any) {
	return func(d map[string]any) {
		d["reason"] = reason
		if code == "" {
			delete(d, "reason_code")
		} else {
			d["reason_code"] = code
		}
		if params == nil {
			delete(d, "reason_params")
		} else {
			d["reason_params"] = params
		}
	}
}

// proposalExample is one row of the action reason catalog's examples, the
// normalized words the catalog tests check for each code.
type proposalExample struct {
	Code   string
	Values map[string]string
	EN, JA string
}

// proposalExamples are the examples of every proposal reason code the
// source inventory lists.
func proposalExamples(t *testing.T) []proposalExample {
	t.Helper()
	var inv struct {
		Sources []struct{ ID, Code, Symbol string } `json:"sources"`
	}
	var examples []struct {
		ID     string            `json:"id"`
		Values map[string]string `json:"values"`
		EN     string            `json:"en"`
		JA     string            `json:"ja"`
	}
	for path, out := range map[string]any{
		"textcatalog/testdata/actionreason/source-inventory.json": &inv,
		"textcatalog/testdata/actionreason/examples.json":         &examples,
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	var out []proposalExample
	// A deferred proposal's code shares proposalReasonIDs but is shown
	// inside the deferred wrapper, not the line these replays check.
	deferred := 0
	for _, s := range inv.Sources {
		if s.Symbol == "answerProposal" {
			deferred++
		}
		if s.Symbol != "proposalOutcome" {
			continue
		}
		for _, ex := range examples {
			if ex.ID == s.ID {
				out = append(out, proposalExample{Code: s.Code, Values: ex.Values, EN: ex.EN, JA: ex.JA})
			}
		}
	}
	if len(out) == 0 || len(out) != len(proposalReasonIDs)-deferred {
		t.Fatalf("%d examples for %d immediate proposal reason codes", len(out), len(proposalReasonIDs)-deferred)
	}
	return out
}

// replayAPI is the core as the front end's reader sees it, with edit
// applied to each event it reads: the controls use it to break replay.
type replayAPI struct {
	control.API
	edit func(control.Event) control.Event
}

func (a replayAPI) Events(ctx context.Context, f control.Filter, after uint64) (<-chan control.Event, error) {
	in, err := a.API.Events(ctx, f, after)
	if err != nil || a.edit == nil {
		return in, err
	}
	out := make(chan control.Event)
	go func() {
		defer close(out)
		for e := range in {
			select {
			case out <- a.edit(e):
			case <-ctx.Done():
			}
		}
	}()
	return out, nil
}

// proposalReplayFault is how a control breaks the replay; the zero value
// is the real path.
type proposalReplayFault struct {
	// edit changes the events the reader reads.
	edit func(control.Event) control.Event
	// forget removes the outbox rows of the source event when the reader
	// replays it, so the outbox does not know it was posted.
	forget bool
}

// otherScope is a scope of the same front end whose language is the
// opposite of the thread's, so that a front end that read the wrong
// preference shows it.
const otherScope = "c2"

// replayProposalReason appends source, closes and opens the store, then
// runs the real reader and outbox three times, each after a restart; the
// third replays the stored events from the start. It returns the first way
// the replay differs from what is wanted: the notice is want, in one
// outbox row posted once; the source event, the proposal and the runner
// are untouched.
func replayProposalReason(t *testing.T, source control.Event, language, want string, fault proposalReplayFault) error {
	t.Helper()
	root := t.TempDir()
	conv := surface.Conversation{Channel: channel, Thread: "a"}
	st := newThread(t, root, map[string][]surface.Conversation{"chat": {conv}})
	t.Cleanup(func() { st.Close() })
	// The proposal the event answers, as the core leaves it once its
	// approved call failed: thread 7 asked, thread 8 was its target.
	for _, q := range []string{
		`INSERT INTO threads (id, scope, key, title, repo, started_by, state, created_at, updated_at) VALUES (8, 'c1', 'b', '', '', 'x', 'idle', 0, 0)`,
		`INSERT INTO proposals (id, handle, asks_in, action, target, call, mark, principal, from_id, state, approved_by, approved_from, approved_link, approved_via, opened_at, closed_at)
			VALUES (3, 'proposal-1', 7, 'send', 8, '{"text":"run the tests"}', 'm', 'supervisor', 'core:supervisor', 'failed', 'alice', 'chat:W1',
			'{"client":"chat","channel":"C0123","thread":"T0456"}', 'dashboard', 1, 2)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	proposal := func() string {
		var row string
		if err := st.DB.QueryRow(`SELECT json_array(id, handle, asks_in, action, target, question, call, mark, principal, from_id, ask_key, state,
			approved_by, approved_from, approved_link, approved_via, opened_at, closed_at) FROM proposals`).Scan(&row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	decided := proposal()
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
	// No front end or presentation language exists at append time.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st = openStore(t, root)
	instance, other := "", "ja"
	switch language {
	case "en":
		instance, other = "ja", "ja" // an explicit English scope overrides a Japanese instance
	case "ja":
		instance, other = "en", "en"
	}
	driver := newFlaky() // counts attempts even if the fake deduplicates
	runner := &starts{}
	for restart := 0; restart < 3; restart++ {
		if restart == 2 {
			// Replay the stored events, not only resume at the cursor.
			if _, err := st.DB.Exec(`DELETE FROM chat_cursors WHERE client = 'chat'`); err != nil {
				t.Fatal(err)
			}
			if fault.forget {
				if _, err := st.DB.Exec(`DELETE FROM chat_outbox WHERE client = 'chat' AND event = ?`, pos); err != nil {
					t.Fatal(err)
				}
			}
		}
		// A dispatched machine action shows nothing: the reader's cursor
		// at it proves every earlier event was read.
		barrier := machineReasonEvent(t, "4.17", "event-machine_action.json", func(d map[string]string) {
			d["state"], d["reason"] = "dispatched", ""
			delete(d, "reason_code")
		})
		last := appendEvent(barrier)
		c := &core.Core{Store: st, People: testPeople(), Log: slog.Default(), Runner: runner,
			Scopes: map[string]core.Scope{channel: {Enabled: true, Owner: "chat"}, otherScope: {Enabled: true, Owner: "chat"}}}
		o := &Outbox{Store: st, Client: "chat", Driver: driver, Retry: time.Millisecond}
		fe := &FrontEnd{Name: "chat", People: testPeople(), Driver: driver, Outbox: o, Language: instance,
			API: func(caller control.Caller) control.API { return replayAPI{API: c.As(caller), edit: fault.edit} },
			Scopes: map[string]Scope{
				channel:    {Enabled: true, Language: language},
				otherScope: {Enabled: true, Language: other},
			}}
		stop := (&front{fe: fe}).showing(t)
		waitFor(t, fmt.Sprintf("reader cursor at barrier %d", last), func() bool {
			var cursor uint64
			return st.DB.QueryRow(`SELECT pos FROM chat_cursors WHERE client = 'chat'`).Scan(&cursor) == nil && cursor >= last
		})
		stop()
		var encoded []byte
		if err := st.DB.QueryRow(`SELECT message FROM chat_outbox WHERE client = 'chat' AND event = ? AND part = 0`, pos).Scan(&encoded); err != nil {
			return fmt.Errorf("notice_written_before_cursor: restart %d: %v", restart, err)
		}
		var message surface.Message
		if err := json.Unmarshal(encoded, &message); err != nil {
			t.Fatal(err)
		}
		if message.Text != want {
			return fmt.Errorf("notice_in_scope_language: restart %d:\n got %q\nwant %q", restart, message.Text, want)
		}
		if n := countRows(t, st); n != 1 {
			return fmt.Errorf("one_outbox_identity: restart %d: %d rows", restart, n)
		}
		// Open the store again before sending: the row itself is durable.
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
			return fmt.Errorf("one_delivery: restart %d: posts %q, attempts %v", restart, posts, driver.tries(conv))
		}
		events, err := st.Events(context.Background(), control.Filter{}, 0, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			if e.Pos == pos {
				if e.Kind != source.Kind || !bytes.Equal(e.Data, source.Data) {
					return fmt.Errorf("source_retained: restart %d: got %s %s, want %s", restart, e.Kind, e.Data, source.Data)
				}
			} else if e.Kind != "machine_action" {
				return fmt.Errorf("nothing_dispatched: restart %d: the replay appended %s %s", restart, e.Kind, e.Data)
			}
		}
		if got := proposal(); got != decided {
			return fmt.Errorf("proposal_unchanged: restart %d: got %s, want %s", restart, got, decided)
		}
		if handed, launched := runner.handed(), runner.all(); len(handed) != 0 || len(launched) != 0 || runner.stops != 0 {
			return fmt.Errorf("nothing_dispatched: restart %d: runner got %q, %d starts, %d stops", restart, handed, len(launched), runner.stops)
		}
		if err := st.Close(); err != nil {
			t.Fatal(err)
		}
		st = openStore(t, root)
	}
	return nil
}

// A failed proposal's answer, stored with its reason code by an earlier
// daemon, is shown after the front end restarts in the language of its
// thread's scope, as it is now, from the code: default English is the
// line posted before codes, byte for byte, and neither the instance's
// language nor another scope's leaks into it. Replayed again after a
// second restart, it keeps its one outbox row and is posted once, and the
// replay neither runs the approved call again nor changes the proposal.
func TestProposalReasonDurableReplay(t *testing.T) {
	const line = "Approved by alice, but proposal 3 was not sent: %s."
	const jaLine = "alice が承認しましたが、提案 3 は送信されませんでした: %s。"
	type replayCase struct {
		name   string
		source func(t *testing.T) control.Event
		en, ja string
	}
	cases := []replayCase{{"golden_plugin_stopped",
		func(t *testing.T) control.Event {
			return proposalReasonEvent(t, "4.12", "event-proposal_answered.json", nonDeferred)
		},
		fmt.Sprintf(line, "the plugin guard stopped it at before_agent_run"),
		fmt.Sprintf(jaLine, "プラグイン guard が before_agent_run で操作を停止しました")}}
	for _, ex := range proposalExamples(t) {
		cases = append(cases, replayCase{"code_" + ex.Code,
			func(t *testing.T) control.Event {
				return proposalReasonEvent(t, "4.22", "event-proposal_answered.json", nonDeferred, withReason(ex.Code, ex.Values, ex.EN))
			},
			fmt.Sprintf(line, ex.EN), fmt.Sprintf(jaLine, ex.JA)})
	}
	generic := func(name string, source func(t *testing.T) control.Event) replayCase {
		return replayCase{name, source, fmt.Sprintf(line, "the call was refused"), fmt.Sprintf(jaLine, "呼び出しは拒否されました")}
	}
	cases = append(cases,
		// Stored before codes: its English words are never translated.
		generic("historical_uncoded", func(t *testing.T) control.Event {
			return proposalReasonEvent(t, "3.26", "event-proposal_answered.json")
		}),
		generic("opaque_reason_text", func(t *testing.T) control.Event {
			return proposalReasonEvent(t, "3.26", "event-proposal_answered.json", withReason("", nil, "actionreason.proposal.not_allowed"))
		}),
		generic("unknown_code", func(t *testing.T) control.Event {
			return proposalReasonEvent(t, "4.22", "event-proposal_answered.json", nonDeferred,
				withReason("future_proposal_code", nil, "not allowed"))
		}),
		generic("catalog_id_as_code", func(t *testing.T) control.Event {
			return proposalReasonEvent(t, "4.22", "event-proposal_answered.json", nonDeferred,
				withReason("actionreason.proposal.not_allowed", nil, "not allowed"))
		}),
		generic("missing_parameters", func(t *testing.T) control.Event {
			return proposalReasonEvent(t, "4.22", "event-proposal_answered.json", nonDeferred,
				func(d map[string]any) { delete(d, "reason_params") })
		}),
		generic("partial_parameters", func(t *testing.T) control.Event {
			return proposalReasonEvent(t, "4.22", "event-proposal_answered.json", nonDeferred,
				withReason("plugin_stopped", map[string]string{"plugin": "guard"}, "the plugin guard stopped it at before_agent_run"))
		}),
		generic("unexpected_parameters", func(t *testing.T) control.Event {
			return proposalReasonEvent(t, "4.22", "event-proposal_answered.json", nonDeferred,
				withReason("not_allowed", map[string]string{"plugin": "guard"}, "not allowed"))
		}),
	)
	for _, tc := range cases {
		for _, language := range []string{"", "en", "ja"} {
			t.Run(tc.name+"/language="+language, func(t *testing.T) {
				want := tc.en
				if language == "ja" {
					want = tc.ja
				}
				if err := replayProposalReason(t, tc.source(t), language, want, proposalReplayFault{}); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// Each control breaks one part of the replay and must fail it: the reader
// losing reason_code, the notice taking another scope's language, and the
// outbox forgetting the identity of a notice it posted.
func TestProposalReasonDurableReplayControls(t *testing.T) {
	const want = "alice が承認しましたが、提案 3 は送信されませんでした: プラグイン guard が before_agent_run で操作を停止しました。"
	for _, tc := range []struct {
		name  string
		fault proposalReplayFault
	}{
		{"drop_reason_code", proposalReplayFault{edit: func(e control.Event) control.Event {
			if e.Kind == "proposal_answered" {
				var d map[string]any
				if json.Unmarshal(e.Data, &d) == nil {
					delete(d, "reason_code")
					e.Data, _ = json.Marshal(d)
				}
			}
			return e
		}}},
		{"wrong_scope_language", proposalReplayFault{edit: func(e control.Event) control.Event {
			if e.Kind == "proposal_answered" {
				e.Scope = otherScope
			}
			return e
		}}},
		{"bypass_outbox_dedup", proposalReplayFault{forget: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := proposalReasonEvent(t, "4.12", "event-proposal_answered.json", nonDeferred)
			err := replayProposalReason(t, source, "ja", want, tc.fault)
			if err == nil {
				t.Fatal("the broken replay passed")
			}
			t.Log(err)
		})
	}
}

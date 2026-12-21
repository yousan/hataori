package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface/fake"
)

// unrecordedStartErr is the error startErrAPI's Start returns with a thread
// it started: no event records it as the session's end. Its trailing space
// and second line are kept as they are.
const unrecordedStartErr = "the start was not confirmed \nsecond line"

// startErrAPI is the core as one caller, whose Start returns err with every
// thread it starts, as a start that went wrong after the thread was made
// and that the core did not record as the session's failure.
type startErrAPI struct {
	control.API
	err error
}

func (a startErrAPI) Start(ctx context.Context, r control.StartRequest) (control.ThreadID, error) {
	id, err := a.API.Start(ctx, r)
	if err == nil && id != 0 {
		err = a.err
	}
	return id, err
}

// withUnrecordedStartErr makes every Start of fe's core return
// unrecordedStartErr with the thread it started.
func withUnrecordedStartErr(fe *FrontEnd) {
	as := fe.API
	fe.API = func(c control.Caller) control.API {
		return startErrAPI{API: as(c), err: errors.New(unrecordedStartErr)}
	}
}

// startErrRow is an outbox row of a thread: its event and part.
type startErrRow struct {
	event uint64
	part  int
}

// The error a start returns with the thread it made, when no event records
// it as the session's end, is posted after the prompt with the fixed header
// in the language of the scope's threads; the error itself is shown
// verbatim, once, in every language. English, set or not, is the text
// posted before, byte for byte (#2517).
func TestUnrecordedStartErrorFollowsTheScopesLanguage(t *testing.T) {
	const prompt = "Fix the login bug"
	en := couldNotStart + "\n"
	ja := "このスレッドを開始できませんでした。\n"
	for _, lang := range []struct {
		name   string
		opt    func(*FrontEnd)
		header string
	}{
		{"no language", func(*FrontEnd) {}, en},
		{"en scope", func(fe *FrontEnd) { fe.Scopes[channel] = Scope{Enabled: true, Language: "en"} }, en},
		{"ja elsewhere", func(fe *FrontEnd) { fe.Scopes["off"] = Scope{Language: "ja"} }, en},
		{"ja instance, en scope", func(fe *FrontEnd) {
			fe.Language = "ja"
			fe.Scopes[channel] = Scope{Enabled: true, Language: "en"}
		}, en},
		{"ja scope", func(fe *FrontEnd) { fe.Scopes[channel] = Scope{Enabled: true, Language: "ja"} }, ja},
		{"ja instance", func(fe *FrontEnd) { fe.Language = "ja" }, ja},
	} {
		t.Run(lang.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, lang.opt, withUnrecordedStartErr)
			in := f.deliver(chanConv, fake.Webhook(hook), "!go repo:https://example.com/r.git "+prompt)
			ths := f.threads()
			if len(ths) != 1 {
				t.Fatalf("opened %+v, want one thread", ths)
			}
			th := ths[0].Opened
			verbatim := f.driver.Verbatim(unrecordedStartErr)
			want := lang.header + verbatim
			waitFor(t, "the prompt and the error", func() bool { return len(postsIn(f.driver, th)) == 2 })
			// The trigger delivered again opens no second thread and writes
			// no second error.
			f.fe.Message(in)
			if n := len(f.threads()); n != 1 {
				t.Fatalf("%d threads after the trigger came again, want 1", n)
			}
			if err := f.fe.Outbox.Write(context.Background(), row(1<<40, 0, th, "marker")); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the marker", func() bool { _, ok, _ := f.fe.Outbox.Sent(context.Background(), 1<<40, 0); return ok })
			got := postsIn(f.driver, th)
			if len(got) != 3 || got[0] != prompt || got[1] != want || got[2] != "marker" {
				t.Fatalf("thread shows %q, want the prompt, %q and the marker", got, want)
			}
			if strings.Count(got[1], verbatim) != 1 {
				t.Errorf("the error is shown %d times in %q, want once", strings.Count(got[1], verbatim), got[1])
			}

			id := f.threadAt(t, th)
			out, err := startOutcome(context.Background(), f.fe.API(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead}), id)
			if err != nil || out.failed != nil {
				t.Fatalf("start outcome %+v, %v: want no recorded failure", out, err)
			}
			rows, err := f.fe.Outbox.Store.DB.Query(`SELECT event, part FROM chat_outbox WHERE client = ? AND thread = ? AND event != ? ORDER BY id`,
				f.fe.Outbox.Client, th.Thread, uint64(1<<40))
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			var keys []startErrRow
			for rows.Next() {
				var k startErrRow
				if err := rows.Scan(&k.event, &k.part); err != nil {
					t.Fatal(err)
				}
				keys = append(keys, k)
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			if wantKeys := []startErrRow{{out.first, 0}, {out.first, 1}}; len(keys) != 2 || keys[0] != wantKeys[0] || keys[1] != wantKeys[1] {
				t.Fatalf("thread rows %+v, want the prompt and the error at %+v", keys, wantKeys)
			}
		})
	}
}

// A failure recorded as the session's end keeps its message whatever the
// scope's language: the error of an unrecorded start does not change it.
func TestRecordedStartFailureIsUnchangedInAJapaneseScope(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.Scopes[channel] = Scope{Enabled: true, Language: "ja"} })
	_, msg := failedThread(t, f, agent.Event{Text: "no such model"})
	if want := couldNotStart + "\n" + f.driver.Verbatim("blocked at start"); !strings.HasPrefix(msg.Message.Text, want) {
		t.Fatalf("recorded failure shows %q, want it to begin with %q", msg.Message.Text, want)
	}
}

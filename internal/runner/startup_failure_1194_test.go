package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// These are controlled read/transaction failures around an existing captured
// SessionStart, not a new capture or a reproduction of the live Mac incident.
// No host, terminal, agent, provider or subprocess is started by these tests.
func startupFailure1194(t *testing.T, mode string) (*reader, string) {
	t.Helper()
	x := storedReader(t, claudeCodec(t))
	x.r.Machine = &session.Machine{Store: x.r.Store}
	x.r.StartTimeout = time.Second
	x.lv.started = time.Now().Add(-2 * time.Second)
	ad, err := claudecode.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	x.lv.adapter = ad
	first, _ := json.Marshal(firstInput{Principal: "local", Key: "first-local-request", Text: "hihi"})
	if _, err := x.r.Store.DB.Exec(`UPDATE threads SET scope='desktop.local',started_by='local',state='creating',repo='' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := x.r.Store.DB.Exec(`UPDATE sessions SET state='creating',first_input=? WHERE id=1`, string(first)); err != nil {
		t.Fatal(err)
	}
	x.hooks(hookLine("start", captured(t, "plain/hooks/01-SessionStart.json", nil)))
	switch mode {
	case "unreadable followed source":
		path := filepath.Join(x.lv.dir, "transcript.jsonl")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	case "commit refusal":
		x.r.RevalidateInitial = func(context.Context, *store.Tx, int64) error {
			return errors.New("private transaction diagnostic: do not publish")
		}
	default:
		t.Fatal("unknown fixture mode")
	}
	return x, string(first)
}

func TestStartupReadFailureGetsBoundedVisibleReason(t *testing.T) {
	for _, mode := range []string{"unreadable followed source", "commit refusal"} {
		t.Run(mode, func(t *testing.T) {
			x, original := startupFailure1194(t, mode)
			if !x.r.step(x.lv) {
				t.Fatal("the retained source must still be followed")
			}
			var state, first string
			var offset int64
			if err := x.r.Store.DB.QueryRow(`SELECT state,first_input,log_offset FROM sessions WHERE id=1`).Scan(&state, &first, &offset); err != nil {
				t.Fatal(err)
			}
			if state != "failed" || first != original || offset != 0 {
				t.Fatalf("state=%s first=%q offset=%d; want failed with original input/history retained", state, first, offset)
			}
			var turns, inputs, failures int
			for query, to := range map[string]*int{
				`SELECT count(*) FROM turns`:                     &turns,
				`SELECT count(*) FROM events WHERE kind='input'`: &inputs,
				`SELECT count(*) FROM events WHERE kind='state'`: &failures,
			} {
				if err := x.r.Store.DB.QueryRow(query).Scan(to); err != nil {
					t.Fatal(err)
				}
			}
			if turns != 0 || inputs != 0 || failures != 1 {
				t.Fatalf("turns=%d inputs=%d failures=%d", turns, inputs, failures)
			}
			// The ordinary dashboard read receives an existing FailedStart,
			// rather than requiring a new protocol field or renderer grant.
			c := &core.Core{Store: x.r.Store, Runner: x.r, Log: x.r.Log,
				People: people.New([]people.Person{{Name: "local"}}, "local", nil),
				Scopes: map[string]core.Scope{"desktop.local": {Enabled: true}}}
			caller := control.Caller{Principal: "local", Scopes: []string{"desktop.local"}, May: control.OpRead}
			detail, err := c.As(caller).Thread(context.Background(), control.ThreadID(1), 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			if detail.FailedStart == nil || detail.FailedStart.Reason != string(agent.BlockedAtStart) ||
				!strings.Contains(detail.FailedStart.Detail, "startup reports") || detail.FailedStart.Text != "hihi" ||
				strings.Contains(detail.FailedStart.Detail, "private transaction diagnostic") {
				t.Fatalf("dashboard failed start: %+v", detail.FailedStart)
			}
			caller.NoText = true
			hidden, err := c.As(caller).Thread(context.Background(), control.ThreadID(1), 0, 10)
			if err != nil || hidden.FailedStart == nil || hidden.FailedStart.Detail != "" || hidden.FailedStart.Text != "" {
				t.Fatalf("text-limited read: %+v, %v", hidden.FailedStart, err)
			}
			caller.Scopes = []string{"another-scope"}
			if _, err := c.As(caller).Thread(context.Background(), control.ThreadID(1), 0, 10); !errors.Is(err, core.ErrNotFound) {
				t.Fatalf("foreign scope read: %v", err)
			}
			// Reconstruct the reader from its durable offsets. Repeated failure
			// checks must not append another state event or replay the request.
			x.lv = x.rebuild(x.lv.adapter.NewCodec(x.lv.spec))
			x.r.checkStart(x.lv)
			if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind='state'`).Scan(&failures); err != nil || failures != 1 {
				t.Fatalf("failure after recovery: %d, %v", failures, err)
			}
		})
	}
}

func TestStartupReadFailureRetainsDeadlineAndCatchupGuards(t *testing.T) {
	for _, guard := range []string{"before deadline", "catching up"} {
		t.Run(guard, func(t *testing.T) {
			x, original := startupFailure1194(t, "unreadable followed source")
			if guard == "before deadline" {
				x.r.StartTimeout = time.Hour
			} else {
				x.lv.catchingUp = true
			}
			if !x.r.step(x.lv) {
				t.Fatal("the follower stopped before its guarded deadline")
			}
			var state, first string
			var events int
			if err := x.r.Store.DB.QueryRow(`SELECT state,first_input FROM sessions WHERE id=1`).Scan(&state, &first); err != nil {
				t.Fatal(err)
			}
			if err := x.r.Store.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&events); err != nil {
				t.Fatal(err)
			}
			if state != "creating" || first != original || events != 0 {
				t.Fatalf("state=%s first=%q events=%d", state, first, events)
			}
		})
	}
}

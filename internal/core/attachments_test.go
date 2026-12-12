package core

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

type fileResolver func(context.Context, int64, string, string, []control.IncomingFile) ([]control.InputFile, error)

func (f fileResolver) Resolve(ctx context.Context, sid int64, client, key string, files []control.IncomingFile) ([]control.InputFile, error) {
	return f(ctx, sid, client, key, files)
}

func TestUnresolvedScopeFilesRefusedBeforeSendOrHold(t *testing.T) {
	for _, ready := range []bool{false, true} {
		t.Run(map[bool]string{false: "held", true: "ready"}[ready], func(t *testing.T) {
			f, id, sid, _ := awayFixture(t)
			if ready {
				awayReady(t, f, sid)
			}
			before := f.runner.Calls()
			held := count(t, f.core.Store, "machine_held_actions")
			pending := count(t, f.core.Store, "pending_inputs")
			err := f.owner.Send(context.Background(), id, "unresolved-files",
				control.Input{Text: "use the files", ScopeFiles: []string{"notes/brief.md"}}, control.Deliver)
			if !errors.Is(err, ErrForbidden) {
				t.Fatalf("unresolved paths accepted: %v", err)
			}
			if f.runner.Calls() != before || count(t, f.core.Store, "machine_held_actions") != held || count(t, f.core.Store, "pending_inputs") != pending {
				t.Fatal("unresolved paths reached delivery or durable input")
			}
		})
	}
}

func TestAttachmentEventsKeepPathsPrivate(t *testing.T) {
	for _, answer := range []bool{false, true} {
		t.Run(map[bool]string{false: "input", true: "answer"}[answer], func(t *testing.T) {
			f := newFixture(t, fakeOwner{key: "t1"})
			id, sid := f.running(t, "files")
			path := filepath.Join(f.root, "state", "sessions", "1", "attachments", "generated-picture.png")
			f.core.Attachments = fileResolver(func(context.Context, int64, string, string, []control.IncomingFile) ([]control.InputFile, error) {
				return []control.InputFile{{Name: "picture.png", Path: path}, {Name: "archive.zip", Reason: "unsupported file type", ReasonCode: control.SkipUnsupportedType}}, nil
			})
			kind := "input"
			if answer {
				kind = "answer"
				f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q", Text: "which picture?"}})
			}
			if err := f.owner.Send(context.Background(), id, "picture", control.Input{Text: "examine", Attachments: []control.IncomingFile{{Name: "picture.png", URL: "service-file"}}}, control.Deliver); err != nil {
				t.Fatal(err)
			}
			var data string
			if err := f.core.Store.DB.QueryRow(`SELECT data FROM events WHERE kind=? ORDER BY pos DESC LIMIT 1`, kind).Scan(&data); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(data, f.root) || !strings.Contains(data, `"path":"generated-picture.png"`) {
				t.Fatalf("event lost name or exposed instance path: %s", data)
			}
			// The skip code goes with its reason; the delivered file has none (#2292).
			if !strings.Contains(data, `{"name":"archive.zip","reason":"unsupported file type","reason_code":"attachmentreason.skip.unsupported_type"}`) || strings.Count(data, "reason_code") != 1 {
				t.Fatalf("event lost or invented a skip code: %s", data)
			}
			if err := f.core.Store.DB.QueryRow(`SELECT data FROM pending_inputs WHERE session_id=? ORDER BY id DESC LIMIT 1`, sid).Scan(&data); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(data, path) || !strings.Contains(data, `"reason_code":"attachmentreason.skip.unsupported_type"`) {
				t.Fatalf("private delivery lost absolute path or skip code: %s", data)
			}
		})
	}
}

func TestRemoteAttachmentsSkipBeforeFetchIncludingHeldRestart(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(map[bool]string{false: "ready", true: "held restart"}[held], func(t *testing.T) {
			f, id, sid, _ := awayFixture(t)
			ctx := context.Background()
			f.core.Attachments = fileResolver(func(context.Context, int64, string, string, []control.IncomingFile) ([]control.InputFile, error) {
				t.Fatal("remote attachment was fetched onto the daemon")
				return nil, nil
			})
			if !held {
				awayReady(t, f, sid)
			}
			if err := f.owner.Send(ctx, id, "picture", control.Input{Text: "examine", Attachments: []control.IncomingFile{{Name: "picture.png", URL: "service-file"}}}, control.Deliver); err != nil {
				t.Fatal(err)
			}
			if held {
				var raw string
				if err := f.core.Store.DB.QueryRow(`SELECT data FROM machine_held_actions WHERE key='picture'`).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(raw, "service-file") || !strings.Contains(raw, "picture.png") {
					t.Fatalf("held receipt retained URL or lost name: %s", raw)
				}
				restartAwayCore(t, f)
				awayReady(t, f, sid)
				if err := f.core.DispatchHeld(ctx); err != nil {
					t.Fatal(err)
				}
			}
			var data string
			if err := f.core.Store.DB.QueryRow(`SELECT data FROM events WHERE kind='input' ORDER BY pos DESC LIMIT 1`).Scan(&data); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(data, "attachments for remote workers are not enabled") || !strings.Contains(data, `"reason_code":"attachmentreason.skip.remote"`) || !strings.Contains(data, "picture.png") || strings.Contains(data, `"path"`) || strings.Contains(data, "service-file") {
				t.Fatalf("remote input lost safe skip metadata: %s", data)
			}
			if got := f.runner.Calls(); !strings.Contains(got, "attachments for remote workers are not enabled") {
				t.Fatalf("remote agent was not told of skipped file: %s", got)
			}
		})
	}
}

type attachmentRetryRunner struct {
	Runner
	launch Launch
}

func (r *attachmentRetryRunner) Start(_ context.Context, l Launch) error {
	r.launch = l
	return nil
}

func TestAttachmentTrustRetryKeepsLaunchMetadata(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "t1"})
	id, sid := f.blocked(t, "t1", ".mcp.json")
	var raw string
	if err := f.core.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id=?`, sid).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var first FirstInput
	if err := json.Unmarshal([]byte(raw), &first); err != nil {
		t.Fatal(err)
	}
	first.Attachments = []control.IncomingFile{{Name: "later.txt", URL: "service-file"}}
	first.Files = []control.InputFile{{Name: "picture.png", Path: filepath.Join(f.root, "saved-picture")}}
	b, _ := json.Marshal(first)
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET first_input=? WHERE id=?`, string(b), sid); err != nil {
		t.Fatal(err)
	}
	r := &attachmentRetryRunner{Runner: f.runner}
	f.core.Runner = r
	owner := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all | control.OpTrust})
	if err := owner.Trust(context.Background(), id, sid, []string{".mcp.json"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.launch.Input.Files, first.Files) || !reflect.DeepEqual(r.launch.Input.Attachments, first.Attachments) {
		t.Fatalf("retry launch lost attachment metadata: %+v", r.launch.Input)
	}
}
func TestAttachmentFetchCannotCrossSessionReplacement(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "t1"})
	id, sid := f.running(t, "files")
	calls := 0
	f.core.Attachments = fileResolver(func(ctx context.Context, which int64, _, _ string, _ []control.IncomingFile) ([]control.InputFile, error) {
		calls++
		if calls == 1 {
			if which != sid {
				t.Fatal("wrong first session")
			}
			if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET state='failed' WHERE id=?`, sid); err != nil {
				t.Fatal(err)
			}
			if _, err := f.core.Store.DB.Exec(`INSERT INTO sessions(thread_id,agent,state,created_at,updated_at) VALUES(?,'fake','idle',0,0)`, int64(id)); err != nil {
				t.Fatal(err)
			}
		} else if which == sid {
			t.Fatal("retry resolved the replaced session")
		}
		return []control.InputFile{{Name: "x", Reason: "test skip"}}, nil
	})
	input := control.Input{Text: "examine", Attachments: []control.IncomingFile{{Name: "x", URL: "service-file"}}}
	err := f.owner.Send(context.Background(), id, "file-input", input, control.Deliver)
	if err == nil || !strings.Contains(err.Error(), "session changed") {
		t.Fatalf("crossed replacement: %v", err)
	}
	if err = f.owner.Send(context.Background(), id, "file-input", input, control.Deliver); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("retry calls: %d", calls)
	}
	var accepted int
	if err = f.core.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind='input' AND json_extract(data,'$.text')='examine'`).Scan(&accepted); err != nil || accepted != 1 {
		t.Fatalf("accepted %d times: %v", accepted, err)
	}
}
func TestFailedInputDoesNotFetchAttachments(t *testing.T) {
	f := newFixture(t, fakeOwner{key: "t1"})
	id, sid := f.running(t, "files")
	f.core.Store.DB.Exec(`UPDATE sessions SET state='failed' WHERE id=?`, sid)
	f.core.Attachments = fileResolver(func(context.Context, int64, string, string, []control.IncomingFile) ([]control.InputFile, error) {
		t.Fatal("failed thread fetched attachments")
		return nil, nil
	})
	err := f.owner.Send(context.Background(), id, "file-input", control.Input{Attachments: []control.IncomingFile{{Name: "x", URL: "service-file"}}}, control.Deliver)
	if !errors.Is(err, session.ErrRefused) {
		t.Fatalf("failed input: %v", err)
	}
}

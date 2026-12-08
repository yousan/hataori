package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

type pluginStopTextExample struct {
	ID, Case, EN, JA string
	Values           map[string]string
}

type pluginStopTextSite struct {
	ID, Path, Function, Expression, Format, Consumer string
	Params                                           []string
}

// pluginStopTextData reads the catalog's evidence: examples whose English
// is checked there against the pre-catalog producers, and the inventory of
// those producers' sites.
func pluginStopTextData(t *testing.T) ([]pluginStopTextExample, []pluginStopTextSite) {
	t.Helper()
	var examples []pluginStopTextExample
	var inv struct {
		SHA        string
		Sites      []pluginStopTextSite
		Exclusions []string
	}
	for path, dst := range map[string]any{"textcatalog/testdata/pluginstop/examples.json": &examples,
		"textcatalog/testdata/pluginstop/inventory.json": &inv} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, dst); err != nil {
			t.Fatal(err)
		}
	}
	if len(examples) != 12 || len(inv.Sites) != 7 {
		t.Fatalf("%d examples, %d sites", len(examples), len(inv.Sites))
	}
	return examples, inv.Sites
}

// stoppedErr is what a Start or Send returns for an example of a form.
func stoppedErr(ex pluginStopTextExample) error {
	switch ex.ID {
	case "pluginstop.failed":
		return &control.Stopped{Point: "input", Plugin: ex.Values["plugin"], Reason: ex.Values["reason"], Failed: true}
	case "pluginstop.stopped":
		return &control.Stopped{Point: "input", Plugin: ex.Values["plugin"], Reason: ex.Values["reason"]}
	}
	return control.ErrStopped // no *Stopped: the unknown form
}

// Every form at every caller: with no language set anywhere the text is
// byte for byte the pre-catalog producer's, and a scope set to ja gets
// the Japanese wrapper around the Japanese form.
func TestStoppedNoticeAtEverySite(t *testing.T) {
	examples, sites := pluginStopTextData(t)
	wrappers := map[string]struct{ wrapper, ja string }{
		"pluginstop.not_sent": {stoppedNotSent, "エージェントに送信していません: "},
		"command.new.refused": {stoppedStart, "何も開始していません: "},
	}
	forms := map[string]string{} // the pre-catalog StoppedLine formats
	for _, s := range sites {
		if s.Function == "StoppedLine" {
			forms[s.ID] = s.Format
		}
	}
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Scopes = map[string]Scope{"en-scope": {Enabled: true}, "ja-scope": {Enabled: true, Language: "ja"}}
	})
	callers := 0
	for _, s := range sites {
		w, ok := wrappers[s.ID]
		if !ok {
			continue
		}
		callers++
		for _, ex := range examples {
			if forms[ex.ID] == "" {
				continue // a wrapper's own example
			}
			t.Run(s.Function+"/"+ex.ID+"/"+ex.Case, func(t *testing.T) {
				err := stoppedErr(ex)
				args := []any{}
				if ex.ID != "pluginstop.unknown" {
					args = []any{ex.Values["plugin"], ex.Values["reason"]}
				}
				want := fmt.Sprintf(s.Format, fmt.Sprintf(forms[ex.ID], args...))
				if got := f.fe.stoppedNotice("en-scope", w.wrapper, err); got != want {
					t.Errorf("no language:\ngot  %q\nwant %q", got, want)
				}
				if got := f.fe.stoppedNotice("ja-scope", w.wrapper, err); got != w.ja+ex.JA {
					t.Errorf("ja:\ngot  %q\nwant %q", got, w.ja+ex.JA)
				}
			})
		}
	}
	if callers != 4 {
		t.Fatalf("%d callers in the inventory, want 4", callers)
	}
}

// The plugin's name and reason are its own words: only the wrapper words
// change with the language.
func TestStoppedNoticeKeepsThePluginsWords(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Scopes = map[string]Scope{"en-scope": {Enabled: true}, "ja-scope": {Enabled: true, Language: "ja"}}
	})
	const plugin, reason = "検査{{.plugin}}", "入力に {{.reason}} と {secret} が含まれます"
	for _, failed := range []bool{false, true} {
		err := &control.Stopped{Point: "input", Plugin: plugin, Reason: reason, Failed: failed}
		for _, scope := range []string{"en-scope", "ja-scope"} {
			for _, w := range []string{stoppedNotSent, stoppedStart} {
				got := f.fe.stoppedNotice(scope, w, err)
				if strings.Count(got, plugin) != 1 || strings.Count(got, reason) != 1 {
					t.Errorf("%s %s failed=%v: %q does not carry the plugin's words once", scope, w, failed, got)
				}
			}
		}
	}
}

// stopAll is a core whose plugins stop every Start and Send.
type stopAll struct {
	control.API
	stop error
}

func (a stopAll) Start(context.Context, control.StartRequest) (control.ThreadID, error) {
	return 0, a.stop
}

func (a stopAll) Send(context.Context, control.ThreadID, string, control.Input, control.Busy) error {
	return a.stop
}

// At the delivery boundary: a refused start is answered in the language of
// the scope it was made in, a refused follow-up in the thread's scope's.
func TestStoppedInputIsReportedInTheScopesLanguage(t *testing.T) {
	stop := &control.Stopped{Point: "input", Plugin: "guard", Reason: "{secret} を含みます"}
	t.Run("start", func(t *testing.T) {
		f := newFront(t, workspaces{}, func(fe *FrontEnd) {
			fe.Scopes = map[string]Scope{channel: {Enabled: true, Language: "ja"}, "c2": {Enabled: true}}
		})
		api := f.fe.API
		f.fe.API = func(c control.Caller) control.API { return stopAll{api(c), stop} }
		for _, ch := range []string{channel, "c2"} {
			f.deliver(surface.Conversation{Channel: ch}, fake.Webhook(hook), "!go repo:https://example.com/r.git do it")
		}
		for ch, want := range map[string]string{
			channel: "何も開始していません: プラグイン guard が処理を停止しました: {secret} を含みます",
			"c2":    "Nothing was started: the plugin guard stopped it: {secret} を含みます",
		} {
			conv := surface.Conversation{Channel: ch}
			waitFor(t, "the refusal in "+ch, func() bool { return len(postsIn(f.driver, conv)) > 0 })
			if got := postsIn(f.driver, conv); len(got) != 1 || got[0] != want {
				t.Errorf("%s shows %q, want %q", ch, got, want)
			}
		}
	})
	for _, tc := range []struct{ language, want string }{
		{"ja", "エージェントに送信していません: プラグイン guard が処理を停止しました: {secret} を含みます"},
		{"", "Not sent to the agent: the plugin guard stopped it: {secret} を含みます"},
	} {
		t.Run("follow-up/"+tc.language, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.Scopes = map[string]Scope{channel: {Enabled: true, Language: tc.language}}
			})
			id := f.runningThread(t)
			conv := f.conv(id)
			before := len(postsIn(f.driver, conv))
			api := f.fe.API
			f.fe.API = func(c control.Caller) control.API { return stopAll{api(c), stop} }
			in := f.deliver(conv, fake.Webhook(hook), "also this")
			f.fe.Message(in) // delivered again: one notice
			waitFor(t, "the notice", func() bool { return len(postsIn(f.driver, conv)) > before })
			if got := postsIn(f.driver, conv)[before:]; len(got) != 1 || got[0] != tc.want {
				t.Errorf("thread shows %q, want %q", got, tc.want)
			}
		})
	}
}

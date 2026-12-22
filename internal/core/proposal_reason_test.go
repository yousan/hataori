package core

import (
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

// Every failed branch of proposalOutcome gives the code and the parameter
// names that the chat catalog's inventory lists for it; the other outcomes
// give no reason.
func TestProposalOutcomeReasonCodes(t *testing.T) {
	b, err := os.ReadFile("../chat/textcatalog/testdata/actionreason/source-inventory.json")
	if err != nil {
		t.Fatal(err)
	}
	var inv struct {
		Sources []struct {
			Code     string            `json:"code"`
			Symbol   string            `json:"symbol"`
			Bindings map[string]string `json:"bindings"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(b, &inv); err != nil {
		t.Fatal(err)
	}
	stopped := &control.Stopped{Point: "before_agent_run", Plugin: "guard", Reason: "the plugin's own words"}
	failed := map[string]error{
		"plugin_stopped":          fmt.Errorf("start: %w", stopped),
		"not_allowed":             fmt.Errorf("send: %w", ErrForbidden),
		"channel_disabled":        ErrDisabled,
		"no_thread":               ErrNotFound,
		"unknown_agent":           control.ErrUnknownAgent,
		"unknown_effort":          control.ErrUnknownEffort,
		"input_copies":            fmt.Errorf("input: %w", errInputCopies),
		"scope_machine_forbidden": fmt.Errorf("start: %w: %w", errScopeMachineForbidden, session.ErrRefused),
		"machine_not_configured":  fmt.Errorf("start: %w: %w", errMachineNotConfigured, session.ErrRefused),
		"machine_refused":         fmt.Errorf("start: %w: %w", errMachineRefused, session.ErrRefused),
		"supervisor_thread_open":  fmt.Errorf("start: %w: %w", errSupervisorThreadOpen, session.ErrRefused),
		"no_input":                session.ErrRefused,
	}
	listed := 0
	for _, s := range inv.Sources {
		if s.Symbol != "proposalOutcome" {
			continue
		}
		listed++
		err, ok := failed[s.Code]
		if !ok {
			t.Fatalf("the inventory lists code %q, which no case here makes", s.Code)
		}
		outcome, reason := proposalOutcome(err)
		if outcome != proposalFailed || reason.code != s.Code || reason.text == "" {
			t.Fatalf("%s: outcome %q, code %q, text %q", s.Code, outcome, reason.code, reason.text)
		}
		want := slices.Sorted(maps.Values(s.Bindings))
		if got := slices.Sorted(maps.Keys(reason.params)); !slices.Equal(got, want) {
			t.Fatalf("%s: parameters %v, want %v", s.Code, got, want)
		}
	}
	if listed != len(failed) {
		t.Fatalf("the inventory lists %d codes of proposalOutcome, the cases here %d", listed, len(failed))
	}
	if _, r := proposalOutcome(fmt.Errorf("x: %w", stopped)); r.params["plugin"] != "guard" || r.params["point"] != "before_agent_run" ||
		r.text != "the plugin guard stopped it at before_agent_run" {
		t.Fatalf("plugin stop: %+v", r)
	}
	// A plugin that failed is not a stop: the call may pass when made again.
	if outcome, r := proposalOutcome(&control.Stopped{Plugin: "guard", Failed: true}); outcome != "" || r.code != "" {
		t.Fatalf("a failed plugin: %q %+v", outcome, r)
	}
	for _, err := range []error{nil, ErrBusy, errGuardEnded, ErrClosed, fmt.Errorf("a refused call that may pass")} {
		if _, r := proposalOutcome(err); r.code != "" || r.text != "" || r.params != nil {
			t.Fatalf("%v: reason %+v", err, r)
		}
	}
}

// The core gives codes and hataori's English words; it holds no catalog
// and no Japanese text, which are the chat front end's.
func TestCoreHoldsNoCatalogOrJapanese(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); strings.Contains(path, "textcatalog") {
				t.Errorf("%s imports %s", name, path)
			}
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if i := strings.IndexFunc(string(b), func(r rune) bool {
			return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han)
		}); i >= 0 {
			t.Errorf("%s holds Japanese text at byte %d", name, i)
		}
	}
}

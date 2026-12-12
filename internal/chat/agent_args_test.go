package chat

import (
	"errors"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

// agentArgCase is one input of /agent, given both as named arguments and
// as the words of a text command, with what it decodes to.
type agentArgCase struct {
	name  string
	named []surface.Arg
	words []string
	want  agentIntent
	err   error
}

func agentArgCases() []agentArgCase {
	named := func(kv ...string) []surface.Arg {
		var out []surface.Arg
		for i := 0; i < len(kv); i += 2 {
			out = append(out, surface.Arg{Name: kv[i], Value: kv[i+1]})
		}
		return out
	}
	return []agentArgCase{
		{name: "none is the status", named: nil, words: nil, want: agentIntent{Status: true}},
		{name: "agent alone", named: named("agent", "agent-a"), words: []string{"agent-a"},
			want: agentIntent{Agent: "agent-a"}},
		{name: "agent and model", named: named("agent", "agent-b", "model", "opus"), words: []string{"agent-b", "opus"},
			want: agentIntent{Agent: "agent-b", Model: "opus"}},
		{name: "agent, model and effort", named: named("agent", "agent-a", "model", "gpt-5", "effort", "high"), words: []string{"agent-a", "gpt-5", "high"},
			want: agentIntent{Agent: "agent-a", Model: "gpt-5", Effort: "high"}},
		{name: "named in another order", named: named("effort", "low", "agent", "agent-a", "model", "m"), words: []string{"agent-a", "m", "low"},
			want: agentIntent{Agent: "agent-a", Model: "m", Effort: "low"}},
		{name: "unicode values", named: named("agent", "エージェント", "model", "モデル-α", "effort", "高い"), words: []string{"エージェント", "モデル-α", "高い"},
			want: agentIntent{Agent: "エージェント", Model: "モデル-α", Effort: "高い"}},
		{name: "template-like values", named: named("agent", "{{.Agent}}", "model", "${MODEL}", "effort", "{effort}"), words: []string{"{{.Agent}}", "${MODEL}", "{effort}"},
			want: agentIntent{Agent: "{{.Agent}}", Model: "${MODEL}", Effort: "{effort}"}},
		{name: "values that look like keywords", named: named("agent", "status", "model", "default", "effort", "none"), words: []string{"status", "default", "none"},
			want: agentIntent{Agent: "status", Model: "default", Effort: "none"}},
		{name: "blank agent", named: named("agent", ""), words: []string{""}, err: errAgentArgBlank},
		{name: "space agent", named: named("agent", " \t"), words: []string{" \t"}, err: errAgentArgBlank},
		{name: "blank model", named: named("agent", "agent-a", "model", " "), words: []string{"agent-a", " "}, err: errAgentArgBlank},
		{name: "extra positional", named: named("agent", "agent-a", "model", "m", "effort", "high", "agent", "x"), words: []string{"agent-a", "m", "high", "x"},
			err: errAgentArgExtra},
	}
}

// Each input decodes to exactly the values given, both as named arguments
// and as words, and the two agree; a malformed one gives no intent.
func TestAgentArgsDecodeNamedAndTextAlike(t *testing.T) {
	for _, tc := range agentArgCases() {
		t.Run(tc.name, func(t *testing.T) {
			fromText, textErr := agentTextArgs(tc.words)
			fromNamed, namedErr := agentNamedArgs(tc.named)
			if tc.err != nil {
				if !errors.Is(textErr, tc.err) || fromText != (agentIntent{}) {
					t.Errorf("text %q = %+v, %v; want no intent, %v", tc.words, fromText, textErr, tc.err)
				}
				if namedErr == nil || fromNamed != (agentIntent{}) {
					t.Errorf("named %+v = %+v, %v; want no intent and an error", tc.named, fromNamed, namedErr)
				}
				return
			}
			if textErr != nil || fromText != tc.want {
				t.Errorf("text %q = %+v, %v; want %+v", tc.words, fromText, textErr, tc.want)
			}
			if namedErr != nil || fromNamed != tc.want {
				t.Errorf("named %+v = %+v, %v; want %+v", tc.named, fromNamed, namedErr, tc.want)
			}
		})
	}
}

// Named arguments that the grammar has no place for are refused, with no
// intent.
func TestAgentNamedArgsRefuseMalformed(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []surface.Arg
		err  error
	}{
		{"unknown name", []surface.Arg{{Name: "agent", Value: "agent-a"}, {Name: "machine", Value: "m1"}}, errAgentArgUnknown},
		{"name in another case", []surface.Arg{{Name: "Agent", Value: "agent-a"}}, errAgentArgUnknown},
		{"repeated agent", []surface.Arg{{Name: "agent", Value: "agent-a"}, {Name: "agent", Value: "agent-b"}}, errAgentArgRepeated},
		{"repeated model", []surface.Arg{{Name: "agent", Value: "agent-a"}, {Name: "model", Value: "a"}, {Name: "model", Value: "b"}}, errAgentArgRepeated},
		{"repeated same value", []surface.Arg{{Name: "agent", Value: "agent-a"}, {Name: "agent", Value: "agent-a"}}, errAgentArgRepeated},
		{"model without agent", []surface.Arg{{Name: "model", Value: "opus"}}, errAgentArgNoAgent},
		{"effort without agent", []surface.Arg{{Name: "effort", Value: "high"}}, errAgentArgNoAgent},
		{"model and effort without agent", []surface.Arg{{Name: "model", Value: "opus"}, {Name: "effort", Value: "high"}}, errAgentArgNoAgent},
		{"blank effort", []surface.Arg{{Name: "agent", Value: "agent-a"}, {Name: "effort", Value: ""}}, errAgentArgBlank},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := agentNamedArgs(tc.args)
			if !errors.Is(err, tc.err) || got != (agentIntent{}) {
				t.Errorf("agentNamedArgs(%+v) = %+v, %v; want no intent, %v", tc.args, got, err, tc.err)
			}
		})
	}
}

// Decoding /agent's arguments, valid or not, calls no control API, changes
// none of the core's rows (so no pending switch is stored), posts nothing
// and leaves the registered commands as they were.
func TestAgentArgsChangeNothing(t *testing.T) {
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	conv := f.conv(id)
	api := f.fe.API
	calls := 0
	f.fe.API = func(c control.Caller) control.API {
		calls++
		return api(c)
	}
	rows := f.rowsOf(t)
	posted := len(f.driver.Calls(conv)) + len(f.driver.Calls(chanConv))
	commands := f.fe.Commands()

	for _, tc := range agentArgCases() {
		_, _ = agentTextArgs(tc.words)
		_, _ = agentNamedArgs(tc.named)
	}
	_, _ = agentNamedArgs([]surface.Arg{{Name: "machine", Value: "m1"}})
	_, _ = agentNamedArgs([]surface.Arg{{Name: "model", Value: "opus"}})

	if calls != 0 {
		t.Errorf("decoding called the control API %d times", calls)
	}
	if after := f.rowsOf(t); after != rows {
		t.Errorf("decoding changed the core's rows:\nbefore:\n%s\nafter:\n%s", rows, after)
	}
	if after := len(f.driver.Calls(conv)) + len(f.driver.Calls(chanConv)); after != posted {
		t.Errorf("decoding made %d calls on the surface", after-posted)
	}
	if after := f.fe.Commands(); !reflect.DeepEqual(after, commands) {
		t.Errorf("decoding changed the registered commands: %+v, was %+v", after, commands)
	}
	for _, s := range commands {
		if s.Name == agentCommand && len(s.Args) != 0 {
			t.Errorf("/agent is registered with options %+v", s.Args)
		}
	}
}

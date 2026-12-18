package chat

import (
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// adversarialReasonValues are parameter values a reason renderer must
// show as they are: non-ASCII text, quotes, newlines, Markdown, mentions
// and template actions, one of them the field the reopen line renders its
// reason into.
var adversarialReasonValues = []string{
	"プラグイン «名前» ü",
	`he said "stop" and 'go' & <b>`,
	"line one\nline two\r\nline three",
	"**bold** _it_ `code` [a](https://example.com/x) # h > q ~~s~~ ||p||",
	"@everyone",
	"<@123>",
	"{{.x}}",
	"{{.reason}}",
	// Names every parameter of the entries tested, so a renderer that
	// substitutes one parameter's value into another's shows.
	"{{.plugin}} {{.point}} {{.state}} {{.thread}} {{.detail}} {{.reason}}",
}

// paramSentinel stands in for an adversarial value: plain letters that
// neither escaping nor template expansion change, so the line rendered
// with it, the value put back in its place, is the line a literal renderer
// shows.
const paramSentinel = "QPARAMSENTINELQ"

// checkLiteralParam checks that got, rendered with value in one parameter,
// is shaped rendered with the sentinel in that parameter, with the value in
// the sentinel's place: the value appears exactly once, byte for byte, and
// nothing in the line was escaped or expanded.
func checkLiteralParam(t *testing.T, what, value, got, shaped string) {
	t.Helper()
	if strings.Count(shaped, paramSentinel) != 1 {
		t.Fatalf("%s: the sentinel line %q does not hold the sentinel once", what, shaped)
	}
	if want := strings.Replace(shaped, paramSentinel, value, 1); got != want {
		t.Errorf("%s, value %q:\n got %q\nwant %q", what, value, got, want)
	}
	if n := strings.Count(got, value); n != 1 {
		t.Errorf("%s: value %q appears %d times in %q, want once", what, value, n, got)
	}
}

// reasonScopes are front ends whose scope "s" is in English and in
// Japanese.
var reasonScopes = map[string]*FrontEnd{
	"en": {Scopes: map[string]Scope{"s": {Language: "en"}}},
	"ja": {Scopes: map[string]Scope{"s": {Language: "ja"}}},
}

// The line of an approved proposal a plugin stopped shows the plugin and
// the point as they were given, in either language: each adversarial value
// appears once, neither escaped nor expanded.
func TestProposalReasonKeepsParametersLiteral(t *testing.T) {
	others := map[string]string{"plugin": "guard", "point": "before_start"}
	for language, f := range reasonScopes {
		for _, param := range []string{"plugin", "point"} {
			with := func(v string) eventData {
				params := map[string]string{}
				for k, o := range others {
					params[k] = o
				}
				params[param] = v
				return eventData{ReasonCode: "plugin_stopped", ReasonParams: params}
			}
			shaped := f.proposalReason("s", with(paramSentinel))
			what := "plugin_stopped " + param + ", " + language
			for _, v := range adversarialReasonValues {
				checkLiteralParam(t, what, v, f.proposalReason("s", with(v)), shaped)
			}
		}
	}
}

// The refusal of a reopen shows its state, thread and detail as they were
// given, in either language, though the reason is rendered first and then
// put into the line as its reason parameter: each adversarial value appears
// once, neither escaped nor expanded on either render.
func TestReopenRefusedKeepsParametersLiteral(t *testing.T) {
	for language, f := range reasonScopes {
		for _, c := range []struct{ code, param string }{
			{"not_closed", "state"},
			{"other_supervisor", "thread"},
			{"restore_failed", "detail"},
			{"unreadable", "detail"},
		} {
			with := func(v string) *control.ReopenRefused {
				return &control.ReopenRefused{Reason: "the words", Code: c.code, Params: map[string]string{c.param: v}}
			}
			shaped := f.reopenRefusedText("s", with(paramSentinel))
			what := c.code + " " + c.param + ", " + language
			for _, v := range adversarialReasonValues {
				checkLiteralParam(t, what, v, f.reopenRefusedText("s", with(v)), shaped)
			}
		}
	}
}

// The whole line, written out here, shows each value with nothing around it
// that the catalog does not put there: the sentinel check above takes the
// line's frame from the renderer, so it cannot see a renderer that wraps
// every value the same way.
func TestReasonLinesWrapNoParameter(t *testing.T) {
	const v = "<@123> **{{.plugin}} {{.reason}}**"
	for _, c := range []struct{ language, got, want string }{
		{"en", reasonScopes["en"].proposalReason("s", eventData{ReasonCode: "plugin_stopped", ReasonParams: map[string]string{"plugin": v, "point": "@everyone"}}),
			"the plugin " + v + " stopped it at @everyone"},
		{"ja", reasonScopes["ja"].proposalReason("s", eventData{ReasonCode: "plugin_stopped", ReasonParams: map[string]string{"plugin": v, "point": "@everyone"}}),
			"プラグイン " + v + " が @everyone で操作を停止しました"},
		{"en", reasonScopes["en"].reopenRefusedText("s", &control.ReopenRefused{Code: "not_closed", Params: map[string]string{"state": v}}),
			"Not reopened: the thread is " + v + ", not closed"},
		{"ja", reasonScopes["ja"].reopenRefusedText("s", &control.ReopenRefused{Code: "other_supervisor", Params: map[string]string{"thread": v}}),
			"開き直しませんでした: このスコープの別のスーパーバイザーのスレッド " + v + " が開いています。同時に開けるのは一つだけです"},
	} {
		if c.got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.language, c.got, c.want)
		}
	}
}

// A reopen refusal's detail that reads as the line's own reason parameter
// is shown as it was given: the second render, which puts the rendered
// reason into "Not reopened: {{.reason}}", does not substitute it again.
// The lines are written out here, not derived from the renderer.
func TestReopenRefusedDoesNotRenderTheDetailTwice(t *testing.T) {
	const detail = "open {{.reason}} {{.detail}}: \"<@123>\" & **{{.x}}**\nnext"
	for _, c := range []struct{ code, language, want string }{
		{"restore_failed", "en", "Not reopened: its directory could not be taken back from trash: " + detail},
		{"restore_failed", "ja", "開き直しませんでした: ディレクトリをゴミ箱から復元できませんでした: " + detail},
		{"unreadable", "en", "Not reopened: its directory cannot be read: " + detail},
		{"unreadable", "ja", "開き直しませんでした: ディレクトリを読み取れません: " + detail},
	} {
		refusal := &control.ReopenRefused{Reason: "the words", Code: c.code, Params: map[string]string{"detail": detail}}
		if got := reasonScopes[c.language].reopenRefusedText("s", refusal); got != c.want {
			t.Errorf("%s, %s:\n got %q\nwant %q", c.code, c.language, got, c.want)
		}
	}
}

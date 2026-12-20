package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Every auth.test answer recorded so far, read in place. Every other body in
// this file is an explicitly labelled in-memory corruption of one of them,
// never an invented Slack answer.
var authCaptures = []string{
	"ack-2026-11-28/00002-auth.json",
	"bot-2026-11-28/00002-auth.json",
	"formats-2026-11-28/00002-auth.json",
	"person-2026-11-28/00002-auth.json",
	"ui-deadline-2026-12-02/00002-ui-auth.json",
	"webhooks-2026-11-28/00002-auth.json",
}

type authCapture struct {
	name     string
	settings Settings
	resp     authTestResponse
	want     authIdentity
}

func loadAuthCapture(t *testing.T, name string) authCapture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Request struct {
			Method string `json:"method"`
		} `json:"request"`
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if record.Request.Method != "auth.test" || record.Status == 0 || len(record.Body) == 0 {
		t.Fatalf("%s: not a complete auth.test recording", name)
	}
	var body struct {
		TeamID string `json:"team_id"`
		UserID string `json:"user_id"`
		BotID  string `json:"bot_id"`
	}
	if err := json.Unmarshal(record.Body, &body); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return authCapture{
		name: name,
		settings: Settings{
			BotTokenFile: "bot-token-file",
			AppTokenFile: "app-token-file",
			TeamID:       body.TeamID,
			BotID:        body.BotID,
		},
		resp: authTestResponse{status: record.Status, body: record.Body},
		want: authIdentity{teamID: body.TeamID, userID: body.UserID, botID: body.BotID},
	}
}

// corruptAuthBody is an in-memory corruption of a captured body, not a capture.
func corruptAuthBody(t *testing.T, body []byte, change func(map[string]any)) []byte {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	change(fields)
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// repeatAuthField is an in-memory corruption of a captured body, not a
// capture: it inserts the JSON-encoded key and value before the captured
// fields, so the object names that key twice.
func repeatAuthField(t *testing.T, body []byte, key, value string) []byte {
	t.Helper()
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) < 2 || trimmed[0] != '{' {
		t.Fatal("captured body is not an object")
	}
	return append([]byte("{"+key+":"+value+","), trimmed[1:]...)
}

// authLeaks lists text no error may hold: the body, every string in it, the
// configured values and token file names.
func authLeaks(t *testing.T, settings Settings, body []byte) []string {
	t.Helper()
	leaks := []string{string(body), settings.TeamID, settings.BotID, settings.BotTokenFile, settings.AppTokenFile}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		case string:
			leaks = append(leaks, v)
		}
	}
	var document any
	if json.Unmarshal(body, &document) == nil {
		walk(document)
	}
	return leaks
}

// requireAuthRejected checks a response yields no identity, wraps want, and
// leaks nothing it was given.
func requireAuthRejected(t *testing.T, label string, settings Settings, resp authTestResponse, want error, leaks ...string) {
	t.Helper()
	got, err := verifyAuthIdentity(settings, resp)
	if got != (authIdentity{}) {
		t.Errorf("%s: identity = %+v, want none", label, got)
	}
	if !errors.Is(err, want) {
		t.Errorf("%s: err = %v, want %v", label, err, want)
		return
	}
	if len(err.Error()) > 160 {
		t.Errorf("%s: diagnostic of %d bytes is not bounded", label, len(err.Error()))
	}
	for _, leak := range append(authLeaks(t, settings, resp.body), leaks...) {
		if leak != "" && strings.Contains(err.Error(), leak) {
			t.Errorf("%s: diagnostic %q holds supplied text", label, err)
		}
	}
}

func TestAuthIdentityAcceptsCaptures(t *testing.T) {
	for _, name := range authCaptures {
		c := loadAuthCapture(t, name)
		got, err := verifyAuthIdentity(c.settings, c.resp)
		if err != nil || got != c.want {
			t.Errorf("%s: = %+v, %v; want %+v", name, got, err, c.want)
		}
		if got.userID == "" || got.userID == got.botID {
			t.Errorf("%s: user %q is not reported apart from bot %q", name, got.userID, got.botID)
		}
	}
}

func TestAuthIdentityRejectsOtherWorkspace(t *testing.T) {
	captures := make([]authCapture, len(authCaptures))
	for i, name := range authCaptures {
		captures[i] = loadAuthCapture(t, name)
	}
	// Recorded answers from other workspaces against each configuration.
	for _, want := range captures {
		for _, other := range captures {
			if other.settings.TeamID == want.settings.TeamID {
				continue
			}
			requireAuthRejected(t, want.name+" answered by "+other.name, want.settings, other.resp, errAuthIdentityRejected)
		}
	}
	c := captures[0]
	// In-memory corruptions of the reported workspace.
	for label, team := range map[string]string{
		"other team":       "T0000000999",
		"lowercase team":   strings.ToLower(c.settings.TeamID),
		"padded team":      " " + c.settings.TeamID,
		"team with suffix": c.settings.TeamID + "0",
	} {
		resp := c.resp
		resp.body = corruptAuthBody(t, c.resp.body, func(f map[string]any) { f["team_id"] = team })
		requireAuthRejected(t, label, c.settings, resp, errAuthIdentityRejected)
	}
}

func TestAuthIdentityRejectsOtherBot(t *testing.T) {
	for _, name := range authCaptures {
		c := loadAuthCapture(t, name)
		// Configured for another bot in the same workspace.
		settings := c.settings
		settings.BotID = "B0000000999"
		requireAuthRejected(t, name+" configured for another bot", settings, c.resp, errAuthIdentityRejected)
		// In-memory corruptions of the reported bot.
		for label, bot := range map[string]string{
			"other bot":      "B0000000999",
			"user as bot":    c.want.userID,
			"lowercase bot":  strings.ToLower(c.settings.BotID),
			"bot with space": c.settings.BotID + " ",
		} {
			resp := c.resp
			resp.body = corruptAuthBody(t, c.resp.body, func(f map[string]any) { f["bot_id"] = bot })
			requireAuthRejected(t, name+" "+label, c.settings, resp, errAuthIdentityRejected)
		}
	}
}

func TestAuthIdentityRequiresSuccess(t *testing.T) {
	for _, name := range authCaptures {
		c := loadAuthCapture(t, name)
		// In-memory corruptions that keep the expected identity but lose or
		// contradict success.
		for label, change := range map[string]func(map[string]any){
			"not ok":          func(f map[string]any) { f["ok"] = false },
			"not ok, error":   func(f map[string]any) { f["ok"] = false; f["error"] = "unrecorded_error" },
			"no ok":           func(f map[string]any) { delete(f, "ok") },
			"string ok":       func(f map[string]any) { f["ok"] = "true" },
			"numeric ok":      func(f map[string]any) { f["ok"] = 1 },
			"null ok":         func(f map[string]any) { f["ok"] = nil },
			"ok with error":   func(f map[string]any) { f["error"] = "unrecorded_error" },
			"ok, null error":  func(f map[string]any) { f["error"] = nil },
			"ok, empty error": func(f map[string]any) { f["error"] = "" },
		} {
			resp := c.resp
			resp.body = corruptAuthBody(t, c.resp.body, change)
			requireAuthRejected(t, name+" "+label, c.settings, resp, errAuthIdentityRejected, "unrecorded_error")
		}
		for _, status := range []int{0, 201, 401, 429, 500} {
			resp := c.resp
			resp.status = status
			requireAuthRejected(t, name+" HTTP "+strconv.Itoa(status), c.settings, resp, errAuthIdentityRejected)
		}
	}
}

func TestAuthIdentityRejectsMalformedFields(t *testing.T) {
	for _, name := range authCaptures {
		c := loadAuthCapture(t, name)
		for _, key := range []string{"team_id", "user_id", "bot_id"} {
			// In-memory corruptions of one required field.
			for label, change := range map[string]func(map[string]any){
				"absent":    func(f map[string]any) { delete(f, key) },
				"empty":     func(f map[string]any) { f[key] = "" },
				"null":      func(f map[string]any) { f[key] = nil },
				"numeric":   func(f map[string]any) { f[key] = 1 },
				"array":     func(f map[string]any) { f[key] = []any{f[key]} },
				"object":    func(f map[string]any) { f[key] = map[string]any{"id": f[key]} },
				"uppercase": func(f map[string]any) { f[strings.ToUpper(key)] = f[key]; delete(f, key) },
			} {
				resp := c.resp
				resp.body = corruptAuthBody(t, c.resp.body, change)
				requireAuthRejected(t, name+" "+label+" "+key, c.settings, resp, errAuthIdentityRejected)
			}
		}
		// In-memory corruptions: a field given twice, with the same or
		// another value, plain or escaped.
		for label, body := range map[string][]byte{
			"same team twice":    repeatAuthField(t, c.resp.body, `"team_id"`, strconv.Quote(c.want.teamID)),
			"other team first":   repeatAuthField(t, c.resp.body, `"team_id"`, `"T0000000999"`),
			"escaped team twice": repeatAuthField(t, c.resp.body, `"te\u0061m_id"`, strconv.Quote(c.want.teamID)),
			"same user twice":    repeatAuthField(t, c.resp.body, `"user_id"`, strconv.Quote(c.want.userID)),
			"same bot twice":     repeatAuthField(t, c.resp.body, `"bot_id"`, strconv.Quote(c.want.botID)),
			"ok twice":           repeatAuthField(t, c.resp.body, `"ok"`, "false"),
			"other field twice":  repeatAuthField(t, c.resp.body, `"is_enterprise_install"`, "false"),
		} {
			resp := c.resp
			resp.body = body
			requireAuthRejected(t, name+" "+label, c.settings, resp, errAuthIdentityRejected)
		}
		// In-memory corruptions of the JSON document itself.
		for label, body := range map[string]string{
			"truncated":         string(c.resp.body[:len(c.resp.body)/2]),
			"empty":             "",
			"null":              "null",
			"array":             "[" + string(c.resp.body) + "]",
			"string":            strconv.Quote(string(c.resp.body)),
			"trailing garbage":  string(c.resp.body) + "x",
			"trailing object":   string(c.resp.body) + string(c.resp.body),
			"trailing value":    string(c.resp.body) + " null",
			"missing close":     strings.TrimSuffix(strings.TrimSpace(string(c.resp.body)), "}"),
			"invalid separator": strings.Replace(string(c.resp.body), ",", ";", 1),
		} {
			resp := c.resp
			resp.body = []byte(body)
			requireAuthRejected(t, name+" malformed "+label, c.settings, resp, errAuthIdentityRejected)
		}
		// White space around the captured object is still one object.
		resp := c.resp
		resp.body = []byte("\n " + string(c.resp.body) + " \n")
		if got, err := verifyAuthIdentity(c.settings, resp); err != nil || got != c.want {
			t.Errorf("%s padded with white space: = %+v, %v", name, got, err)
		}
	}
}

func TestAuthIdentityRefusesEmptyExpectation(t *testing.T) {
	c := loadAuthCapture(t, authCaptures[0])
	for label, change := range map[string]func(*Settings){
		"no team":    func(s *Settings) { s.TeamID = "" },
		"no bot":     func(s *Settings) { s.BotID = "" },
		"no setting": func(s *Settings) { *s = Settings{} },
	} {
		settings := c.settings
		change(&settings)
		requireAuthRejected(t, label, settings, c.resp, errAuthIdentityConfig)
		_, err := verifyAuthIdentity(settings, c.resp)
		if err != nil && !strings.Contains(err.Error(), `"team_id"`) && !strings.Contains(err.Error(), `"bot_id"`) {
			t.Errorf("%s: diagnostic %q names no configuration field", label, err)
		}
	}
}

func TestAuthIdentityTransportFailure(t *testing.T) {
	for _, name := range authCaptures {
		c := loadAuthCapture(t, name)
		// Transport failures claim nothing, even with a captured body at hand.
		secret := errors.New("dial tcp https://example.invalid/secret-url: xoxb-secret-token")
		resp := c.resp
		resp.err = secret
		requireAuthRejected(t, name+" transport failure", c.settings, resp, errAuthIdentityRejected, "secret-url", "xoxb-secret-token", "dial tcp")
		if _, err := verifyAuthIdentity(c.settings, resp); errors.Is(err, secret) {
			t.Errorf("%s: transport error %v is kept", name, err)
		}
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			resp.err = errors.Join(secret, cause)
			requireAuthRejected(t, name+" context failure", c.settings, resp, errAuthIdentityRejected, "secret-url", "xoxb-secret-token", "dial tcp")
			if _, err := verifyAuthIdentity(c.settings, resp); !errors.Is(err, cause) || errors.Is(err, secret) {
				t.Errorf("%s context failure: err = %v, want only %v kept", name, err, cause)
			}
		}
	}
}

// The check reads only what it is handed: its file imports nothing that
// reads a file or opens a connection.
func TestAuthIdentityWireIsOffline(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "auth_identity_wire.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"bytes": true, "context": true, "encoding/json": true, "errors": true, "fmt": true, "io": true}
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !allowed[path] {
			t.Errorf("auth_identity_wire.go imports %s", spec.Path.Value)
		}
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/surface"
	chatfake "github.com/yousan/hataori/internal/surface/fake"
)

// numbers is a driver whose ids are digits.
type numbers struct{ *chatfake.Driver }

func (numbers) CheckChannelID(id string) error { return digits("channel", id) }
func (numbers) CheckPersonID(id string) error  { return digits("person", id) }

func digits(what, id string) error {
	if id == "" || strings.Trim(id, "0123456789") != "" {
		return fmt.Errorf("'%s' is no %s id", id, what)
	}
	return nil
}

// Ids that no channel or person can have end the start only when nothing
// can come of the chat; otherwise each is one line, and the start goes on
// (#3053).
func TestChatIDsAreChecked(t *testing.T) {
	for name, c := range map[string]struct {
		cfg    string
		fails  string   // in the error
		logged []string // each in one ERROR line
	}{
		"all good": {cfg: `"owner": "1", "scopes": [{"key": "2", "client": "num", "enabled": true}]`},
		"the only channel": {cfg: `"owner": "1", "scopes": [{"key": "9", "client": "num"}, {"key": "#general", "client": "num", "enabled": true}]`,
			fails: `config: key "scopes[1].key": '#general' is no channel id`},
		"one of two channels": {cfg: `"owner": "1", "scopes": [{"key": "2", "client": "num", "enabled": true}, {"key": "#general", "client": "num", "enabled": true}]`,
			logged: []string{"scopes[1].key: '#general' is no channel id"}},
		"a disabled channel": {cfg: `"owner": "1", "scopes": [{"key": "2", "client": "num", "enabled": true}, {"key": "#general", "client": "num"}]`},
		"the owner": {cfg: `"owner": "<your id>", "scopes": [{"key": "2", "client": "num", "enabled": true}]`,
			fails: `config: key "owner": '<your id>' is no person id`},
		"the owner, but not a poster": {cfg: `"owner": "me", "scopes": [{"key": "2", "client": "num", "enabled": true, "posters": ["3"]}]`,
			logged: []string{"owner: 'me' is no person id"}},
		"the only person": {cfg: `"owner": "ada", "people": [{"name": "ada", "ids": ["num:ada"]}], "scopes": [{"key": "2", "client": "num", "enabled": true}]`,
			fails: `config: key "people[0].ids[0]": 'ada' is no person id`},
		"one id of two": {cfg: `"owner": "ada", "people": [{"name": "ada", "ids": ["num:1", "num:ada"]}], "scopes": [{"key": "2", "client": "num", "enabled": true}]`,
			logged: []string{"people[0].ids[1]: 'ada' is no person id"}},
		"with a dashboard": {cfg: `"owner": "me", "dashboard": {"listen": "127.0.0.1:0"}, "scopes": [{"key": "#general", "client": "num", "enabled": true}]`,
			logged: []string{"scopes[0].key: '#general' is no channel id", "owner: 'me' is no person id"}},
		"with the desktop app's local work": {cfg: `"owner": "me", "scopes": [{"key": "#general", "client": "num", "enabled": true}, {"key": "desktop.local", "client": "desktop", "enabled": true}]`,
			logged: []string{"scopes[0].key: '#general' is no channel id", "owner: 'me' is no person id"}},
		"another service's owner": {cfg: `"owner": "me", "scopes": [{"key": "2", "client": "num", "enabled": true}, {"key": "s", "client": "any", "enabled": true}]`},
	} {
		t.Run(name, func(t *testing.T) {
			drivers := map[string]surface.Driver{"num": numbers{chatfake.New()}}
			settings := map[string]any{"num": struct{}{}}
			if strings.Contains(c.cfg, `"any"`) {
				drivers["any"], settings["any"] = chatfake.New(), struct{}{}
			}
			ds, _ := json.Marshal(settings)
			cfg, err := instance.ParseConfig([]byte(`{"trigger": "!go", "idle": "1h", "adapters": {"a": {}}, "drivers": ` + string(ds) + `, ` + c.cfg + `}`))
			if err != nil {
				t.Fatal(err)
			}
			var log bytes.Buffer
			err = checkChatIDs(cfg, drivers, slog.New(slog.NewTextHandler(&log, nil)))
			if c.fails == "" && err != nil || c.fails != "" && (err == nil || err.Error() != c.fails) {
				t.Errorf("error %v, want %q", err, c.fails)
			}
			if n := strings.Count(log.String(), "level=ERROR"); n != len(c.logged) {
				t.Errorf("%d lines logged, want %d:\n%s", n, len(c.logged), log.String())
			}
			for _, l := range c.logged {
				if !strings.Contains(log.String(), l) {
					t.Errorf("not logged: %s\n%s", l, log.String())
				}
			}
		})
	}
}

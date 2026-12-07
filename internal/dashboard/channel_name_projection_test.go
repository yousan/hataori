package dashboard

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// Exercise the authenticated HTTP handler and real core logger together: an
// interface-only fake cannot reproduce the optional lookup's refusal warning.
func TestScopeNamesOptionalReadDoesNotLogRefusal(t *testing.T) {
	f := newMemberBrowserFixture(t)
	keys := []string{"scope-one", "scope-other-private"}
	for _, key := range keys {
		sc := f.c.Scopes[key]
		sc.Name = "Configured " + key
		f.c.Scopes[key] = sc
	}
	var restrict func(*control.Caller)
	f.s.For = func(person string) (control.API, bool) {
		caller := control.Caller{Principal: control.Principal(person), Scopes: keys, May: control.OpRead | control.OpTrust, Via: "dashboard"}
		if restrict != nil {
			restrict(&caller)
		}
		return f.c.As(caller), true
	}
	f.c.ObserveChannelNames(t.Context())
	var captured bytes.Buffer
	f.c.Log = slog.New(slog.NewTextHandler(&captured, nil))
	owner, err := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayLocal, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	member, err := f.s.newSession(f.now.Add(time.Hour), "grace", control.WayLocal, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	// A scoped member session reads the list through MemberFor, not For.
	f.decide(t, "approve")
	scoped := f.exchange(t, f.mint(t))
	saved := make(map[string]control.ChannelName)
	for _, key := range keys {
		w := f.request(ChannelNamePath+"?scope="+key, http.MethodGet, "Bearer", owner, "", f.s.local)
		var initial control.ChannelName
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &initial) != nil {
			t.Fatalf("owner read: %d %s", w.Code, w.Body)
		}
		body, err := json.Marshal(map[string]string{"scope": key, "version": initial.Version, "name": "Owner private " + key})
		if err != nil {
			t.Fatal(err)
		}
		w = f.request(ChannelNamePath, http.MethodPost, "Bearer", owner, string(body), f.s.local)
		var setting control.ChannelName
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &setting) != nil || setting.Name != "Owner private "+key {
			t.Fatalf("owner save: %d %s", w.Code, w.Body)
		}
		saved[key] = setting
	}
	for _, tc := range []struct {
		name, token string
		owner       bool
		restrict    func(*control.Caller)
		visible     int
	}{
		{"non-owner", member, false, nil, len(keys)},
		{"scoped-member", scoped, false, nil, 1},
		{"owner", owner, true, nil, len(keys)},
		{"list-only-owner", owner, false, func(c *control.Caller) { c.Limit = &control.Limit{Operations: []string{"Scopes"}} }, len(keys)},
		{"no-text-owner", owner, false, func(c *control.Caller) { c.NoText = true }, len(keys)},
		{"proposal-owner", owner, false, func(c *control.Caller) { c.Propose = true }, len(keys)},
		{"plugin-owner", owner, false, func(c *control.Caller) { c.Via = "plugin" }, len(keys)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			restrict = tc.restrict
			defer func() { restrict = nil }()
			for refresh := 0; refresh < 2; refresh++ {
				captured.Reset()
				w := f.request(ScopesPath, http.MethodGet, "Bearer", tc.token, "", f.s.local)
				var scopes []control.ScopeInfo
				if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &scopes) != nil || len(scopes) != tc.visible {
					t.Fatalf("scope list: %d %s", w.Code, w.Body)
				}
				for _, scope := range scopes {
					want := f.c.Scopes[scope.Key].Name
					if tc.owner {
						want = saved[scope.Key].Name
					}
					if scope.Name != want {
						t.Errorf("scope %s name = %q, want %q", scope.Key, scope.Name, want)
					}
				}
				if strings.Contains(captured.String(), "control call refused") {
					t.Errorf("ordinary scope refresh logged a refusal:\n%s", &captured)
				}
			}
		})
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		t.Run("explicit-"+method, func(t *testing.T) {
			captured.Reset()
			path, body, op := ChannelNamePath+"?scope="+keys[0], "", "ChannelName"
			if method == http.MethodPost {
				path, op = ChannelNamePath, "SetChannelName"
				b, err := json.Marshal(map[string]string{"scope": keys[0], "version": saved[keys[0]].Version, "name": "Denied replacement"})
				if err != nil {
					t.Fatal(err)
				}
				body = string(b)
			}
			w := f.request(path, method, "Bearer", member, body, f.s.local)
			if w.Code != http.StatusForbidden {
				t.Fatalf("explicit non-owner setting request: %d %s", w.Code, w.Body)
			}
			log := captured.String()
			for _, want := range []string{"level=WARN", `msg="control call refused"`, "op=" + op, "scope=" + keys[0], "person=grace", "via=dashboard"} {
				if !strings.Contains(log, want) {
					t.Errorf("explicit refusal log missing %q:\n%s", want, log)
				}
			}
		})
	}
	for _, key := range keys {
		w := f.request(ChannelNamePath+"?scope="+key, http.MethodGet, "Bearer", owner, "", f.s.local)
		var setting control.ChannelName
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &setting) != nil || setting != saved[key] {
			t.Fatalf("refused requests changed owner setting: %d %s", w.Code, w.Body)
		}
	}
}

package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

func TestChannelNameHTTPReadWriteRefusalAndRequestChecks(t *testing.T) {
	f := newMemberBrowserFixture(t)
	f.s.For = func(person string) (control.API, bool) {
		return f.c.As(control.Caller{Principal: control.Principal(person), Scopes: []string{"scope-one"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}), true
	}
	token, err := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayLocal, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	path := ChannelNamePath + "?scope=scope-one"
	w := f.request(path, "GET", "Bearer", token, "", f.s.local)
	var initial control.ChannelName
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &initial) != nil || initial.Version == "" {
		t.Fatalf("read: %d %s", w.Code, w.Body)
	}
	body := func(version string) string {
		b, _ := json.Marshal(map[string]string{"scope": "scope-one", "version": version, "name": "Synthetic garden"})
		return string(b)
	}
	for _, input := range []string{`{}`, body(initial.Version) + `{}`, `{"scope":"scope-one","unknown":true}`, `{"scope":"scope-one","name":" x"}`} {
		w = f.request(ChannelNamePath, "POST", "Bearer", token, input, f.s.local)
		if w.Code != 400 && w.Code != 403 && w.Code != 409 {
			t.Fatalf("invalid: %d", w.Code)
		}
	}
	w = f.request(ChannelNamePath, "POST", "Bearer", token, body(initial.Version), f.s.local)
	var saved control.ChannelName
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Name != "Synthetic garden" {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	w = f.request(path, "GET", "Bearer", token, "", f.s.local)
	var read control.ChannelName
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &read) != nil || read != saved {
		t.Fatal("HTTP read-back differed")
	}
	w = f.request(ScopesPath, "GET", "Bearer", token, "", f.s.local)
	if w.Code != 200 || !strings.Contains(w.Body.String(), saved.Name) {
		t.Fatal("owner dashboard scopes missed override")
	}
	public, err := f.c.As(control.Caller{Principal: "ada", Scopes: []string{"scope-one"}, May: control.OpRead}).Scopes(t.Context())
	if err != nil || len(public) != 1 || public[0].Name == saved.Name {
		t.Fatal("public Scopes semantics changed", err)
	}
	w = f.request(ChannelNamePath, "POST", "Bearer", token, body(initial.Version), f.s.local)
	if w.Code != 409 {
		t.Fatalf("stale: %d", w.Code)
	}
	if w = f.request(ChannelNamePath+"?scope=scope-other-private", "GET", "Bearer", token, "", f.s.local); w.Code != 403 {
		t.Fatalf("cross-scope: %d", w.Code)
	}
	other, _ := f.s.newSession(f.now.Add(time.Hour), "grace", control.WayLocal, time.Time{})
	if w = f.request(path, "GET", "Bearer", other, "", f.s.local); w.Code != 403 {
		t.Fatalf("other person read: %d", w.Code)
	}
	if w = f.request(ChannelNamePath, "POST", "Bearer", other, body(saved.Version), f.s.local); w.Code != 403 {
		t.Fatalf("other person wrote: %d", w.Code)
	}
	for _, origin := range []string{"", "https://elsewhere.example.test"} {
		r := httptest.NewRequest("POST", f.s.local.base.String()+ChannelNamePath, strings.NewReader(body(saved.Version)))
		r.Header.Set("Authorization", "Bearer "+token)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		f.s.handler(f.s.local).ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("origin %q: %d", origin, w.Code)
		}
	}
	web, _ := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayWeb, time.Time{})
	f.now = f.now.Add(6 * time.Minute)
	if w = f.request(ChannelNamePath, "POST", "Bearer", web, body(saved.Version), f.s.web); w.Code != 428 {
		t.Fatalf("old web proof: %d %s", w.Code, w.Body)
	}
	f.decide(t, "approve")
	member := f.exchange(t, f.mint(t))
	if w = f.request(path, "GET", "Bearer", member, "", f.s.local); w.Code != 401 {
		t.Fatalf("scoped member obtained settings: %d", w.Code)
	}
	if _, err := f.c.Store.DB.Exec(`DROP TABLE dashboard_channel_names`); err != nil {
		t.Fatal(err)
	}
	if w = f.request(path, "GET", "Bearer", token, "", f.s.local); w.Code != 500 || strings.Contains(w.Body.String(), "dashboard_channel_names") {
		t.Fatalf("storage error: %d %s", w.Code, w.Body)
	}
	w = f.request(ScopesPath, "GET", "Bearer", token, "", f.s.local)
	var fallback []control.ScopeInfo
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &fallback) != nil || len(fallback) != 1 || fallback[0].Name != initial.Configured {
		t.Fatalf("optional label failure hid configured channels: %d %s", w.Code, w.Body)
	}
}

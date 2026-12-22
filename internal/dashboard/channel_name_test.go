package dashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func TestChannelNameProjectionLockKeepsScopeFallbackBounded(t *testing.T) {
	f := newMemberBrowserFixture(t)
	keys := []string{"scope-one", "scope-other-private"}
	for _, key := range keys {
		sc := f.c.Scopes[key]
		sc.Name = "Synthetic configured " + key
		f.c.Scopes[key] = sc
	}
	f.s.For = func(person string) (control.API, bool) {
		return f.c.As(control.Caller{Principal: control.Principal(person), Scopes: keys, May: control.OpRead | control.OpTrust, Via: "dashboard"}), true
	}
	f.c.ObserveChannelNames(t.Context())
	ownerAPI, _ := f.s.For("ada")
	names := ownerAPI.(control.ChannelNameSettings)
	initial, err := names.ChannelName(t.Context(), keys[0])
	if err != nil {
		t.Fatal(err)
	}
	saved, err := names.SetChannelName(t.Context(), keys[0], initial.Version, "Synthetic owner override")
	if err != nil {
		t.Fatal(err)
	}
	token, err := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayLocal, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	other, err := sql.Open("sqlite", filepath.Join(f.root, store.File))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	conn, err := other.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	// Bound even the no-fix control: this test owns and releases only its lock.
	release, released := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(released)
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-release:
		}
		conn.ExecContext(context.Background(), "ROLLBACK")
	}()
	unlock := func() {
		select {
		case <-release:
		default:
			close(release)
		}
		<-released
	}
	defer unlock()
	start := time.Now()
	w := f.request(ScopesPath, "GET", "Bearer", token, "", f.s.local)
	elapsed := time.Since(start)
	unlock()
	if elapsed > 2500*time.Millisecond {
		t.Fatalf("optional labels delayed the scope list for %v", elapsed)
	}
	var scopes []control.ScopeInfo
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &scopes) != nil || len(scopes) != len(keys) {
		t.Fatalf("optional lock hid visible scopes: %d %s", w.Code, w.Body)
	}
	for _, scope := range scopes {
		if scope.Name != f.c.Scopes[scope.Key].Name {
			t.Fatal("optional lock changed configured fallback", scope)
		}
	}
	if _, err := f.c.Store.DB.ExecContext(t.Context(), "CREATE TABLE synthetic_after_projection (value TEXT)"); err != nil {
		t.Fatal("optional projection left ordinary storage unavailable", err)
	}
	w = f.request(ScopesPath, "GET", "Bearer", token, "", f.s.local)
	if w.Code != 200 || !strings.Contains(w.Body.String(), saved.Name) {
		t.Fatalf("optional projection did not recover the saved label: %d %s", w.Code, w.Body)
	}
}

func TestChannelNameHTTPReadWriteRefusalAndRequestChecks(t *testing.T) {
	f := newMemberBrowserFixture(t)
	f.s.For = func(person string) (control.API, bool) {
		return f.c.As(control.Caller{Principal: control.Principal(person), Scopes: []string{"scope-one"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}), true
	}
	f.c.ObserveChannelNames(t.Context())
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
		if w.Code != http.StatusBadRequest {
			t.Fatalf("invalid: %d", w.Code)
		}
	}
	// encoding/json replaces malformed UTF-8 with U+FFFD; reject it before
	// decoding so invalid bytes cannot become a successful different name.
	invalidUTF8 := strings.Replace(body(initial.Version), "Synthetic garden", string([]byte{0xff}), 1)
	w = f.request(ChannelNamePath, "POST", "Bearer", token, invalidUTF8, f.s.local)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid UTF-8: %d %s", w.Code, w.Body)
	}
	w = f.request(path, "GET", "Bearer", token, "", f.s.local)
	var afterInvalid control.ChannelName
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &afterInvalid) != nil || afterInvalid != initial {
		t.Fatal("invalid UTF-8 changed the saved value/version", w.Code, w.Body)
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
	w = f.request(ScopesPath, "GET", "Bearer", other, "", f.s.local)
	if w.Code != 200 || strings.Contains(w.Body.String(), saved.Name) {
		t.Fatalf("other person's scope list exposed owner override: %d %s", w.Code, w.Body)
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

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

func TestWorkerEffortHTTPAuthorityVersionAndErrors(t *testing.T) {
	f := newMemberBrowserFixture(t)
	f.s.For = func(person string) (control.API, bool) {
		return f.c.As(control.Caller{Principal: control.Principal(person), Scopes: []string{"scope-one"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}), true
	}
	f.c.ObserveWorkerEffort(t.Context())
	token, err := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayLocal, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	path := WorkerEffortPath + "?scope=scope-one"
	w := f.request(path, "GET", "Bearer", token, "", f.s.local)
	var initial control.WorkerEffort
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &initial) != nil || initial.Version == "" {
		t.Fatalf("read %d %s", w.Code, w.Body)
	}
	body := func(version, effort string) string {
		b, _ := json.Marshal(map[string]string{"scope": "scope-one", "version": version, "effort": effort})
		return string(b)
	}
	for _, in := range []string{`{}`, `{"scope":"scope-one","unknown":true}`, body(initial.Version, "invalid"), body(initial.Version, "high") + `{}`} {
		if w = f.request(WorkerEffortPath, "POST", "Bearer", token, in, f.s.local); w.Code != 400 {
			t.Fatalf("invalid %d %s", w.Code, w.Body)
		}
	}
	w = f.request(WorkerEffortPath, "POST", "Bearer", token, body(initial.Version, "high"), f.s.local)
	var saved control.WorkerEffort
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.Effective != "high" {
		t.Fatalf("save %d %s", w.Code, w.Body)
	}
	w = f.request(path, "GET", "Bearer", token, "", f.s.local)
	var actual control.WorkerEffort
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &actual) != nil || actual != saved {
		t.Fatal("read-back differed")
	}
	if w = f.request(WorkerEffortPath, "POST", "Bearer", token, body(initial.Version, "low"), f.s.local); w.Code != 409 {
		t.Fatalf("stale %d", w.Code)
	}
	other, _ := f.s.newSession(f.now.Add(time.Hour), "grace", control.WayLocal, time.Time{})
	if w = f.request(path, "GET", "Bearer", other, "", f.s.local); w.Code != 403 {
		t.Fatalf("other person read %d", w.Code)
	}
	if w = f.request(WorkerEffortPath, "POST", "Bearer", other, body(saved.Version, "low"), f.s.local); w.Code != 403 {
		t.Fatalf("other person wrote %d", w.Code)
	}
	if w = f.request(WorkerEffortPath+"?scope=scope-other-private", "GET", "Bearer", token, "", f.s.local); w.Code != 403 {
		t.Fatalf("cross-scope %d", w.Code)
	}
	for _, origin := range []string{"", "https://wrong.example.test"} {
		r := httptest.NewRequest("POST", f.s.local.base.String()+WorkerEffortPath, strings.NewReader(body(saved.Version, "low")))
		r.Header.Set("Authorization", "Bearer "+token)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		f.s.handler(f.s.local).ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("origin %q %d", origin, w.Code)
		}
	}
	web, _ := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayWeb, time.Time{})
	f.now = f.now.Add(6 * time.Minute)
	if w = f.request(WorkerEffortPath, "POST", "Bearer", web, body(saved.Version, "low"), f.s.web); w.Code != 428 {
		t.Fatalf("old proof %d", w.Code)
	}
	f.decide(t, "approve")
	member := f.exchange(t, f.mint(t))
	if w = f.request(path, "GET", "Bearer", member, "", f.s.local); w.Code != 401 {
		t.Fatalf("member read %d", w.Code)
	}
	if _, err := f.c.Store.DB.Exec(`DROP TABLE dashboard_worker_effort`); err != nil {
		t.Fatal(err)
	}
	if w = f.request(path, "GET", "Bearer", token, "", f.s.local); w.Code != 500 || strings.Contains(w.Body.String(), "dashboard_worker_effort") {
		t.Fatalf("storage error %d %s", w.Code, w.Body)
	}
}

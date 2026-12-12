package dashboard

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

func TestTrustWithdrawalHTTPAuthorityAndReadBack(t *testing.T) {
	f := newMemberBrowserFixture(t)
	f.s.For = func(person string) (control.API, bool) {
		return f.c.As(control.Caller{Principal: control.Principal(person), Scopes: []string{"scope-one"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}), true
	}
	if _, err := f.c.Store.DB.Exec(`INSERT INTO trusted_files(id,scope,repo,file,trusted_by,created_at) VALUES(1,'scope-one','https://example.test/garden.git','.mcp.json','ada',1000)`); err != nil {
		t.Fatal(err)
	}
	token, err := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayLocal, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	path := TrustWithdrawalPath + "?scope=scope-one&id=1"
	w := f.request(path, "GET", "Bearer", token, "", f.s.local)
	var initial control.TrustWithdrawal
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &initial) != nil || initial.Record.ID != 1 || initial.Version == "" {
		t.Fatal("read", w.Code, w.Body)
	}
	body := func(version string, id, confirm int64) string {
		b, _ := json.Marshal(map[string]any{"scope": "scope-one", "version": version, "id": id, "confirm": confirm})
		return string(b)
	}
	for _, in := range []string{`{}`, `{"scope":"scope-one","id":1,"confirm":1,"file":".mcp.json"}`, body(initial.Version, 0, 0), body(initial.Version, 1, 2), body(initial.Version, 1, 1) + `{}`} {
		if w = f.request(TrustWithdrawalPath, "POST", "Bearer", token, in, f.s.local); w.Code != 400 {
			t.Fatal("invalid", w.Code, w.Body)
		}
	}
	if w = f.request(TrustWithdrawalPath, "POST", "Bearer", token, body("stale", 1, 1), f.s.local); w.Code != 409 {
		t.Fatal("stale", w.Code)
	}
	other, _ := f.s.newSession(f.now.Add(time.Hour), "grace", control.WayLocal, time.Time{})
	if w = f.request(path, "GET", "Bearer", other, "", f.s.local); w.Code != 403 {
		t.Fatal("crossperson read", w.Code)
	}
	if w = f.request(TrustWithdrawalPath, "POST", "Bearer", other, body(initial.Version, 1, 1), f.s.local); w.Code != 403 {
		t.Fatal("crossperson write", w.Code)
	}
	if w = f.request(TrustWithdrawalPath+"?scope=other&id=1", "GET", "Bearer", token, "", f.s.local); w.Code != 403 {
		t.Fatal("crossscope", w.Code)
	}
	for _, origin := range []string{"", "https://wrong.example.test"} {
		r := httptest.NewRequest("POST", f.s.local.base.String()+TrustWithdrawalPath, strings.NewReader(body(initial.Version, 1, 1)))
		r.Header.Set("Authorization", "Bearer "+token)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		f.s.handler(f.s.local).ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("origin", origin, w.Code)
		}
	}
	web, _ := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayWeb, time.Time{})
	f.now = f.now.Add(6 * time.Minute)
	if w = f.request(TrustWithdrawalPath, "POST", "Bearer", web, body(initial.Version, 1, 1), f.s.web); w.Code != 428 {
		t.Fatal("old proof", w.Code)
	}
	f.decide(t, "approve")
	member := f.exchange(t, f.mint(t))
	if w = f.request(path, "GET", "Bearer", member, "", f.s.local); w.Code != 401 {
		t.Fatal("member", w.Code)
	}
	if _, err := f.c.Store.DB.Exec(`CREATE TRIGGER fixture_refuse_delete BEFORE DELETE ON trusted_files BEGIN SELECT RAISE(ABORT,'synthetic refusal'); END`); err != nil {
		t.Fatal(err)
	}
	if w = f.request(TrustWithdrawalPath, "POST", "Bearer", token, body(initial.Version, 1, 1), f.s.local); w.Code != 500 || strings.Contains(w.Body.String(), "synthetic refusal") {
		t.Fatal("storage", w.Code, w.Body)
	}
	if w = f.request(path, "GET", "Bearer", token, "", f.s.local); w.Code != 200 {
		t.Fatal("error removed trust", w.Code)
	}
	if _, err := f.c.Store.DB.Exec(`DROP TRIGGER fixture_refuse_delete`); err != nil {
		t.Fatal(err)
	}
	w = f.request(TrustWithdrawalPath, "POST", "Bearer", token, body(initial.Version, 1, 1), f.s.local)
	var receipt control.TrustWithdrawalReceipt
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &receipt) != nil || !receipt.Removed || receipt.ID != 1 || receipt.Scope != "scope-one" {
		t.Fatal("withdraw", w.Code, w.Body)
	}
	if w = f.request(path, "GET", "Bearer", token, "", f.s.local); w.Code != 404 {
		t.Fatal("actual removal readback", w.Code)
	}
	if w = f.request(TrustWithdrawalPath, "POST", "Bearer", token, body(initial.Version, 1, 1), f.s.local); w.Code != 404 {
		t.Fatal("vanished", w.Code)
	}
}

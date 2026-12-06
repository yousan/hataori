package dashboard

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// Exercise the unchanged settings operations through the real handler, with
// disposable storage and signed synthetic sessions. No listener, daemon, agent,
// live configuration, authenticator/device or external service is involved.
func TestSettingsKeepOwnPasskeysAndFreshRegistrationProof(t *testing.T) {
	f := newMemberBrowserFixture(t)
	root, err := os.OpenRoot(f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	f.s.keys = &passkeyFile{root: root, log: f.s.Log}
	f.s.rp, err = relyingParty(f.s.web)
	if err != nil {
		t.Fatal(err)
	}
	f.s.grants = map[[32]byte]grant{}
	f.s.ceremonies = map[[32]byte]ceremony{}
	f.s.removed = map[string]time.Time{}
	f.s.passkeyRoutes()
	if err = f.s.keys.save([]passkey{{ID: []byte("own-fixture-key"), Person: "ada", Made: f.now}, {ID: []byte("other-fixture-key"), Person: "other-person", Made: f.now}}); err != nil {
		t.Fatal(err)
	}
	session := func() string {
		t.Helper()
		s, e := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayWeb, time.Time{})
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	own, otherSession := session(), session()
	begin := func(token, proof string) int {
		t.Helper()
		w := f.request(PasskeyRegisterBeginPath, "POST", "Bearer", token, fmt.Sprintf(`{"register":%q}`, proof), f.s.web)
		return w.Code
	}
	if got := begin(own, ""); got != http.StatusForbidden {
		t.Fatalf("session alone registered: %d", got)
	}
	proof, err := f.s.newGrant("ada", own, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := begin(otherSession, proof.Token); got != http.StatusForbidden {
		t.Fatalf("other session used proof: %d", got)
	}
	if got := begin(own, proof.Token); got != http.StatusOK {
		t.Fatalf("own fresh proof refused: %d", got)
	}
	f.now = f.now.Add(RegisterWithin)
	if got := begin(own, proof.Token); got != http.StatusForbidden {
		t.Fatalf("expired proof used: %d", got)
	}
	w := f.request(PasskeysPath, "GET", "Bearer", own, "", f.s.web)
	ownID := base64.RawURLEncoding.EncodeToString([]byte("own-fixture-key"))
	otherID := base64.RawURLEncoding.EncodeToString([]byte("other-fixture-key"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), ownID) || strings.Contains(w.Body.String(), otherID) {
		t.Fatal("passkey list lost own-person boundary")
	}
	if w = f.request(PasskeysPath+"/"+otherID, "DELETE", "Bearer", own, "", f.s.web); w.Code != 404 {
		t.Fatalf("removed another person's key: %d", w.Code)
	}
	if w = f.request(PasskeysPath+"/"+ownID, "DELETE", "Bearer", own, "", f.s.web); w.Code != 204 {
		t.Fatalf("own key removal failed: %d", w.Code)
	}
	keys, err := f.s.keys.list()
	if err != nil || len(keys) != 1 || keys[0].Person != "other-person" {
		t.Fatal("removal affected another person's key")
	}
	f.decide(t, "approve")
	member := f.exchange(t, f.mint(t))
	for _, route := range []string{ScopesPath, TrustsPath, PasskeysPath} {
		w = f.request(route, "GET", "Bearer", member, "", f.s.local)
		if (route == ScopesPath && w.Code != 200) || (route != ScopesPath && w.Code != 401 && w.Code != 403) || strings.Contains(w.Body.String(), otherID) || strings.Contains(w.Body.String(), "scope-other-private") {
			t.Fatalf("settings read leaked scope or another person's key on %s: %d", route, w.Code)
		}
	}
	// Existing owner-only access decisions must still reject this member.
	w = f.request(DashboardAccessPath, "POST", "Bearer", member, `{"action":"approve"}`, f.s.local)
	if w.Code != http.StatusForbidden {
		t.Fatalf("member gained owner setting action: %d", w.Code)
	}
}

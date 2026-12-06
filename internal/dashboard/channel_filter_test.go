package dashboard

import (
	"net/http"
	"strings"
	"testing"
)

// Browser presentation preferences are not server-side grants. Exercise the
// actual scoped core/dashboard path in-process with a disposable fixture; no
// socket, agent, service, host process or real configuration is involved.
func TestChannelPresentationCannotChangeMemberAuthority(t *testing.T) {
	f := newMemberBrowserFixture(t)
	f.decide(t, "approve")
	token := f.exchange(t, f.mint(t))
	for _, query := range []string{"", "?channels=all", "?channels=scope-other-private&preset=served", "?favorites=scope-other-private&selected=scope-other-private"} {
		w := f.request(ScopesPath+query, "GET", "Bearer", token, "", f.s.local)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "scope-one") || strings.Contains(w.Body.String(), "scope-other-private") {
			t.Fatalf("presentation query changed server-permitted scope set: status %d", w.Code)
		}
		for _, route := range []string{"/api/send", "/api/stop", "/api/attach", "/api/act/check", "/api/operate/check"} {
			w := f.request(route+query, "POST", "Bearer", token, `{"thread":1,"scope":"scope-other-private"}`, f.s.local)
			if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden && w.Code != http.StatusMethodNotAllowed {
				t.Fatalf("presentation query enabled member worker action %s: status %d", route, w.Code)
			}
		}
	}
}

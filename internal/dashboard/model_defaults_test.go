package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

type dashboardModelFixture struct {
	control.API
	reads   []control.ModelTarget
	changes []control.ModelPreferenceChange
	view    control.ModelPreferenceView
	err     error
}

func (f *dashboardModelFixture) ModelPreferences(_ context.Context, target control.ModelTarget) (control.ModelPreferenceView, error) {
	f.reads = append(f.reads, target)
	return f.view, f.err
}

func (f *dashboardModelFixture) SetModelPreferences(_ context.Context, change control.ModelPreferenceChange) (control.ModelPreferenceView, error) {
	f.changes = append(f.changes, change)
	return f.view, f.err
}

func TestModelDefaultsHTTPKeepsAuthenticationOriginAndExactPayload(t *testing.T) {
	f := newMemberBrowserFixture(t)
	base, _ := f.s.For("ada")
	stub := &dashboardModelFixture{API: base, view: control.ModelPreferenceView{Target: control.ModelTarget{Kind: control.ModelOrdinaryDefault, Scope: "scope-one"}, ResolvedModel: "private-model", Version: "opaque-version"}}
	f.s.For = func(person string) (control.API, bool) { return stub, person == "ada" }
	token, err := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayLocal, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	path := ModelDefaultsPath + "?scope=scope-one"
	if w := f.request(path, "GET", "Bearer", "", "", f.s.local); w.Code != http.StatusUnauthorized || len(stub.reads) != 0 {
		t.Fatal("unauthenticated read reached the preference API")
	}
	if w := f.request(path, "GET", "Bearer", token, "", f.s.local); w.Code != http.StatusOK || len(stub.reads) != 1 || len(stub.changes) != 0 || !strings.Contains(w.Body.String(), "opaque-version") {
		t.Fatalf("GET did not return exact read-only data: %d %s", w.Code, w.Body.String())
	}
	model := "model-next"
	change := control.ModelPreferenceChange{Target: stub.view.Target, Model: &model, Version: "expected-version", Key: "repeat-safe-key"}
	data, _ := json.Marshal(change)
	for _, origin := range []string{"", "https://foreign.example"} {
		r := httptest.NewRequest("POST", f.s.local.base.String()+ModelDefaultsPath, strings.NewReader(string(data)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		f.s.handler(f.s.local).ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || len(stub.changes) != 0 {
			t.Fatal("missing/foreign origin reached model mutation")
		}
	}
	w := f.request(ModelDefaultsPath, "POST", "Bearer", token, string(data), f.s.local)
	if w.Code != http.StatusOK || len(stub.changes) != 1 || !reflect.DeepEqual(stub.changes[0], change) || !strings.Contains(w.Body.String(), "opaque-version") {
		t.Fatalf("POST changed expected version, omitted field or receipt: %d %+v", w.Code, stub.changes)
	}
	for _, body := range []string{`{}`, string(data) + `{}`, strings.TrimSuffix(string(data), "}") + `,"provider":"other"}`, `{"target":{"kind":"thread","thread":1}}`} {
		if w := f.request(ModelDefaultsPath, "POST", "Bearer", token, body, f.s.local); w.Code != http.StatusBadRequest || len(stub.changes) != 1 {
			t.Fatalf("accepted ambiguous/foreign payload: %d %s", w.Code, body)
		}
	}
	f.s.For = func(string) (control.API, bool) { return nil, false }
	if w := f.request(ModelDefaultsPath, "POST", "Bearer", token, string(data), f.s.local); w.Code != http.StatusUnauthorized || len(stub.changes) != 1 {
		t.Fatal("revoked browser session reached a mutation")
	}
}

func TestModelDefaultsHTTPRefusesUnknownAndHidesPartialResults(t *testing.T) {
	f := newMemberBrowserFixture(t)
	base, _ := f.s.For("ada")
	stub := &dashboardModelFixture{API: base, view: control.ModelPreferenceView{ResolvedModel: "private-model"}}
	f.s.For = func(string) (control.API, bool) { return stub, true }
	token, err := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayLocal, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		err  error
		code int
	}{
		{control.ErrForbidden, 403}, {control.ErrNotSupported, 501}, {control.ErrModelPreferenceConflict, 409},
		{control.ErrModelSelectionUnknown, 503}, {control.ErrModelSelectionUnsupported, 422}, {errors.New("private database detail"), 500},
	} {
		stub.err = tc.err
		w := f.request(ModelDefaultsPath+"?scope=scope-one", "GET", "Bearer", token, "", f.s.local)
		if w.Code != tc.code || strings.Contains(w.Body.String(), "private") {
			t.Fatalf("refusal leaked a partial result or changed status: %d %s", w.Code, w.Body.String())
		}
	}
	// An older optional API remains unsupported; never emulate with Send.
	f.s.For = func(string) (control.API, bool) { return struct{ control.API }{base}, true }
	if w := f.request(ModelDefaultsPath+"?scope=scope-one", "GET", "Bearer", token, "", f.s.local); w.Code != 501 {
		t.Fatalf("older server was not unsupported: %d", w.Code)
	}
}

func TestModelDefaultsHTTPRequiresFreshWebProof(t *testing.T) {
	f := newMemberBrowserFixture(t)
	base, _ := f.s.For("ada")
	stub := &dashboardModelFixture{API: base}
	f.s.For = func(string) (control.API, bool) { return stub, true }
	token, err := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayWeb, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(OperateSignInWithin)
	body := `{"target":{"kind":"ordinary-default","scope":"scope-one"},"model":"fixture","version":"expected","key":"fixture"}`
	if w := f.request(ModelDefaultsPath, "POST", "Bearer", token, body, f.s.web); w.Code != http.StatusPreconditionRequired || len(stub.changes) != 0 {
		t.Fatalf("expired proof reached model update: %d", w.Code)
	}
	if w := f.request(ModelDefaultsPath+"?scope=scope-one", "GET", "Bearer", token, "", f.s.web); w.Code != http.StatusOK || len(stub.reads) != 1 {
		t.Fatalf("read unexpectedly required mutation proof: %d", w.Code)
	}
}

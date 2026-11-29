package dashboardsetup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/store"
)

const source = `{"owner":"ada","people":[{"name":"ada","ids":["chat:owner-fixture","other:owner-fixture"]},{"name":"grace","ids":["chat:guest-fixture"]}],"trigger":"!go","idle":"30m","scopes":[{"key":"scope-fixture","client":"chat","people":["grace"],"enabled":true}],"drivers":{"chat":{"credential":"fixture-private-value"}}}`

var owner = control.Caller{Principal: "ada", From: "chat:owner-fixture", May: control.OpSetup}

func setupFixture(t *testing.T) (*Service, *[]byte, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	data := []byte(source)
	if _, err := instance.ParseConfig(data); err != nil {
		t.Fatalf("invalid isolated fixture: %v", err)
	}
	s := &Service{Store: st, Read: func() ([]byte, error) { return bytes.Clone(data), nil }}
	return s, &data, root
}
func op(t *testing.T, s *Service, action string, p control.DashboardSetupStatus) control.DashboardSetupStatus {
	t.Helper()
	out, err := s.Handle(context.Background(), owner, control.DashboardSetupRequest{Action: action, Key: "fixture-request", Reference: p.Reference, Version: p.Version})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSetupLifecyclePersistsAndRequiresAnObservedListener(t *testing.T) {
	s, data, root := setupFixture(t)
	ctx := context.Background()
	before := bytes.Clone(*data)
	help := op(t, s, "help", control.DashboardSetupStatus{})
	if help.State != "instructions_shown" || help.Ready || !bytes.Equal(*data, before) {
		t.Fatal("help changed settings or claimed readiness")
	}
	var n int
	s.Store.DB.QueryRow(`SELECT count(*) FROM dashboard_setups`).Scan(&n)
	if n != 0 {
		t.Fatal("help stored an intent")
	}
	p := op(t, s, "plan", control.DashboardSetupStatus{})
	if p.State != "requested" || p.Applied || p.Ready || p.Reference == "" || p.Version == "" {
		t.Fatal("plan confused requested/applied/ready")
	}
	edited, err := s.Handle(ctx, owner, control.DashboardSetupRequest{Action: "plan", Key: "fixture-request", Listen: "127.0.0.1:9000"})
	if err != nil || edited.Reference != p.Reference || edited.Version != p.Version {
		t.Fatal("edited redelivery replaced the first intent")
	}
	applied := op(t, s, "apply", p)
	if applied.State != "restart_required" || !applied.Applied || applied.Ready || !applied.RestartRequired {
		t.Fatal("apply claimed ready before restart")
	}
	if !bytes.Equal(*data, before) {
		t.Fatal("source config overwritten")
	}
	effective, err := Effective(ctx, s.Store, *data)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := instance.ParseConfig(effective)
	if err != nil || cfg.Dashboard == nil || cfg.Dashboard.Local.Listen != DefaultListen || !bytes.Contains(effective, []byte(`"credential":"fixture-private-value"`)) {
		t.Fatal("applied setting or unrelated configuration lost")
	}
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	s.Store = reopened
	// A restarted fake daemon has the projected config, but a busy or wrong
	// listener still does not establish readiness.
	for _, mode := range []string{"busy", "wrong", "running"} {
		s.Ready = func(listen string) bool { return mode == "running" && listen == cfg.Dashboard.Local.Listen }
		status := op(t, s, "resume", p)
		if status.Ready != (mode == "running") || status.RestartRequired == (mode == "running") {
			t.Fatalf("false readiness in mode %s", mode)
		}
	}
	latest := op(t, s, "status", control.DashboardSetupStatus{})
	if latest.Reference != p.Reference {
		t.Fatal("lost authenticated latest intent after restart")
	}
	cancelled := op(t, s, "cancel", p)
	if cancelled.State != "cancelled" || cancelled.Ready {
		t.Fatal("cancelled continuation remained ready")
	}
	if _, err := s.Handle(ctx, owner, control.DashboardSetupRequest{Action: "apply", Reference: p.Reference, Version: p.Version}); !errors.Is(err, instance.ErrLocalSetupConflict) {
		t.Fatal("old apply revived cancellation")
	}
	retained, err := Effective(ctx, s.Store, *data)
	if err != nil || !bytes.Equal(retained, effective) {
		t.Fatal("cancel silently undid already applied settings")
	}
}

func TestSetupAllActionsRequireCurrentOwnerAndNonBearerIdentity(t *testing.T) {
	s, data, _ := setupFixture(t)
	ctx := context.Background()
	p := op(t, s, "plan", control.DashboardSetupStatus{})
	for _, action := range []string{"help", "plan", "apply", "status", "resume", "cancel"} {
		for _, actor := range []control.Caller{{Principal: "grace", From: "chat:guest-fixture", May: control.OpSetup}, {Principal: "ada", From: "chat:owner-fixture"}} {
			_, err := s.Handle(ctx, actor, control.DashboardSetupRequest{Action: action, Key: "denied", Reference: p.Reference, Version: p.Version})
			if !errors.Is(err, control.ErrForbidden) {
				t.Fatalf("%s bypassed common permissions", action)
			}
		}
	}
	_, err := s.Handle(ctx, control.Caller{Principal: "ada", From: "other:owner-fixture", May: control.OpSetup}, control.DashboardSetupRequest{Action: "status", Reference: p.Reference})
	if !errors.Is(err, control.ErrForbidden) {
		t.Fatal("reference became transferable surface permission")
	}
	// An authenticated local owner can return from the config-file/CLI route.
	if _, err := s.Handle(ctx, control.Caller{Principal: "ada", May: control.OpSetup}, control.DashboardSetupRequest{Action: "status", Reference: p.Reference}); err != nil {
		t.Fatal(err)
	}
	other, _, _ := setupFixture(t)
	if _, err := other.Handle(ctx, owner, control.DashboardSetupRequest{Action: "status", Reference: p.Reference}); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("reference crossed instance boundary")
	}
	*data = bytes.Replace(*data, []byte(`"owner":"ada"`), []byte(`"owner":"grace"`), 1)
	for _, action := range []string{"help", "plan", "apply", "status", "resume", "cancel"} {
		if _, err := s.Handle(ctx, owner, control.DashboardSetupRequest{Action: action, Key: "old-owner", Reference: p.Reference, Version: p.Version}); !errors.Is(err, control.ErrForbidden) {
			t.Fatalf("old owner retained %s", action)
		}
	}
}

func TestSetupStaleConflictAndRacingEditorPreserveConfiguration(t *testing.T) {
	for _, raceAt := range []int{0, 2, 3} {
		s, data, _ := setupFixture(t)
		p := op(t, s, "plan", control.DashboardSetupStatus{})
		ctx := context.Background()
		changed := bytes.Replace(*data, []byte(`"trigger":"!go"`), []byte(`"trigger":"!changed"`), 1)
		if raceAt == 0 {
			*data = changed
		} else {
			reads := 0
			s.Read = func() ([]byte, error) {
				reads++
				if reads == raceAt {
					*data = changed
				}
				return bytes.Clone(*data), nil
			}
		}
		status, err := s.Handle(ctx, owner, control.DashboardSetupRequest{Action: "apply", Reference: p.Reference, Version: p.Version})
		if raceAt < 3 && !errors.Is(err, instance.ErrLocalSetupConflict) {
			t.Fatal("stale apply accepted")
		}
		if raceAt == 3 && (err != nil || status.State != "conflict" || status.Ready) {
			t.Fatal("post-commit editor was misreported ready")
		}
		effective, err := Effective(ctx, s.Store, *data)
		if err != nil || !bytes.Equal(effective, changed) || !bytes.Equal(*data, changed) {
			t.Fatal("racing/unrelated settings overwritten")
		}
	}
}

func TestSetupConfigFallbackAndSecretFreePendingState(t *testing.T) {
	s, data, _ := setupFixture(t)
	ctx := context.Background()
	p, err := s.Handle(ctx, owner, control.DashboardSetupRequest{Action: "plan", Key: "fixture-interaction-like-key"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := instance.PlanLocalDashboard(*data, DefaultListen)
	if err != nil {
		t.Fatal(err)
	}
	*data, err = instance.RenderLocalDashboard(*data, plan)
	if err != nil {
		t.Fatal(err)
	}
	s.Ready = func(listen string) bool { return listen == DefaultListen }
	status := op(t, s, "resume", p)
	if !status.Ready || !status.Applied {
		t.Fatal("manual config fallback did not resume the same intent")
	}
	var stored string
	err = s.Store.DB.QueryRow(`SELECT reference||instance||requester||identity||request_key||base_version||version||listen FROM dashboard_setups`).Scan(&stored)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"fixture-private-value", "fixture-interaction-like-key", "signin", "#t="} {
		if strings.Contains(stored, secret) {
			t.Fatal("pending state stored private source or bearer material")
		}
	}
	s.Read = func() ([]byte, error) { return nil, errors.New("fixture-private-value") }
	if _, err := s.Handle(ctx, owner, control.DashboardSetupRequest{Action: "status", Reference: p.Reference}); err == nil || strings.Contains(err.Error(), "fixture-private-value") {
		t.Fatal("source failure leaked a private error or claimed readiness")
	}
}

func TestSetupSeparatePlansNeverReplaceAnApprovedPort(t *testing.T) {
	s, _, _ := setupFixture(t)
	ctx := context.Background()
	a, err := s.Handle(ctx, owner, control.DashboardSetupRequest{Action: "plan", Key: "first", Listen: DefaultListen})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Handle(ctx, owner, control.DashboardSetupRequest{Action: "plan", Key: "second", Listen: "127.0.0.1:9000"})
	if err != nil {
		t.Fatal(err)
	}
	op(t, s, "apply", b)
	if _, err := s.Handle(ctx, owner, control.DashboardSetupRequest{Action: "apply", Reference: a.Reference, Version: a.Version}); err == nil {
		t.Fatal("delayed plan replaced an approved port")
	}
	// The transaction also protects an independent service/caller of the store.
	if err := s.Store.SetDashboardSetup(ctx, a.Reference, a.Version, false); err == nil {
		t.Fatal("store compare/write replaced an approved port")
	}
}

func TestSetupWebOnlyEmptyListenPreservesWebAndAllowsRepeatedApply(t *testing.T) {
	s, data, _ := setupFixture(t)
	*data = []byte(strings.TrimSuffix(source, "}") + `,"dashboard":{"listen":"", "web":{"listen":"127.0.0.1:9443","url":"https://dashboard.example","proxy":"127.0.0.1"}}}`)
	p := op(t, s, "plan", control.DashboardSetupStatus{})
	op(t, s, "apply", p)
	effective, err := Effective(context.Background(), s.Store, *data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := instance.PlanLocalDashboard(effective, DefaultListen); err != nil {
		t.Fatal("applied overlay has ambiguous dashboard.listen")
	}
	op(t, s, "apply", p)
	if !bytes.Contains(effective, []byte(`"web":{"listen":"127.0.0.1:9443","url":"https://dashboard.example","proxy":"127.0.0.1"}`)) {
		t.Fatal("web configuration changed")
	}
}

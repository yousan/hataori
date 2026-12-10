package dashboardplan

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/instance"
)

// All inputs are normalized policy/storage fixtures, not service/agent output.
const source = `{"owner":"private-owner","trigger":"!go","idle":"30m","scopes":[{"key":"c1","client":"chat","enabled":true,"model":"m","effort":"high","posters":["hook-1"]}],"drivers":{"chat":{"credential":"source-secret-sentinel"}}}`

type fixture struct {
	t       *testing.T
	dir     string
	r       *Repository
	b       Binding
	id      string
	now     time.Time
	expires time.Time
	plan    instance.RemoteDashboardPlan
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), b: Binding{strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)}, id: strings.Repeat("a", 32), now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	f.expires = f.now.Add(time.Hour)
	if err := os.Chmod(f.dir, 0700); err != nil {
		t.Fatal(err)
	}
	f.plan = f.choice("https://dashboard.example")
	var err error
	f.r, err = Create(f.dir, f.b.Instance)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.r.Close() })
	return f
}

func (f *fixture) open() {
	f.t.Helper()
	r, err := Open(f.dir, f.b.Instance)
	if err != nil {
		f.t.Fatal(err)
	}
	f.r = r
}
func (f *fixture) reopen() {
	f.t.Helper()
	if err := f.r.Close(); err != nil {
		f.t.Fatal(err)
	}
	f.open()
}
func (f *fixture) choice(url string) instance.RemoteDashboardPlan {
	f.t.Helper()
	p, err := instance.PlanRemoteDashboard([]byte(source), instance.RemoteDashboardChoice{Route: instance.RemoteRouteHTTPS, Device: instance.RemoteDevicePhone, URL: url})
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}
func (f *fixture) save() Request {
	f.t.Helper()
	p, err := f.r.Save(f.b, f.id, 0, []byte(source), f.plan, f.expires, f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}
func (f *fixture) bytes() []byte {
	f.t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dir, journalName))
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

func TestRepositoryReopenAndIdempotency(t *testing.T) {
	f := newFixture(t)
	p := f.save()
	before := f.bytes()
	if again := f.save(); again != p || !bytes.Equal(before, f.bytes()) {
		t.Fatal("creation retry rewrote request")
	}
	f.reopen()
	got, err := f.r.Load(f.b, f.id, p.Revision, []byte(source), f.now)
	if err != nil || got != p || got.Plan != f.plan || got.State != Unverified {
		t.Fatalf("reopen: %+v %v", got, err)
	}
	again, err := f.r.Save(f.b, f.id, p.Revision, []byte(source), f.plan, f.expires, f.now)
	if err != nil || again != p || !bytes.Equal(before, f.bytes()) {
		t.Fatal("identical save changed revision", err)
	}
	for _, secret := range []string{"source-secret-sentinel", "private-owner", "credential", "drivers", "signin", "bearer"} {
		if bytes.Contains(before, []byte(secret)) {
			t.Fatal("source or credential retained")
		}
	}
	entries, err := os.ReadDir(f.dir)
	if err != nil || len(entries) != 2 {
		t.Fatal("unexpected files", entries, err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("storage not private", err)
		}
	}
}

func TestRepositoryBindingAndConfigurationGuards(t *testing.T) {
	f := newFixture(t)
	p := f.save()
	before := f.bytes()
	for _, field := range []string{"instance", "scope", "requester"} {
		t.Run(field, func(t *testing.T) {
			b := f.b
			switch field {
			case "instance":
				b.Instance = strings.Repeat("4", 64)
			case "scope":
				b.Scope = strings.Repeat("4", 64)
			case "requester":
				b.Requester = strings.Repeat("4", 64)
			}
			if _, err := f.r.Load(b, f.id, p.Revision, []byte(source), f.now); !errors.Is(err, ErrBinding) {
				t.Fatal("load accepted wrong binding", err)
			}
			if _, err := f.r.Cancel(b, f.id, p.Revision, f.now); !errors.Is(err, ErrBinding) {
				t.Fatal("cancel accepted wrong binding", err)
			}
			if _, err := f.r.Save(b, f.id, p.Revision, []byte(source), f.choice("https://other.example"), f.expires, f.now); !errors.Is(err, ErrBinding) {
				t.Fatal("save accepted wrong binding", err)
			}
		})
	}
	changed := []byte(source + "\n")
	fresh, err := instance.PlanRemoteDashboard(changed, f.plan.Choice)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Load(f.b, f.id, p.Revision, changed, f.now); !errors.Is(err, ErrConflict) {
		t.Fatal("resumed stale config", err)
	}
	if _, err := f.r.Save(f.b, f.id, p.Revision, changed, fresh, f.expires, f.now); !errors.Is(err, ErrConflict) {
		t.Fatal("rebound old request to new config", err)
	}
	if !bytes.Equal(before, f.bytes()) {
		t.Fatal("refused request changed storage")
	}
	f.r.Close()
	if r, err := Open(f.dir, strings.Repeat("4", 64)); !errors.Is(err, ErrBinding) {
		if r != nil {
			r.Close()
		}
		t.Fatal("reopened as another instance", err)
	}
	if !bytes.Equal(before, f.bytes()) {
		t.Fatal("wrong instance rewrote journal")
	}
	f.open()
}

func TestRepositoryRevisionGuards(t *testing.T) {
	f := newFixture(t)
	p := f.save()
	next := f.choice("https://other.example")
	updated, err := f.r.Save(f.b, f.id, p.Revision, []byte(source), next, f.expires, f.now)
	if err != nil || updated.Revision != 2 || updated.Plan != next {
		t.Fatal(updated, err)
	}
	before := f.bytes()
	// An exact retry of the accepted update must not create another revision.
	retry, err := f.r.Save(f.b, f.id, p.Revision, []byte(source), next, f.expires, f.now)
	if err != nil || retry != updated || !bytes.Equal(before, f.bytes()) {
		t.Fatal("identical update retry was not idempotent", retry, err)
	}
	for _, revision := range []uint64{0, 1, 3} {
		if _, err := f.r.Save(f.b, f.id, revision, []byte(source), f.plan, f.expires, f.now); !errors.Is(err, ErrConflict) {
			t.Fatalf("stale save %d: %v", revision, err)
		}
	}
	if _, err := f.r.Load(f.b, f.id, p.Revision, []byte(source), f.now); !errors.Is(err, ErrConflict) {
		t.Fatal("stale resume", err)
	}
	if _, err := f.r.Cancel(f.b, f.id, p.Revision, f.now); !errors.Is(err, ErrConflict) {
		t.Fatal("stale cancel", err)
	}
	if _, err := f.r.Save(f.b, f.id, updated.Revision, []byte(source), next, f.expires.Add(time.Hour), f.now); !errors.Is(err, ErrConflict) {
		t.Fatal("extended request lifetime", err)
	}
	if !bytes.Equal(before, f.bytes()) {
		t.Fatal("stale operation mutated request")
	}
	f.reopen()
	got, err := f.r.Load(f.b, f.id, updated.Revision, []byte(source), f.now)
	if err != nil || got != updated {
		t.Fatal(got, err)
	}
}

func TestRepositoryTerminalStatusSurvivesRestartAndClockRollback(t *testing.T) {
	for _, state := range []string{Cancelled, Expired} {
		t.Run(state, func(t *testing.T) {
			f := newFixture(t)
			p := f.save()
			var got Request
			var err error
			if state == Cancelled {
				var status Status
				status, err = f.r.Cancel(f.b, f.id, p.Revision, f.now)
				if err == nil {
					got, err = f.r.Load(f.b, f.id, status.Revision, []byte(source), f.now)
				}
			} else {
				got, err = f.r.Load(f.b, f.id, p.Revision, []byte(source), f.expires)
			}
			if err != nil || got.State != state || got.Revision != 2 || got.Plan != p.Plan {
				t.Fatal(got, err)
			}
			f.reopen()
			again, err := f.r.Load(f.b, f.id, got.Revision, []byte(source), f.now)
			if err != nil || again != got {
				t.Fatal("terminal state lost", again, err)
			}
			if _, err := f.r.Save(f.b, f.id, got.Revision, []byte(source), f.plan, f.expires, f.now); !errors.Is(err, ErrInactive) {
				t.Fatal("revived terminal request", err)
			}
			cancelled, err := f.r.Cancel(f.b, f.id, got.Revision, f.now)
			if err != nil || cancelled != statusOf(got) {
				t.Fatal("terminal cancel not idempotent", cancelled, err)
			}
		})
	}
}

func TestRepositoryConcurrentUpdatesHaveOneWinner(t *testing.T) {
	f := newFixture(t)
	p := f.save()
	if other, err := Open(f.dir, f.b.Instance); !errors.Is(err, ErrLocked) {
		if other != nil {
			other.Close()
		}
		t.Fatal("second writer admitted", err)
	}
	const n = 8
	plans := make([]instance.RemoteDashboardPlan, n)
	for i := range plans {
		plans[i] = f.choice(fmt.Sprintf("https://route-%d.example", i))
	}
	start := make(chan struct{})
	results := make(chan error, n)
	var wg sync.WaitGroup
	for _, plan := range plans {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := f.r.Save(f.b, f.id, p.Revision, []byte(source), plan, f.expires, f.now)
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		} else if !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	if winners != 1 {
		t.Fatalf("got %d writers at one revision", winners)
	}
	f.reopen()
	got, err := f.r.Load(f.b, f.id, 2, []byte(source), f.now)
	if err != nil || got.Revision != 2 {
		t.Fatal(got, err)
	}
}

func TestRepositoryRejectsSecretOrUnverifiedIntentChanges(t *testing.T) {
	f := newFixture(t)
	before := f.bytes()
	for _, edit := range []func(*instance.RemoteDashboardPlan){
		func(p *instance.RemoteDashboardPlan) { p.Choice.URL = "https://dashboard.example/signin?token=secret" },
		func(p *instance.RemoteDashboardPlan) { p.Choice.URL = "https://user:secret@dashboard.example" },
		func(p *instance.RemoteDashboardPlan) { p.Status = "ready" },
		func(p *instance.RemoteDashboardPlan) { p.NextAction = "approve-access" },
		func(p *instance.RemoteDashboardPlan) { p.Version = strings.Repeat("f", 64) },
	} {
		p := f.plan
		edit(&p)
		if _, err := f.r.Save(f.b, f.id, 0, []byte(source), p, f.expires, f.now); err == nil {
			t.Fatal("invalid intent accepted")
		}
	}
	b := f.b
	b.Requester = "bearer-secret"
	if _, err := f.r.Save(b, f.id, 0, []byte(source), f.plan, f.expires, f.now); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := f.r.Save(f.b, "https://signin.example/token", 0, []byte(source), f.plan, f.expires, f.now); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if !bytes.Equal(before, f.bytes()) {
		t.Fatal("invalid request retained data")
	}
}

func TestRepositoryStatusRecoversLostRepliesWithoutResumingStalePlans(t *testing.T) {
	f := newFixture(t)
	p := f.save()
	next := f.choice("https://changed.example")
	if _, err := f.r.Save(f.b, f.id, p.Revision, []byte(source), next, f.expires, f.now); err != nil {
		t.Fatal(err)
	}
	// Simulate a lost successful update reply: only the old revision is known.
	f.reopen()
	status, err := f.r.Status(f.b, f.id, f.now)
	if err != nil || status.Revision != 2 || status.State != Unverified {
		t.Fatal(status, err)
	}
	if _, err := f.r.Load(f.b, f.id, p.Revision, []byte(source), f.now); !errors.Is(err, ErrConflict) {
		t.Fatal("stale revision resumed", err)
	}
	changedSource := []byte(source + "\n")
	if _, err := f.r.Load(f.b, f.id, status.Revision, changedSource, f.now); !errors.Is(err, ErrConflict) {
		t.Fatal("stale config resumed", err)
	}
	// Cancellation needs authenticated binding/revision, not old config bytes.
	cancelled, err := f.r.Cancel(f.b, f.id, status.Revision, f.now)
	if err != nil || cancelled.State != Cancelled {
		t.Fatal(cancelled, err)
	}
	f.reopen()
	got, err := f.r.Status(f.b, f.id, f.now)
	if err != nil || got != cancelled {
		t.Fatal("lost cancellation reply unrecoverable", got, err)
	}
	wrong := f.b
	wrong.Requester = strings.Repeat("4", 64)
	if _, err := f.r.Status(wrong, f.id, f.now); !errors.Is(err, ErrBinding) {
		t.Fatal("metadata escaped binding", err)
	}
}

func TestRepositoryExpirySurvivesConfigurationChange(t *testing.T) {
	f := newFixture(t)
	p := f.save()
	if _, err := f.r.Load(f.b, f.id, p.Revision, []byte(source+"\n"), f.expires); !errors.Is(err, ErrConflict) {
		t.Fatal("stale plan resumed", err)
	}
	f.reopen()
	status, err := f.r.Status(f.b, f.id, f.now)
	if err != nil || status.State != Expired || status.Revision != 2 {
		t.Fatal("expiry lost after stale-source inspection", status, err)
	}
	other := strings.Repeat("b", 32)
	if _, err := f.r.Save(f.b, other, 0, []byte(source), f.plan, f.expires, f.now); err != nil {
		t.Fatal(err)
	}
	// A status-only caller can expire a different request without source bytes.
	status, err = f.r.Status(f.b, other, f.expires)
	if err != nil || status.State != Expired || status.Revision != 2 {
		t.Fatal(status, err)
	}
}

func TestRepositoryRefusesNewRequestBoundToAnotherInstance(t *testing.T) {
	f := newFixture(t)
	p := f.save()
	before := f.bytes()
	foreign := f.b
	foreign.Instance = strings.Repeat("4", 64)
	// A new ID reaches the instance check before any existing request does.
	if _, err := f.r.Save(foreign, strings.Repeat("b", 32), 0, []byte(source), f.plan, f.expires, f.now); !errors.Is(err, ErrBinding) {
		t.Fatal("saved a request bound to another instance", err)
	}
	if !bytes.Equal(before, f.bytes()) {
		t.Fatal("foreign instance request changed the journal")
	}
	f.reopen()
	got, err := f.r.Load(f.b, f.id, p.Revision, []byte(source), f.now)
	if err != nil || got != p {
		t.Fatal("existing request unreadable after foreign save", got, err)
	}
}

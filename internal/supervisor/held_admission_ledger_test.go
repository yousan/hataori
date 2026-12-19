package supervisor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

// This caller owns one boundary for authority, display, current bytes and ledger
// access. These are synthetic trusted facts, not real human/display evidence.
// A fresh result records consumption only: there is deliberately no live release
// callback, and both the disposable file and its held mark must remain intact.
type heldAdmissionLedgerFixture struct {
	mu        sync.Mutex
	inside    bool
	ledger    *heldReleaseLedger
	dir       string
	live      string
	mark      string
	press     heldReleasePress
	authority heldReleaseAuthority
	display   heldReleaseDisplay
	loads     int
	consumes  int
}

func newHeldAdmissionLedgerFixture(t *testing.T) *heldAdmissionLedgerFixture {
	t.Helper()
	l, dir := newHeldReleaseLedger(t)
	r := heldReleaseRequest("first", 1)
	admitHeldRelease(t, l, r)
	live := filepath.Join(t.TempDir(), "file")
	mark := live + ".held"
	for path, content := range map[string]string{live: "shown", mark: "held"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &heldAdmissionLedgerFixture{
		ledger: l, dir: dir, live: live, mark: mark,
		press:     heldReleasePress{"person", true, r},
		authority: heldReleaseAuthority{"person", r.Scope, true, true},
		display:   heldReleaseDisplay{r, true},
	}
}

func (f *heldAdmissionLedgerFixture) callbacks(t *testing.T, press heldReleasePress) heldReleaseAdmission {
	t.Helper()
	var loaded heldFreshnessState
	var observed heldContentObservation
	check := func() {
		t.Helper()
		if !f.inside {
			t.Error("ledger admission callback escaped the shared boundary")
		}
	}
	return heldReleaseAdmission{
		Serialize: func(body func() error) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.inside = true
			defer func() { f.inside = false }()
			return body()
		},
		Load: func(r heldContentRequest) (heldFreshnessState, error) {
			check()
			f.loads++
			if r != press.Request {
				t.Error("load substituted the pressed request")
			}
			var err error
			loaded, err = f.ledger.inspect(context.Background(), r.Path)
			return loaded, err
		},
		Authorize: func(p heldReleasePress) (heldReleaseAuthority, error) {
			check()
			if p != press {
				t.Error("authorization substituted the press")
			}
			return f.authority, nil
		},
		Display: func(r heldContentRequest) (heldReleaseDisplay, error) {
			check()
			if r != press.Request {
				t.Error("display substituted the pressed request")
			}
			return f.display, nil
		},
		Observe: func(r heldContentRequest) (heldContentObservation, error) {
			check()
			if r != press.Request {
				t.Error("observation substituted the pressed request")
			}
			raw, err := os.ReadFile(f.live)
			if err != nil {
				return heldContentObservation{}, err
			}
			observed = heldContentObservation{r.Scope, r.Path, versionOf(string(raw))}
			return observed, nil
		},
		Consume: func(next heldFreshnessState) error {
			check()
			f.consumes++
			want, freshness := reduceHeldFreshness(loaded, press.Request, observed)
			if freshness != heldContentFresh || !reflect.DeepEqual(next, want) {
				t.Error("consume did not receive the exact next loaded history")
				return errors.New("invalid next history")
			}
			result, err := f.ledger.consume(context.Background(), press.Request, observed)
			if err != nil {
				return err
			}
			if result != heldContentFresh {
				return errors.New("ledger did not commit fresh consumption")
			}
			return nil
		},
	}
}

func (f *heldAdmissionLedgerFixture) admit(t *testing.T, press heldReleasePress) (heldFreshnessResult, error) {
	t.Helper()
	return admitHeldReleaseRequest(press, f.callbacks(t, press))
}

func (f *heldAdmissionLedgerFixture) reopen(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.ledger.state.Close(); err != nil {
		t.Fatal(err)
	}
	f.ledger = reopenHeldReleaseLedger(t, f.dir)
}

func (f *heldAdmissionLedgerFixture) history(t *testing.T, current heldContentRequest, consumed ...heldContentRequest) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	got, err := f.ledger.inspect(context.Background(), current.Path)
	want := heldFreshnessState{Current: current, Consumed: consumed}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("retained history = %+v, %v; want %+v", got, err, want)
	}
}

func (f *heldAdmissionLedgerFixture) unchangedLive(t *testing.T, content string) {
	t.Helper()
	for path, want := range map[string]string{f.live: content, f.mark: "held"} {
		raw, err := os.ReadFile(path)
		if err != nil || string(raw) != want {
			t.Fatalf("consumption changed live content or its held mark: %q, %v", raw, err)
		}
	}
}

// Snapshot every journal and witness, including unexpected retained files. Error
// paths must preserve all of them, not merely leave an inspectable current tuple.
func heldAdmissionLedgerFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]string, len(entries))
	for _, entry := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[entry.Name()] = string(raw)
	}
	return out
}

func TestHeldAdmissionLedgerReopenReplay(t *testing.T) {
	f := newHeldAdmissionLedgerFixture(t)
	r := f.press.Request
	if got, err := f.admit(t, f.press); err != nil || got != heldContentFresh || f.consumes != 1 {
		t.Fatalf("first admission = %s, %v; consumes %d", got, err, f.consumes)
	}
	f.reopen(t)
	f.history(t, r, r)
	before := heldAdmissionLedgerFiles(t, f.dir)
	if got, err := f.admit(t, f.press); err != nil || got != heldContentReplay || f.consumes != 1 {
		t.Fatalf("reopened press = %s, %v; consumes %d", got, err, f.consumes)
	}
	if after := heldAdmissionLedgerFiles(t, f.dir); !reflect.DeepEqual(after, before) {
		t.Fatal("replay appended or rewrote retained history")
	}
	f.unchangedLive(t, "shown")
}

func TestHeldAdmissionLedgerConcurrentPresses(t *testing.T) {
	f := newHeldAdmissionLedgerFixture(t)
	type outcome struct {
		result heldFreshnessResult
		err    error
	}
	out := make(chan outcome, 2)
	entered := make(chan struct{}, 2)
	f.mu.Lock()
	for range 2 {
		c := f.callbacks(t, f.press)
		serialize := c.Serialize
		c.Serialize = func(body func() error) error {
			entered <- struct{}{}
			return serialize(body)
		}
		go func() {
			result, err := admitHeldReleaseRequest(f.press, c)
			out <- outcome{result, err}
		}()
	}
	<-entered
	<-entered
	f.mu.Unlock()
	results := make(map[heldFreshnessResult]int)
	for range 2 {
		got := <-out
		if got.err != nil {
			t.Fatal(got.err)
		}
		results[got.result]++
	}
	if results[heldContentFresh] != 1 || results[heldContentReplay] != 1 || f.consumes != 1 {
		t.Fatalf("competing admissions = %v; consumes %d", results, f.consumes)
	}
	f.reopen(t)
	f.history(t, f.press.Request, f.press.Request)
	f.unchangedLive(t, "shown")
}

func TestHeldAdmissionLedgerReplacementRetainsHistory(t *testing.T) {
	for _, consumeOld := range []bool{false, true} {
		name := "superseded unconsumed"
		if consumeOld {
			name = "superseded consumed"
		}
		t.Run(name, func(t *testing.T) {
			f := newHeldAdmissionLedgerFixture(t)
			old := f.press
			var consumed []heldContentRequest
			if consumeOld {
				if got, err := f.admit(t, old); err != nil || got != heldContentFresh {
					t.Fatalf("old admission = %s, %v", got, err)
				}
				consumed = append(consumed, old.Request)
			}
			newPress := old
			newPress.Request.ID = "replacement"
			newPress.Request.Revision++
			// Deliberately identical bytes: a newer identity cannot revive the old.
			f.mu.Lock()
			admitHeldRelease(t, f.ledger, newPress.Request)
			f.display.Request = newPress.Request
			f.mu.Unlock()
			f.reopen(t)
			f.history(t, newPress.Request, consumed...)
			before := heldAdmissionLedgerFiles(t, f.dir)
			calls := f.consumes
			if got, err := f.admit(t, old); err != nil || got == heldContentFresh || f.consumes != calls {
				t.Fatalf("old press after replacement = %s, %v", got, err)
			}
			if after := heldAdmissionLedgerFiles(t, f.dir); !reflect.DeepEqual(after, before) {
				t.Fatal("old press changed replacement history")
			}
			if got, err := f.admit(t, newPress); err != nil || got != heldContentFresh || f.consumes != calls+1 {
				t.Fatalf("replacement admission = %s, %v", got, err)
			}
			consumed = append(consumed, newPress.Request)
			f.reopen(t)
			f.history(t, newPress.Request, consumed...)
			for _, p := range []heldReleasePress{old, newPress} {
				if got, err := f.admit(t, p); err != nil || got == heldContentFresh || f.consumes != calls+1 {
					t.Fatalf("reopened old/replacement press = %s, %v", got, err)
				}
			}
			f.unchangedLive(t, "shown")
		})
	}
}

func TestHeldAdmissionLedgerCurrentFactsShareBoundary(t *testing.T) {
	for _, failure := range []string{"revoked authority", "authority error", "changed bytes"} {
		t.Run(failure, func(t *testing.T) {
			f := newHeldAdmissionLedgerFixture(t)
			before := heldAdmissionLedgerFiles(t, f.dir)
			c := f.callbacks(t, f.press)
			if failure == "authority error" {
				authorize := c.Authorize
				c.Authorize = func(p heldReleasePress) (heldReleaseAuthority, error) {
					a, _ := authorize(p)
					return a, errors.New("current authority unavailable")
				}
			}
			entered := make(chan struct{})
			serialize := c.Serialize
			c.Serialize = func(body func() error) error {
				close(entered)
				return serialize(body)
			}
			f.mu.Lock()
			type outcome struct {
				result heldFreshnessResult
				err    error
			}
			out := make(chan outcome, 1)
			go func() {
				r, err := admitHeldReleaseRequest(f.press, c)
				out <- outcome{r, err}
			}()
			<-entered
			content := "shown"
			if failure == "revoked authority" {
				f.authority.MayRelease = false
			} else if failure == "changed bytes" {
				content = "changed while waiting"
				if err := os.WriteFile(f.live, []byte(content), 0o600); err != nil {
					f.mu.Unlock()
					t.Fatal(err)
				}
			}
			f.mu.Unlock()
			got := <-out
			want := heldContentRefused
			if failure == "changed bytes" {
				want = heldContentStale
			}
			if got.result != want || (got.err != nil) != (failure == "authority error") || f.consumes != 0 {
				t.Fatalf("changed current fact = %s, %v; consumes %d", got.result, got.err, f.consumes)
			}
			f.reopen(t)
			f.history(t, f.press.Request)
			if after := heldAdmissionLedgerFiles(t, f.dir); !reflect.DeepEqual(after, before) {
				t.Fatal("failed current authority/content changed history")
			}
			f.unchangedLive(t, content)
		})
	}
}

func TestHeldAdmissionLedgerPersistenceFailureNeverFresh(t *testing.T) {
	for _, failure := range []string{"before-append", "record-partial", "file sync", "directory sync", "witness-partial", "verified"} {
		t.Run(failure, func(t *testing.T) {
			f := newHeldAdmissionLedgerFixture(t)
			old := f.press.Request
			if got, err := f.admit(t, f.press); err != nil || got != heldContentFresh {
				t.Fatalf("prior consumption = %s, %v", got, err)
			}
			f.mu.Lock()
			f.press.Request.ID = "second"
			f.press.Request.Revision++
			admitHeldRelease(t, f.ledger, f.press.Request)
			f.display.Request = f.press.Request
			f.mu.Unlock()
			before := heldAdmissionLedgerFiles(t, f.dir)
			f.ledger.hook = func(at string) error {
				if at == failure {
					return errors.New("injected consume interruption")
				}
				if at == "before-append" && (failure == "file sync" || failure == "directory sync") {
					f.ledger.syncFn = func(file *os.File) error {
						st, err := file.Stat()
						if err != nil {
							return err
						}
						if st.IsDir() == (failure == "directory sync") {
							return errors.New("injected consume sync failure")
						}
						return file.Sync()
					}
				}
				return nil
			}
			if got, err := f.admit(t, f.press); got != heldContentRefused || err == nil || f.consumes != 2 || f.loads != 2 {
				t.Fatalf("failed persistence = %s, %v; loads %d, consumes %d", got, err, f.loads, f.consumes)
			}
			afterFailure := heldAdmissionLedgerFiles(t, f.dir)
			for name, raw := range before {
				after, ok := afterFailure[name]
				if !ok || len(after) < len(raw) || after[:len(raw)] != raw {
					t.Fatal("failed consumption lost prior journal or witness bytes")
				}
			}
			f.reopen(t)
			if failure == "before-append" {
				// The callback was attempted exactly once. Do not retry a press
				// merely because the caller received an unsuccessful outcome.
				f.history(t, f.press.Request, old)
			} else {
				got, err := f.admit(t, f.press)
				torn := failure == "record-partial" || failure == "witness-partial"
				if torn && (got != heldContentRefused || err == nil) || !torn && (got != heldContentReplay || err != nil) || f.consumes != 2 {
					t.Fatalf("reopened uncertain consumption = %s, %v; consumes %d", got, err, f.consumes)
				}
				if !torn {
					f.history(t, f.press.Request, old, f.press.Request)
				} else if err := f.ledger.initialize(context.Background()); err == nil {
					t.Fatal("initialized over torn consumption history")
				}
			}
			// Reconciliation may add a missing witness for a complete frame;
			// it must never change any byte already retained after the failure.
			afterReopen := heldAdmissionLedgerFiles(t, f.dir)
			for name, raw := range afterFailure {
				if afterReopen[name] != raw {
					t.Fatal("reopening changed retained uncertain history")
				}
			}
			f.unchangedLive(t, "shown")
		})
	}
}

func TestHeldAdmissionLedgerMissingOrCorruptHistoryRefuses(t *testing.T) {
	for _, damage := range []string{"missing", "partial record", "checksum", "consumed tail removed"} {
		t.Run(damage, func(t *testing.T) {
			f := newHeldAdmissionLedgerFixture(t)
			path := filepath.Join(f.dir, heldReleaseHistoryName)
			unconsumed := heldAdmissionLedgerFiles(t, f.dir)[heldReleaseHistoryName]
			if got, err := f.admit(t, f.press); got != heldContentFresh || err != nil {
				t.Fatalf("initial consumption = %s, %v", got, err)
			}
			raw := heldAdmissionLedgerFiles(t, f.dir)[heldReleaseHistoryName]
			var saved string
			var err error
			switch damage {
			case "missing":
				saved = filepath.Join(t.TempDir(), "retained-journal")
				err = os.Rename(path, saved)
			case "partial record":
				err = os.WriteFile(path, []byte(raw[:len(raw)-1]), 0o600)
			case "checksum":
				bad := []byte(raw)
				bad[len(bad)/2] ^= 1
				err = os.WriteFile(path, bad, 0o600)
			case "consumed tail removed":
				err = os.WriteFile(path, []byte(unconsumed), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := heldAdmissionLedgerFiles(t, f.dir)
			f.reopen(t)
			if got, err := f.admit(t, f.press); got != heldContentRefused || err == nil || f.consumes != 1 {
				t.Fatalf("damaged history admission = %s, %v; consumes %d", got, err, f.consumes)
			}
			if err := f.ledger.initialize(context.Background()); err == nil {
				t.Fatal("initialized over missing/corrupt existing history")
			}
			if after := heldAdmissionLedgerFiles(t, f.dir); !reflect.DeepEqual(after, before) {
				t.Fatal("refusal or initialization changed existing history")
			}
			if saved != "" {
				retained, err := os.ReadFile(saved)
				if err != nil || string(retained) != raw {
					t.Fatal("missing journal's retained original changed")
				}
			}
			f.unchangedLive(t, "shown")
		})
	}
}

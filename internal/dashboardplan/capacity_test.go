package dashboardplan

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"
)

// At full capacity, requests that are already retained stay usable: they can be
// loaded, updated, cancelled and expired. Only a new ID is refused, and no
// retained request, terminal ones included, leaves the journal.
func TestRepositoryCapacityKeepsExistingRequestsUsable(t *testing.T) {
	f := newFixture(t)
	a := f.save()
	expiring := strings.Repeat("b", 32)
	soon := f.now.Add(time.Minute)
	b, err := f.r.Save(f.b, expiring, 0, []byte(source), f.plan, soon, f.now)
	if err != nil {
		t.Fatal(err)
	}
	j, err := f.r.disk.read()
	if err != nil {
		t.Fatal(err)
	}
	// Bounded normalized journal fixture; no service/agent output or real data.
	// Two unverified requests plus cancelled history up to exactly maxRequests.
	for n := 0; len(j.Requests) < maxRequests; n++ {
		q := a
		q.ID = fmt.Sprintf("%032x", n)
		q.State = Cancelled
		q.Revision = 2
		j.Requests[q.ID] = q
	}
	if err := f.r.disk.write(j); err != nil {
		t.Fatal(err)
	}
	want := sortedIDs(j.Requests)
	fresh := strings.Repeat("c", 32)

	full := func(step string, now time.Time) {
		t.Helper()
		before := f.bytes()
		if _, err := f.r.Save(f.b, fresh, 0, []byte(source), f.plan, now.Add(time.Hour), now); !errors.Is(err, ErrFull) {
			t.Fatalf("%s: new ID at capacity: %v", step, err)
		}
		if !bytes.Equal(before, f.bytes()) {
			t.Fatalf("%s: refused new ID changed the journal", step)
		}
		f.reopen()
		j, err := f.r.disk.read()
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if got := sortedIDs(j.Requests); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("%s: retained %d IDs after reopen, want all %d", step, len(got), len(want))
		}
	}
	full("filled", f.now)

	loaded, err := f.r.Load(f.b, f.id, a.Revision, []byte(source), f.now)
	if err != nil || loaded != a {
		t.Fatal("load at capacity", loaded, err)
	}
	full("load", f.now)

	updated, err := f.r.Save(f.b, f.id, a.Revision, []byte(source), f.choice("https://other.example"), f.expires, f.now)
	if err != nil || updated.Revision != a.Revision+1 || updated.State != Unverified {
		t.Fatal("update at capacity", updated, err)
	}
	full("update", f.now)

	cancelled, err := f.r.Cancel(f.b, f.id, updated.Revision, f.now)
	if err != nil || cancelled.State != Cancelled || cancelled.Revision != updated.Revision+1 {
		t.Fatal("cancel at capacity", cancelled, err)
	}
	full("cancel", f.now)

	later := soon.Add(time.Minute)
	expired, err := f.r.Status(f.b, expiring, later)
	if err != nil || expired.State != Expired || expired.Revision != b.Revision+1 {
		t.Fatal("expiry at capacity", expired, err)
	}
	full("expire", later)

	for id, state := range map[string]string{f.id: Cancelled, expiring: Expired} {
		if s, err := f.r.Status(f.b, id, later); err != nil || s.State != state {
			t.Fatal("terminal state not retained", id, s, err)
		}
	}
}

func sortedIDs(m map[string]Request) []string {
	ids := make([]string, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

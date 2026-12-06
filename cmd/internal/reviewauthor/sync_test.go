package reviewauthor

import (
	"context"
	"errors"
	"testing"
)

type fakeLabels struct {
	p             Pull
	reads, writes int
	onRead        func(int)
	onWrite       func()
	writeError    error
}

func (f *fakeLabels) Pull(context.Context, string, int) (Pull, error) {
	f.reads++
	if f.onRead != nil {
		f.onRead(f.reads)
	}
	return f.p, nil
}
func (f *fakeLabels) ClaudeLabel(_ context.Context, _ string, _ int, present bool) error {
	f.writes++
	labels := f.p.Labels[:0]
	for _, l := range f.p.Labels {
		if l.Name != ClaudeLabel {
			labels = append(labels, l)
		}
	}
	f.p.Labels = labels
	if present {
		f.p.Labels = append(f.p.Labels, struct {
			Name string `json:"name"`
		}{ClaudeLabel})
	}
	if f.onWrite != nil {
		f.onWrite()
	}
	return f.writeError
}

func syncFixture(t *testing.T) (*Source, *fakeLabels, func() (Receipt, error)) {
	t.Helper()
	p := capturedPull(t)
	s := &Source{Repository: "https://github.com/" + p.Base.Repo.FullName, Agent: "claude-code"}
	f := &fakeLabels{p: p}
	req := Request{p.Base.Repo.FullName, p.Number, p.Head.SHA}
	c := Checkout{req.Repository, p.Head.Ref, p.Head.SHA}
	return s, f, func() (Receipt, error) {
		return Sync(context.Background(), req,
			func(context.Context) (Source, error) { return *s, nil },
			func(context.Context, Source) (Checkout, error) { return c, nil }, f)
	}
}

func TestSyncRetriesPreserveUnrelatedLabelsAndDoNotRepeatWrites(t *testing.T) {
	s, f, sync := syncFixture(t)
	f.p.Labels = append(f.p.Labels, struct {
		Name string `json:"name"`
	}{"unrelated"})
	for i := 0; i < 2; i++ {
		if _, err := sync(); err != nil {
			t.Fatal(err)
		}
	}
	if f.writes != 1 || len(f.p.Labels) != 2 {
		t.Fatalf("writes=%d labels=%+v", f.writes, f.p.Labels)
	}
	s.Agent = "codex"
	for i := 0; i < 2; i++ {
		if _, err := sync(); err != nil {
			t.Fatal(err)
		}
	}
	if f.writes != 2 || len(f.p.Labels) != 1 || f.p.Labels[0].Name != "unrelated" {
		t.Fatal("removed unrelated label or repeated deletion")
	}
}

func TestSyncRejectsChangesBeforeMutation(t *testing.T) {
	for _, what := range []string{"head", "source", "ready"} {
		t.Run(what, func(t *testing.T) {
			s, f, sync := syncFixture(t)
			// Source is read before remote metadata. Change it at the first
			// remote read so the second source snapshot sees it; change remote
			// metadata at the second read to exercise the pre-write observation.
			f.onRead = func(n int) {
				if what == "source" && n == 1 || what != "source" && n == 2 {
					switch what {
					case "head":
						f.p.Head.SHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
					case "source":
						s.Fingerprint[0] = 1
					case "ready":
						f.p.Draft = false
					}
				}
			}
			if r, err := sync(); err == nil || r != (Receipt{}) || f.writes != 0 {
				t.Fatalf("accepted change: %+v %v writes=%d", r, err, f.writes)
			}
		})
	}
}

func TestSyncRejectsChangesAfterMutationAndUnknownWriteOutcome(t *testing.T) {
	for _, what := range []string{"head", "source", "label", "ready", "unknown"} {
		t.Run(what, func(t *testing.T) {
			s, f, sync := syncFixture(t)
			f.onWrite = func() {
				switch what {
				case "head":
					f.p.Head.SHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
				case "source":
					s.Fingerprint[0] = 1
				case "label":
					f.p.Labels = nil
				case "ready":
					f.p.Draft = false
				case "unknown":
					f.writeError = errors.New("private transport detail")
				}
			}
			if r, err := sync(); err == nil || r != (Receipt{}) || f.writes != 1 {
				t.Fatalf("accepted change: %+v %v writes=%d", r, err, f.writes)
			}
			if what == "unknown" {
				f.onWrite = nil
				f.writeError = nil
				if _, err := sync(); err != nil || f.writes != 1 {
					t.Fatal("repeated an already-applied uncertain write")
				}
			}
		})
	}
}

func TestReadyPRCanOnlyBeObservedWithoutMutation(t *testing.T) {
	_, f, sync := syncFixture(t)
	f.p.Draft = false
	if _, err := sync(); err != ErrReady || f.writes != 0 {
		t.Fatal("changed ready PR label")
	}
	f.p.Labels = append(f.p.Labels, struct {
		Name string `json:"name"`
	}{ClaudeLabel})
	if _, err := sync(); err != nil || f.writes != 0 {
		t.Fatal("could not observe matching ready PR")
	}
}

func TestCompetingIdenticalReconciliationNeedsNoDuplicateWrite(t *testing.T) {
	_, f, sync := syncFixture(t)
	f.onRead = func(n int) {
		if n == 2 {
			f.p.Labels = append(f.p.Labels, struct {
				Name string `json:"name"`
			}{ClaudeLabel})
		}
	}
	if _, err := sync(); err != nil || f.writes != 0 {
		t.Fatal("did not accept already-converged label")
	}
}

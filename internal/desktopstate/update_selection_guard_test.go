package desktopstate

import (
	"context"
	"errors"
	"testing"
)

// These fixtures are normalized policy facts, not captured service output.
func selectionGuardFixture(t *testing.T) (UpdateSelectionGuard, UpdateSelectionSnapshot, UpdateSelectionCandidate, *UpdateSelectionSnapshot, *int) {
	t.Helper()
	expected := UpdateSelectionSnapshot{Instance: "instance-a", Revision: "revision-1", Selection: Selection{Intent: Running, Version: "v1", Binary: "/versions/v1/hataori", Revision: "integration-1"}}
	candidate := UpdateSelectionCandidate{Identity: "release-v2", Version: "v2", Binary: "/versions/v2/hataori"}
	current, commits, inside := expected, 0, false
	g := UpdateSelectionGuard{
		Serialize: func(ctx context.Context, f func() error) error {
			inside = true
			defer func() { inside = false }()
			return f()
		},
		Read: func(context.Context) (UpdateSelectionSnapshot, error) {
			if !inside {
				t.Fatal("read outside serialization")
			}
			return current, nil
		},
		Verify: func(_ context.Context, s UpdateSelectionSnapshot, c UpdateSelectionCandidate) (UpdateSelectionProof, error) {
			if !inside {
				t.Fatal("verify outside serialization")
			}
			return UpdateSelectionProof{Snapshot: s, Candidate: c, Verified: true, Database: true, Hosts: true}, nil
		},
		Commit: func(_ context.Context, s UpdateSelectionSnapshot, c UpdateSelectionCandidate, next Selection) error {
			if !inside || s != current || c != candidate {
				t.Fatal("commit outside exact boundary")
			}
			if next.Revision != current.Selection.Revision || next.Intent != current.Selection.Intent || next.Version != candidate.Version || next.Binary != candidate.Binary {
				t.Fatalf("wrong selection: %+v", next)
			}
			commits++
			current.Selection = next
			return nil
		},
	}
	return g, expected, candidate, &current, &commits
}

func TestUpdateSelectionPreservesIntent(t *testing.T) {
	for _, intent := range []string{Running, Stopped} {
		t.Run(intent, func(t *testing.T) {
			g, expected, candidate, current, commits := selectionGuardFixture(t)
			expected.Selection.Intent, current.Selection.Intent = intent, intent
			if err := g.Select(context.Background(), expected, candidate); err != nil || *commits != 1 || current.Selection.Intent != intent {
				t.Fatalf("selection: %+v, commits %d, error %v", current, *commits, err)
			}
		})
	}
}

func TestUpdateSelectionRejectsInterleavedStopAndReplacement(t *testing.T) {
	for _, change := range []string{"stop-before-lock", "revision", "instance", "selection", "stop-during-verification", "candidate-replacement"} {
		t.Run(change, func(t *testing.T) {
			g, expected, candidate, current, commits := selectionGuardFixture(t)
			switch change {
			case "stop-before-lock":
				current.Selection.Intent = Stopped
			case "revision":
				current.Revision = "revision-2"
			case "instance":
				current.Instance = "instance-b"
			case "selection":
				current.Selection.Version = "v3"
			default:
				verify := g.Verify
				g.Verify = func(ctx context.Context, s UpdateSelectionSnapshot, c UpdateSelectionCandidate) (UpdateSelectionProof, error) {
					proof, err := verify(ctx, s, c)
					if change == "stop-during-verification" {
						current.Selection.Intent = Stopped
					} else {
						proof.Candidate.Identity = "replacement"
					}
					return proof, err
				}
			}
			before := *current
			if err := g.Select(context.Background(), expected, candidate); err == nil || *commits != 0 {
				t.Fatalf("accepted changed state: %v, %d", err, *commits)
			}
			if change != "stop-during-verification" && *current != before {
				t.Fatal("refusal mutated state")
			}
		})
	}
}

func TestUpdateSelectionRequiresFreshBoundProof(t *testing.T) {
	for _, field := range []string{"verified", "database", "hosts", "snapshot", "candidate-version", "candidate-binary", "verify-error", "read-error", "cancel"} {
		t.Run(field, func(t *testing.T) {
			g, expected, candidate, _, commits := selectionGuardFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			verify := g.Verify
			g.Verify = func(ctx context.Context, s UpdateSelectionSnapshot, c UpdateSelectionCandidate) (UpdateSelectionProof, error) {
				p, err := verify(ctx, s, c)
				switch field {
				case "verified":
					p.Verified = false
				case "database":
					p.Database = false
				case "hosts":
					p.Hosts = false
				case "snapshot":
					p.Snapshot.Revision = "old"
				case "candidate-version":
					p.Candidate.Version = "v3"
				case "candidate-binary":
					p.Candidate.Binary = "/versions/other/hataori"
				case "verify-error":
					err = errors.New("unavailable")
				case "cancel":
					cancel()
				}
				return p, err
			}
			if field == "read-error" {
				g.Read = func(context.Context) (UpdateSelectionSnapshot, error) { return expected, errors.New("unknown") }
			}
			if err := g.Select(ctx, expected, candidate); err == nil || *commits != 0 {
				t.Fatalf("accepted missing proof: %v, %d", err, *commits)
			}
		})
	}
}

func TestUpdateSelectionFailureDoesNotRetryOrRollback(t *testing.T) {
	g, expected, candidate, current, _ := selectionGuardFixture(t)
	calls := 0
	failure := errors.New("uncertain commit")
	g.Commit = func(context.Context, UpdateSelectionSnapshot, UpdateSelectionCandidate, Selection) error {
		calls++
		return failure
	}
	if err := g.Select(context.Background(), expected, candidate); !errors.Is(err, failure) || calls != 1 || *current != expected {
		t.Fatalf("commit failure: %v, calls %d, state %+v", err, calls, current)
	}
}

func TestUpdateSelectionRequiresBoundaryAndValidInputs(t *testing.T) {
	for _, field := range []string{"boundary", "read", "verify", "commit", "instance", "revision", "intent", "identity", "binary", "cancel", "skipped"} {
		t.Run(field, func(t *testing.T) {
			g, expected, candidate, _, commits := selectionGuardFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch field {
			case "boundary":
				g.Serialize = nil
			case "read":
				g.Read = nil
			case "verify":
				g.Verify = nil
			case "commit":
				g.Commit = nil
			case "instance":
				expected.Instance = ""
			case "revision":
				expected.Revision = ""
			case "intent":
				expected.Selection.Intent = "unknown"
			case "identity":
				candidate.Identity = ""
			case "binary":
				candidate.Binary = "relative"
			case "cancel":
				cancel()
			case "skipped":
				g.Serialize = func(context.Context, func() error) error { return nil }
			}
			if err := g.Select(ctx, expected, candidate); err == nil || *commits != 0 {
				t.Fatalf("accepted invalid contract: %v, %d", err, *commits)
			}
		})
	}
}

func TestUpdateSelectionPreservesCommitCancellation(t *testing.T) {
	g, expected, candidate, current, _ := selectionGuardFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The boundary cannot substitute a detached context for the action.
	g.Commit = func(commitContext context.Context, _ UpdateSelectionSnapshot, _ UpdateSelectionCandidate, _ Selection) error {
		cancel() // cancellation after entering Commit, before mutation
		if commitContext.Err() == nil {
			t.Fatal("commit lost caller cancellation")
		}
		return commitContext.Err()
	}
	if err := g.Select(ctx, expected, candidate); !errors.Is(err, context.Canceled) || *current != expected {
		t.Fatalf("cancellation: %v, state %+v", err, current)
	}
}

func TestUpdateSelectionRetainsCallbackFailure(t *testing.T) {
	for _, stage := range []string{"verification", "commit"} {
		t.Run(stage, func(t *testing.T) {
			g, expected, candidate, _, _ := selectionGuardFixture(t)
			serialize := g.Serialize
			g.Serialize = func(ctx context.Context, f func() error) error { _ = serialize(ctx, f); return nil }
			if stage == "verification" {
				g.Verify = func(context.Context, UpdateSelectionSnapshot, UpdateSelectionCandidate) (UpdateSelectionProof, error) {
					return UpdateSelectionProof{}, errors.New("unknown")
				}
			} else {
				g.Commit = func(context.Context, UpdateSelectionSnapshot, UpdateSelectionCandidate, Selection) error {
					return errors.New("uncertain")
				}
			}
			if err := g.Select(context.Background(), expected, candidate); err == nil {
				t.Fatal("callback failure reported success")
			}
		})
	}
}

package supervisor

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// These are normalized callback/marker fixtures, not captured service output or
// proof that a real adapter confines attachment reads. No file is made visible.
func attachmentDeliveryFixture() (AttachmentDeliveryTarget, ResolvedAttachmentDelivery) {
	target := AttachmentDeliveryTarget{Scope: "scope", Thread: 1, Session: 2, Conversation: "own:3"}
	return target, ResolvedAttachmentDelivery{Target: target, Authorized: true, Verified: true,
		File: control.InputFile{Name: "picture.png", Path: filepath.Join(string(filepath.Separator), "attachments", "picture.png")}}
}

func TestAttachmentDeliveryMarkBeforePublish(t *testing.T) {
	target, resolved := attachmentDeliveryFixture()
	var order []string
	marked, published := false, false
	cb := AttachmentDeliveryCallbacks{
		Current: func(context.Context) (AttachmentDeliveryState, error) {
			order = append(order, "current")
			return AttachmentDeliveryState{Target: target, ReadOnly: true}, nil
		},
		Mark: func(_ context.Context, got AttachmentDeliveryTarget) error {
			if got != target || published {
				t.Fatal("mark must bind the exact destination before publication")
			}
			order = append(order, "mark")
			marked = true // normalized durable marker
			return nil
		},
		Publish: func(_ context.Context, got AttachmentDeliveryTarget, file control.InputFile) error {
			if !marked || got != target || file != resolved.File {
				t.Fatal("publish preceded durable mark or changed the destination/file")
			}
			order = append(order, "publish")
			published = true
			return nil
		},
	}
	if err := DeliverResolvedAttachment(context.Background(), target, resolved, cb); err != nil {
		t.Fatal(err)
	}
	if !published || !reflect.DeepEqual(order, []string{"current", "mark", "current", "publish"}) {
		t.Fatalf("published=%t order=%v", published, order)
	}
}

func TestAttachmentDeliveryRefusesUnverifiedFacts(t *testing.T) {
	mutations := []struct {
		name string
		edit func(*AttachmentDeliveryTarget, *ResolvedAttachmentDelivery, *AttachmentDeliveryCallbacks)
	}{
		{"missing scope", func(d *AttachmentDeliveryTarget, _ *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			d.Scope = ""
		}},
		{"missing thread", func(d *AttachmentDeliveryTarget, _ *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			d.Thread = 0
		}},
		{"missing session", func(d *AttachmentDeliveryTarget, _ *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			d.Session = 0
		}},
		{"missing conversation", func(d *AttachmentDeliveryTarget, _ *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			d.Conversation = ""
		}},
		{"wrong scope", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.Target.Scope = "other"
		}},
		{"wrong thread", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.Target.Thread++
		}},
		{"wrong session", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.Target.Session++
		}},
		{"wrong conversation", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.Target.Conversation = "wake:4"
		}},
		{"unauthorized", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.Authorized = false
		}},
		{"unverified", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.Verified = false
		}},
		{"skipped", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.File.Reason = "not fetched"
		}},
		{"missing name", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.File.Name = ""
		}},
		{"missing path", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.File.Path = ""
		}},
		{"relative path", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.File.Path = "relative.png"
		}},
		{"unclean path", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.File.Path += "/../other.png"
		}},
		{"invalid path", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.File.Path += "\x00"
		}},
		{"invalid utf8", func(_ *AttachmentDeliveryTarget, r *ResolvedAttachmentDelivery, _ *AttachmentDeliveryCallbacks) {
			r.File.Name = "\xff"
		}},
		{"missing current", func(_ *AttachmentDeliveryTarget, _ *ResolvedAttachmentDelivery, c *AttachmentDeliveryCallbacks) {
			c.Current = nil
		}},
		{"missing mark", func(_ *AttachmentDeliveryTarget, _ *ResolvedAttachmentDelivery, c *AttachmentDeliveryCallbacks) {
			c.Mark = nil
		}},
		{"missing publish", func(_ *AttachmentDeliveryTarget, _ *ResolvedAttachmentDelivery, c *AttachmentDeliveryCallbacks) {
			c.Publish = nil
		}},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			target, resolved := attachmentDeliveryFixture()
			cb := AttachmentDeliveryCallbacks{
				Current: func(context.Context) (AttachmentDeliveryState, error) {
					t.Fatal("invalid facts reached callbacks")
					return AttachmentDeliveryState{}, nil
				},
				Mark: func(context.Context, AttachmentDeliveryTarget) error {
					t.Fatal("invalid facts reached mark")
					return nil
				},
				Publish: func(context.Context, AttachmentDeliveryTarget, control.InputFile) error {
					t.Fatal("invalid facts reached publish")
					return nil
				},
			}
			tc.edit(&target, &resolved, &cb)
			if tc.name == "missing scope" || tc.name == "missing thread" || tc.name == "missing session" || tc.name == "missing conversation" {
				resolved.Target = target
			}
			if err := DeliverResolvedAttachment(context.Background(), target, resolved, cb); err != ErrAttachmentDeliveryFacts {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestAttachmentDeliveryFailures(t *testing.T) {
	for _, phase := range []string{"before mark", "after mark"} {
		for _, fault := range []string{"scope", "thread", "session", "conversation", "capability", "observation error", "cancellation"} {
			t.Run(phase+"/"+fault, func(t *testing.T) {
				target, resolved := attachmentDeliveryFixture()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				marks, observations := 0, 0
				cb := AttachmentDeliveryCallbacks{
					Current: func(context.Context) (AttachmentDeliveryState, error) {
						observations++
						state := AttachmentDeliveryState{Target: target, ReadOnly: true}
						if phase == "before mark" || observations == 2 {
							switch fault {
							case "scope":
								state.Target.Scope = "other"
							case "thread":
								state.Target.Thread++
							case "session":
								state.Target.Session++
							case "conversation":
								state.Target.Conversation = "replacement"
							case "capability":
								state.ReadOnly = false
							case "observation error":
								return state, errors.New(resolved.File.Path)
							case "cancellation":
								cancel()
							}
						}
						return state, nil
					},
					Mark: func(context.Context, AttachmentDeliveryTarget) error { marks++; return nil },
					Publish: func(context.Context, AttachmentDeliveryTarget, control.InputFile) error {
						t.Fatal("refused state was published")
						return nil
					},
				}
				want := ErrAttachmentDeliveryFacts
				if fault == "cancellation" {
					want = context.Canceled
				}
				if err := DeliverResolvedAttachment(ctx, target, resolved, cb); err != want {
					t.Fatalf("got %v, want %v", err, want)
				}
				wantMarks := 0
				if phase == "after mark" {
					wantMarks = 1
				}
				if marks != wantMarks {
					t.Fatalf("marks=%d, want %d", marks, wantMarks)
				}
			})
		}
	}
}

func TestAttachmentDeliveryMarkerOutcomes(t *testing.T) {
	for _, outcome := range []string{"mark refusal", "mark error", "cancel before entry", "cancel during mark", "publish failure"} {
		t.Run(outcome, func(t *testing.T) {
			target, resolved := attachmentDeliveryFixture()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			marked, marks, publishes := false, 0, 0
			publishErr := errors.New("publish refused or uncertain")
			cb := AttachmentDeliveryCallbacks{
				Current: func(context.Context) (AttachmentDeliveryState, error) {
					return AttachmentDeliveryState{Target: target, ReadOnly: true}, nil
				},
				Mark: func(_ context.Context, got AttachmentDeliveryTarget) error {
					marks++
					if got != target {
						t.Fatal("wrong mark target")
					}
					if outcome == "mark refusal" {
						return errors.New("refused")
					}
					if outcome == "mark error" {
						return errors.New(resolved.File.Path + ": private content")
					}
					marked = true
					if outcome == "cancel during mark" {
						cancel()
					}
					return nil
				},
				Publish: func(_ context.Context, got AttachmentDeliveryTarget, _ control.InputFile) error {
					publishes++
					if !marked || got != target {
						t.Fatal("publish without exact mark")
					}
					return publishErr
				},
			}
			want, wantMarks, wantPublishes, wantMarked := ErrAttachmentDeliveryMark, 1, 0, false
			switch outcome {
			case "cancel before entry":
				cancel()
				want, wantMarks = context.Canceled, 0
			case "cancel during mark":
				want, wantMarked = context.Canceled, true
			case "publish failure":
				want, wantPublishes, wantMarked = publishErr, 1, true
			}
			if err := DeliverResolvedAttachment(ctx, target, resolved, cb); err != want {
				t.Fatalf("got %v, want %v", err, want)
			}
			if marks != wantMarks || publishes != wantPublishes || marked != wantMarked {
				t.Fatalf("marks=%d publishes=%d marked=%t", marks, publishes, marked)
			}
		})
	}
}

func TestAttachmentDeliveryPublishGuardRefusalKeepsMark(t *testing.T) {
	for _, change := range []string{"target", "capability", "cancellation"} {
		t.Run(change, func(t *testing.T) {
			target, resolved := attachmentDeliveryFixture()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			state := AttachmentDeliveryState{Target: target, ReadOnly: true}
			marked, exposed, publishes := false, false, 0
			guardErr := errors.New("publication guard refused changed facts")
			cb := AttachmentDeliveryCallbacks{
				Current: func(context.Context) (AttachmentDeliveryState, error) { return state, nil },
				Mark:    func(context.Context, AttachmentDeliveryTarget) error { marked = true; return nil },
				Publish: func(gotCtx context.Context, got AttachmentDeliveryTarget, _ control.InputFile) error {
					publishes++
					if !marked {
						t.Fatal("publish guard entered without durable mark")
					}
					// Model a change after the last observation. The trusted caller
					// must guard its commit; the sequencer cannot make it atomic.
					switch change {
					case "target":
						state.Target.Conversation = "replacement"
					case "capability":
						state.ReadOnly = false
					case "cancellation":
						cancel()
					}
					if err := gotCtx.Err(); err != nil {
						return err
					}
					if state.Target != got || !state.ReadOnly {
						return guardErr
					}
					exposed = true
					return nil
				},
			}
			want := guardErr
			if change == "cancellation" {
				want = context.Canceled
			}
			if err := DeliverResolvedAttachment(ctx, target, resolved, cb); err != want {
				t.Fatalf("got %v, want %v", err, want)
			}
			if !marked || exposed || publishes != 1 {
				t.Fatalf("marked=%t exposed=%t publishes=%d", marked, exposed, publishes)
			}
		})
	}
}

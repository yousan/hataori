package slack

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// All inputs below are normalized domain facts, not Slack payloads. partsFake
// checks that every post carries the metadata key it is written under and
// content made only of that key's letter.

func newThreePartSubmission(t *testing.T, keys []string) *postSubmission {
	t.Helper()
	s, err := newPostSubmission(partsConv, threePartText, keys)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// scrambleKeys overwrites a caller's key slice in place so that, were the
// submission to share it, part 1 would be bound to part 2's key and back.
func scrambleKeys(keys []string) {
	keys[0], keys[1], keys[2] = "key-z", "key-c", "key-b"
}

// mutatingPost returns callbacks whose post, after the fake checked the part,
// overwrites the content and metadata it was handed in place. The metadata
// stays well-formed but names key-z, so a later write of the same bytes is
// reported by partsFake as a wrong key rather than stopping its goroutine.
func mutatingPost(t *testing.T, callbacks postPartsCallbacks) postPartsCallbacks {
	t.Helper()
	other, err := encodeDeliveryMetadata("key-z")
	if err != nil {
		t.Fatal(err)
	}
	post := callbacks.post
	callbacks.post = func(ctx context.Context, conv surface.Conversation, key string, part postContent) (deliveryResult, error) {
		result, err := post(ctx, conv, key, part)
		for i := range part.Blocks {
			part.Blocks[i].Text = "z"
		}
		if len(part.Metadata) != len(other) {
			t.Errorf("metadata for %s has an unexpected length", key)
		} else {
			copy(part.Metadata, other)
		}
		return result, err
	}
	return callbacks
}

func TestPostSubmissionValidatesBeforeCallbacks(t *testing.T) {
	cases := []struct {
		name string
		conv surface.Conversation
		text string
		keys []string
	}{
		{"no channel", surface.Conversation{Thread: "root"}, threePartText, threePartKeys},
		{"too few keys", partsConv, threePartText, threePartKeys[:2]},
		{"too many keys", partsConv, threePartText, append(append([]string(nil), threePartKeys...), "key-d")},
		{"key for empty text", partsConv, "", []string{"key-a"}},
		{"empty key", partsConv, threePartText, []string{"key-a", "", "key-c"}},
		{"malformed key", partsConv, threePartText, []string{"key-a", "key-\xff", "key-c"}},
		{"malformed text", partsConv, "a\xff", []string{"key-a"}},
		{"malformed thread", surface.Conversation{Channel: "c", Thread: "\xff"}, "a", []string{"key-a"}},
		{"duplicate adjacent keys", partsConv, threePartText, []string{"key-a", "key-a", "key-c"}},
		{"duplicate distant keys", partsConv, threePartText, []string{"key-a", "key-b", "key-a"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := newPostSubmission(tc.conv, tc.text, tc.keys)
			if err == nil || s != nil {
				t.Fatalf("submission = %+v, %v", s, err)
			}
		})
	}

	f := newPartsFake(t)
	good := f.callbacks()
	e := newPartsExecutor(t)
	s := newThreePartSubmission(t, threePartKeys)
	deliveries := []struct {
		name      string
		s         *postSubmission
		e         *deliveryExecutor
		callbacks postPartsCallbacks
	}{
		{"no submission", nil, e, good},
		{"no executor", s, nil, good},
		{"no queue", s, &deliveryExecutor{}, good},
		{"no history", s, e, postPartsCallbacks{post: good.post}},
		{"no post", s, e, postPartsCallbacks{history: good.history}},
	}
	for _, tc := range deliveries {
		t.Run(tc.name, func(t *testing.T) {
			res, err := tc.s.deliver(context.Background(), tc.e, tc.callbacks)
			var partErr *postPartError
			if err == nil || errors.As(err, &partErr) || res.Complete || len(res.Refs) != 0 || len(f.calls) != 0 {
				t.Fatalf("result = %+v, %v, calls %q", res, err, f.calls)
			}
		})
	}
}

func TestPostSubmissionEmptyText(t *testing.T) {
	s, err := newPostSubmission(partsConv, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	f := newPartsFake(t)
	res, err := s.deliver(context.Background(), newPartsExecutor(t), f.callbacks())
	if err != nil || !res.Complete || res.Parts != 0 || len(res.Refs) != 0 || len(f.calls) != 0 {
		t.Fatalf("empty = %+v, %v, calls %q", res, err, f.calls)
	}
}

// TestPostSubmissionBindsEachPartToItsKey records what each post callback was
// given and compares it with what the builder made for the original keys: a
// part written under another part's key fails here as well as in partsFake.
func TestPostSubmissionBindsEachPartToItsKey(t *testing.T) {
	want, err := buildPostContent(partsConv, threePartText, threePartKeys)
	if err != nil {
		t.Fatal(err)
	}
	s := newThreePartSubmission(t, threePartKeys)
	f := newPartsFake(t)
	callbacks := f.callbacks()
	post := callbacks.post
	got := map[string]postContent{}
	callbacks.post = func(ctx context.Context, conv surface.Conversation, key string, part postContent) (deliveryResult, error) {
		got[key] = clonePostContent(part)
		return post(ctx, conv, key, part)
	}
	res, err := s.deliver(context.Background(), newPartsExecutor(t), callbacks)
	if err != nil || !res.Complete {
		t.Fatalf("result = %+v, %v", res, err)
	}
	for i, key := range threePartKeys {
		if !reflect.DeepEqual(got[key], want[i]) {
			t.Errorf("post for %s was given another part's content", key)
		}
	}
}

// TestPostSubmissionIgnoresCallerKeyMutation scrambles the caller's key slice
// right after construction: a submission that kept the caller's slice instead
// of its own copy would write part 1 under part 2's key.
func TestPostSubmissionIgnoresCallerKeyMutation(t *testing.T) {
	keys := append([]string(nil), threePartKeys...)
	s := newThreePartSubmission(t, keys)
	scrambleKeys(keys)
	f := newPartsFake(t)
	res, err := s.deliver(context.Background(), newPartsExecutor(t), f.callbacks())
	want := postPartsResult{Refs: []surface.MessageRef{partRef("key-a"), partRef("key-b"), partRef("key-c")}, Parts: 3, Complete: true}
	if err != nil || !reflect.DeepEqual(res, want) {
		t.Fatalf("result = %+v, %v", res, err)
	}
	wantCalls := []string{"history key-a", "post key-a", "history key-b", "post key-b", "history key-c", "post key-c"}
	if !reflect.DeepEqual(f.calls, wantCalls) {
		t.Fatalf("calls = %q, want %q", f.calls, wantCalls)
	}
}

// TestPostSubmissionExplicitRetryReconcilesUncertainPart confirms part 0, leaves
// part 1 uncertain, then makes a second explicit attempt after the caller
// scrambled its keys and the first attempt's post callback overwrote the
// content it was given. The retry must reuse part 0, reconcile part 1 before
// any write, and write only the retained content under the retained keys.
func TestPostSubmissionExplicitRetryReconcilesUncertainPart(t *testing.T) {
	cases := []struct {
		name    string
		history func() (deliveryHistory, error) // key-b's reconciliation on the retry
		calls   []string
		done    bool
	}{
		{"found", func() (deliveryHistory, error) {
			return executorHistory(partsConv, "key-b", partRef("key-b")), nil
		}, []string{"history key-b", "history key-c", "post key-c"}, true},
		{"absent", nil, []string{"history key-b", "post key-b", "history key-c", "post key-c"}, true},
		{"still unknown", func() (deliveryHistory, error) {
			return deliveryHistory{Conv: partsConv, Key: "key-b"}, nil
		}, []string{"history key-b"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			keys := append([]string(nil), threePartKeys...)
			s := newThreePartSubmission(t, keys)
			e := newPartsExecutor(t)
			f := newPartsFake(t)
			f.post["key-b"] = func() (deliveryResult, error) {
				return deliveryResult{}, fmt.Errorf("timeout: %w", errDeliveryUncertain)
			}
			res, err := s.deliver(context.Background(), e, mutatingPost(t, f.callbacks()))
			checkPartial(t, res, err)
			if !errors.Is(err, errDeliveryUncertain) {
				t.Fatalf("error = %v", err)
			}
			// No automatic retry: the attempt ends at the uncertain part.
			wantFirst := []string{"history key-a", "post key-a", "history key-b", "post key-b"}
			if !reflect.DeepEqual(f.calls, wantFirst) {
				t.Fatalf("first calls = %q, want %q", f.calls, wantFirst)
			}

			scrambleKeys(keys)
			f.calls = nil
			f.post["key-b"] = nil
			f.history["key-b"] = tc.history
			res, err = s.deliver(context.Background(), e, f.callbacks())
			if !reflect.DeepEqual(f.calls, tc.calls) {
				t.Fatalf("retry calls = %q, want %q", f.calls, tc.calls)
			}
			if !tc.done {
				checkPartial(t, res, err)
				if !errors.Is(err, errDeliveryHistory) {
					t.Fatalf("error = %v", err)
				}
				return
			}
			want := postPartsResult{Refs: []surface.MessageRef{partRef("key-a"), partRef("key-b"), partRef("key-c")}, Parts: 3, Complete: true}
			if err != nil || !reflect.DeepEqual(res, want) {
				t.Fatalf("result = %+v, %v", res, err)
			}
		})
	}
}

// TestPostSubmissionRetainsPartsAcrossCallbackMutation fails every post once
// with a callback that overwrites its part in place; a submission that handed
// out its retained parts instead of copies would retry the overwritten bytes.
func TestPostSubmissionRetainsPartsAcrossCallbackMutation(t *testing.T) {
	s := newThreePartSubmission(t, threePartKeys)
	e := newPartsExecutor(t)
	f := newPartsFake(t)
	uncertain := func() (deliveryResult, error) { return deliveryResult{}, errDeliveryUncertain }
	for _, key := range threePartKeys {
		f.post[key] = uncertain
	}
	for part, key := range threePartKeys {
		res, err := s.deliver(context.Background(), e, mutatingPost(t, f.callbacks()))
		var partErr *postPartError
		if !errors.As(err, &partErr) || partErr.Part != part || res.Complete || len(res.Refs) != part {
			t.Fatalf("attempt %d = %+v, %v", part, res, err)
		}
		f.post[key] = nil
	}
	f.calls = nil
	res, err := s.deliver(context.Background(), e, f.callbacks())
	if err != nil || !res.Complete || strings.Join(f.calls, ",") != "history key-c,post key-c" {
		t.Fatalf("final = %+v, %v, calls %q", res, err, f.calls)
	}
}

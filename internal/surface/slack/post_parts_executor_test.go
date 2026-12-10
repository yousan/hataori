package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// All inputs below are normalized domain facts, not Slack payloads.

var partsConv = surface.Conversation{Channel: "opaque.channel", Thread: "opaque.root"}

// threePartText has a distinct letter per part so a swapped key/content
// association is visible.
var threePartText = strings.Repeat("a", 12000) + strings.Repeat("b", 12000) + "c"

var threePartKeys = []string{"key-a", "key-b", "key-c"}

func partRef(key string) surface.MessageRef {
	return surface.MessageRef{Conv: partsConv, ID: "message-" + key}
}

// partsFake records every callback in order and answers from per-key scripts.
type partsFake struct {
	t       *testing.T
	calls   []string
	history map[string]func() (deliveryHistory, error)
	post    map[string]func() (deliveryResult, error)
}

func newPartsFake(t *testing.T) *partsFake {
	return &partsFake{t: t, history: map[string]func() (deliveryHistory, error){}, post: map[string]func() (deliveryResult, error){}}
}

func (f *partsFake) callbacks() postPartsCallbacks {
	return postPartsCallbacks{
		history: func(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
			f.calls = append(f.calls, "history "+key)
			if conv != partsConv {
				f.t.Errorf("history for %s: conversation %+v", key, conv)
			}
			if h := f.history[key]; h != nil {
				return h()
			}
			return executorHistory(conv, key, surface.MessageRef{}), nil
		},
		post: func(_ context.Context, conv surface.Conversation, key string, part postContent) (deliveryResult, error) {
			f.calls = append(f.calls, "post "+key)
			if conv != partsConv || part.Channel != conv.Channel || part.ThreadTS != conv.Thread {
				f.t.Errorf("post for %s: conversation %+v, part %s/%s", key, conv, part.Channel, part.ThreadTS)
			}
			var m deliveryMetadata
			if err := json.Unmarshal(part.Metadata, &m); err != nil {
				f.t.Fatal(err)
			}
			if got, ok := deliveryMetadataKey(m); !ok || got != key {
				f.t.Errorf("post for %s carries metadata key %q", key, got)
			}
			// key-x must carry content made of x only.
			want := strings.TrimPrefix(key, "key-")
			if len(part.Blocks) != 1 || part.Blocks[0].Text == "" || strings.Trim(part.Blocks[0].Text, want) != "" {
				f.t.Errorf("post for %s carries another part's content", key)
			}
			if p := f.post[key]; p != nil {
				return p()
			}
			return deliveryResult{Accepted: true, Key: key, Ref: partRef(key)}, nil
		},
	}
}

func newPartsExecutor(t *testing.T) *deliveryExecutor {
	q := newDeliveryQueue(8)
	t.Cleanup(q.cancel)
	return &deliveryExecutor{queue: q}
}

func TestDeliverPostPartsInOrder(t *testing.T) {
	e := newPartsExecutor(t)
	f := newPartsFake(t)
	res, err := deliverPostParts(context.Background(), e, partsConv, threePartText, threePartKeys, f.callbacks())
	if err != nil {
		t.Fatal(err)
	}
	want := postPartsResult{Refs: []surface.MessageRef{partRef("key-a"), partRef("key-b"), partRef("key-c")}, Parts: 3, Complete: true}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("result = %+v", res)
	}
	wantCalls := []string{"history key-a", "post key-a", "history key-b", "post key-b", "history key-c", "post key-c"}
	if !reflect.DeepEqual(f.calls, wantCalls) {
		t.Fatalf("calls = %q", f.calls)
	}

	// A repeated explicit call reuses every confirmed part without callbacks.
	f.calls = nil
	again, err := deliverPostParts(context.Background(), e, partsConv, threePartText, threePartKeys, f.callbacks())
	if err != nil || !reflect.DeepEqual(again, want) || len(f.calls) != 0 {
		t.Fatalf("repeat = %+v, %v, calls %q", again, err, f.calls)
	}
}

func TestDeliverPostPartsEmptyText(t *testing.T) {
	f := newPartsFake(t)
	res, err := deliverPostParts(context.Background(), newPartsExecutor(t), partsConv, "", nil, f.callbacks())
	if err != nil || !res.Complete || res.Parts != 0 || len(res.Refs) != 0 || len(f.calls) != 0 {
		t.Fatalf("empty = %+v, %v, calls %q", res, err, f.calls)
	}
}

func TestDeliverPostPartsValidatesBeforeSideEffects(t *testing.T) {
	f := newPartsFake(t)
	good := f.callbacks()
	e := newPartsExecutor(t)
	cases := []struct {
		name      string
		e         *deliveryExecutor
		conv      surface.Conversation
		text      string
		keys      []string
		callbacks postPartsCallbacks
	}{
		{"no channel", e, surface.Conversation{Thread: "root"}, threePartText, threePartKeys, good},
		{"too few keys", e, partsConv, threePartText, threePartKeys[:2], good},
		{"too many keys", e, partsConv, threePartText, append(append([]string(nil), threePartKeys...), "key-d"), good},
		{"key for empty text", e, partsConv, "", []string{"key-a"}, good},
		{"empty last key", e, partsConv, threePartText, []string{"key-a", "key-b", ""}, good},
		{"malformed key", e, partsConv, threePartText, []string{"key-a", "key-\xff", "key-c"}, good},
		{"malformed text", e, partsConv, "a\xff", []string{"key-a"}, good},
		{"duplicate adjacent keys", e, partsConv, threePartText, []string{"key-a", "key-a", "key-c"}, good},
		{"duplicate distant keys", e, partsConv, threePartText, []string{"key-a", "key-b", "key-a"}, good},
		{"no executor", nil, partsConv, threePartText, threePartKeys, good},
		{"no queue", &deliveryExecutor{}, partsConv, threePartText, threePartKeys, good},
		{"no history", e, partsConv, threePartText, threePartKeys, postPartsCallbacks{post: good.post}},
		{"no post", e, partsConv, threePartText, threePartKeys, postPartsCallbacks{history: good.history}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f.calls = nil
			res, err := deliverPostParts(context.Background(), tc.e, tc.conv, tc.text, tc.keys, tc.callbacks)
			if err == nil || res.Complete || len(res.Refs) != 0 || len(f.calls) != 0 {
				t.Fatalf("result = %+v, %v, calls %q", res, err, f.calls)
			}
			var partErr *postPartError
			if errors.As(err, &partErr) {
				t.Fatalf("validation reported as a part failure: %v", err)
			}
		})
	}
}

// checkPartial asserts that only part 0 was confirmed and part 1 was not.
func checkPartial(t *testing.T, res postPartsResult, err error) {
	t.Helper()
	var partErr *postPartError
	if !errors.As(err, &partErr) || partErr.Part != 1 {
		t.Fatalf("error = %v, want part 1", err)
	}
	want := postPartsResult{Refs: []surface.MessageRef{partRef("key-a")}, Parts: 3}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("result = %+v, want confirmed prefix only", res)
	}
}

func TestDeliverPostPartsStopsAtMiddlePart(t *testing.T) {
	refused := errors.New("refused")
	cases := []struct {
		name    string
		setup   func(f *partsFake, cancel context.CancelFunc)
		wantErr error
		calls   []string
	}{
		{"history refused", func(f *partsFake, _ context.CancelFunc) {
			f.history["key-b"] = func() (deliveryHistory, error) { return deliveryHistory{}, refused }
		}, refused, []string{"history key-b"}},
		{"history incomplete", func(f *partsFake, _ context.CancelFunc) {
			f.history["key-b"] = func() (deliveryHistory, error) {
				return deliveryHistory{Conv: partsConv, Key: "key-b"}, nil
			}
		}, errDeliveryHistory, []string{"history key-b"}},
		{"post refused", func(f *partsFake, _ context.CancelFunc) {
			f.post["key-b"] = func() (deliveryResult, error) { return deliveryResult{}, refused }
		}, refused, []string{"history key-b", "post key-b"}},
		{"post uncertain", func(f *partsFake, _ context.CancelFunc) {
			f.post["key-b"] = func() (deliveryResult, error) {
				return deliveryResult{Accepted: false, Key: "key-b", Ref: partRef("key-b")}, nil
			}
		}, errDeliveryUncertain, []string{"history key-b", "post key-b"}},
		{"post confirms another key", func(f *partsFake, _ context.CancelFunc) {
			f.post["key-b"] = func() (deliveryResult, error) {
				return deliveryResult{Accepted: true, Key: "key-c", Ref: partRef("key-b")}, nil
			}
		}, errDeliveryUncertain, []string{"history key-b", "post key-b"}},
		{"post confirms another conversation", func(f *partsFake, _ context.CancelFunc) {
			f.post["key-b"] = func() (deliveryResult, error) {
				return deliveryResult{Accepted: true, Key: "key-b", Ref: surface.MessageRef{Conv: surface.Conversation{Channel: "other"}, ID: "x"}}, nil
			}
		}, errDeliveryUncertain, []string{"history key-b", "post key-b"}},
		{"canceled at middle part", func(f *partsFake, cancel context.CancelFunc) {
			f.history["key-b"] = func() (deliveryHistory, error) {
				cancel()
				return deliveryHistory{}, context.Canceled
			}
		}, context.Canceled, []string{"history key-b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := newPartsFake(t)
			tc.setup(f, cancel)
			res, err := deliverPostParts(ctx, newPartsExecutor(t), partsConv, threePartText, threePartKeys, f.callbacks())
			checkPartial(t, res, err)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			wantCalls := append([]string{"history key-a", "post key-a"}, tc.calls...)
			if !reflect.DeepEqual(f.calls, wantCalls) {
				t.Fatalf("calls = %q, want %q", f.calls, wantCalls)
			}
		})
	}
}

func TestDeliverPostPartsReconcilesUncertainPart(t *testing.T) {
	cases := []struct {
		name    string
		history func() (deliveryHistory, error) // key-b's reconciliation on the second call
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
			e := newPartsExecutor(t)
			f := newPartsFake(t)
			f.post["key-b"] = func() (deliveryResult, error) {
				return deliveryResult{}, fmt.Errorf("timeout: %w", errDeliveryUncertain)
			}
			res, err := deliverPostParts(context.Background(), e, partsConv, threePartText, threePartKeys, f.callbacks())
			checkPartial(t, res, err)

			// The explicit second call: key-a is reused without callbacks, and
			// key-b is reconciled before anything is written.
			f.calls = nil
			f.post["key-b"] = nil
			f.history["key-b"] = tc.history
			res, err = deliverPostParts(context.Background(), e, partsConv, threePartText, threePartKeys, f.callbacks())
			if !reflect.DeepEqual(f.calls, tc.calls) {
				t.Fatalf("calls = %q, want %q", f.calls, tc.calls)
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

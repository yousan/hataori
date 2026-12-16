package slack

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// All callbacks below supply synthetic normalized facts, not Slack recordings.
// Clock-dependent tests run entirely under synctest's virtual clock.
func pacedPartsFake(f *partsFake) pacedPostPartsCallbacks {
	callbacks := f.callbacks()
	return pacedPostPartsCallbacks{
		history: callbacks.history,
		post: func(ctx context.Context, conv surface.Conversation, key string, content postContent) (deliveryResult, pacedAttempt, error) {
			result, err := callbacks.post(ctx, conv, key, content)
			return result, pacedAttempt{state: pacedSucceeded}, err
		},
	}
}

func TestPacedPostPartsAdmitsEveryAttemptAndPreservesBinding(t *testing.T) {
	f := newPartsFake(t)
	callbacks := pacedPartsFake(f)
	post := callbacks.post
	p := &recordingAdmission{}
	attempts := 0
	callbacks.post = func(ctx context.Context, conv surface.Conversation, key string, content postContent) (deliveryResult, pacedAttempt, error) {
		attempts++
		// The old parts fake checks exact target, metadata key and content on
		// every attempt, including retries of the same part.
		result, _, err := post(ctx, conv, key, content)
		if key == "key-b" && attempts == 2 {
			return deliveryResult{}, pacedAttempt{state: pacedNotApplied}, nil
		}
		if key == "key-b" && attempts == 3 {
			return deliveryResult{}, pacedAttempt{state: pacedRateLimited, retryAfter: 3 * time.Second}, nil
		}
		return result, pacedAttempt{state: pacedSucceeded}, err
	}
	res, err := deliverPacedPostParts(t.Context(), newPartsExecutor(t), p, partsConv, threePartText, threePartKeys, 3, callbacks)
	wantRecords := []pacedAdmissionRecord{
		{channel: partsConv.Channel, method: "chat.postMessage"},
		{channel: partsConv.Channel, method: "chat.postMessage"},
		{channel: partsConv.Channel, method: "chat.postMessage"},
		{method: "chat.postMessage", delay: 3 * time.Second},
		{channel: partsConv.Channel, method: "chat.postMessage"},
		{channel: partsConv.Channel, method: "chat.postMessage"},
	}
	wantCalls := []string{"history key-a", "post key-a", "history key-b", "post key-b", "post key-b", "post key-b", "history key-c", "post key-c"}
	want := postPartsResult{Refs: []surface.MessageRef{partRef("key-a"), partRef("key-b"), partRef("key-c")}, Parts: 3, Complete: true}
	if err != nil || !reflect.DeepEqual(res, want) || !reflect.DeepEqual(f.calls, wantCalls) || !reflect.DeepEqual(p.records, wantRecords) {
		t.Fatalf("result=%+v err=%v calls=%v admission=%+v", res, err, f.calls, p.records)
	}
}

func TestPacedPostPartsValidatesAllInputsBeforeCallbacks(t *testing.T) {
	for _, mode := range []string{"last key empty", "last key duplicate", "missing key", "extra key", "bad text", "no channel", "no executor", "no admission", "no history", "no post", "zero attempts", "negative attempts"} {
		t.Run(mode, func(t *testing.T) {
			f := newPartsFake(t)
			callbacks := pacedPartsFake(f)
			e, p := newPartsExecutor(t), &recordingAdmission{}
			var admission pacedAdmission = p
			conv, text, keys, cap := partsConv, threePartText, threePartKeys, 2
			switch mode {
			case "last key empty":
				keys = []string{"key-a", "key-b", ""}
			case "last key duplicate":
				keys = []string{"key-a", "key-b", "key-a"}
			case "missing key":
				keys = threePartKeys[:2]
			case "extra key":
				keys = []string{"key-a", "key-b", "key-c", "key-d"}
			case "bad text":
				text = "bad\xff"
			case "no channel":
				conv.Channel = ""
			case "no executor":
				e = nil
			case "no admission":
				admission = nil
			case "no history":
				callbacks.history = nil
			case "no post":
				callbacks.post = nil
			case "zero attempts":
				cap = 0
			case "negative attempts":
				cap = -1
			}
			res, err := deliverPacedPostParts(t.Context(), e, admission, conv, text, keys, cap, callbacks)
			if err == nil || res.Complete || len(res.Refs) != 0 || len(f.calls) != 0 || len(p.records) != 0 {
				t.Fatalf("result=%+v err=%v calls=%v admission=%+v", res, err, f.calls, p.records)
			}
		})
	}
}

func TestPacedPostPartsUncertainMiddleNeverRetries(t *testing.T) {
	for _, mode := range []string{"transport failure", "unknown nil error", "success with error", "conflicting acceptance", "wrong reference"} {
		t.Run(mode, func(t *testing.T) {
			f := newPartsFake(t)
			callbacks := pacedPartsFake(f)
			post := callbacks.post
			callbacks.post = func(ctx context.Context, conv surface.Conversation, key string, content postContent) (deliveryResult, pacedAttempt, error) {
				result, attempt, err := post(ctx, conv, key, content)
				if key != "key-b" {
					return result, attempt, err
				}
				switch mode {
				case "transport failure":
					return deliveryResult{}, pacedAttempt{}, errors.New("lost response")
				case "unknown nil error":
					return deliveryResult{}, pacedAttempt{}, nil
				case "success with error":
					return result, attempt, errors.New("lost confirmation")
				case "conflicting acceptance":
					return result, pacedAttempt{state: pacedNotApplied}, nil
				default:
					result.Ref.Conv.Channel = "another-channel"
					return result, attempt, nil
				}
			}
			p := &recordingAdmission{}
			res, err := deliverPacedPostParts(t.Context(), newPartsExecutor(t), p, partsConv, threePartText, threePartKeys, 4, callbacks)
			checkPartial(t, res, err)
			want := []string{"history key-a", "post key-a", "history key-b", "post key-b"}
			if !reflect.DeepEqual(f.calls, want) || len(p.records) != 2 {
				t.Fatalf("uncertain write retried or later part attempted: calls=%v admission=%+v", f.calls, p.records)
			}
		})
	}
}

func TestPacedPostPartsSafeRetriesStopAtMiddleAttemptCap(t *testing.T) {
	f := newPartsFake(t)
	callbacks := pacedPartsFake(f)
	post := callbacks.post
	callbacks.post = func(ctx context.Context, conv surface.Conversation, key string, content postContent) (deliveryResult, pacedAttempt, error) {
		result, attempt, err := post(ctx, conv, key, content)
		if key == "key-b" {
			return deliveryResult{}, pacedAttempt{state: pacedNotApplied}, nil
		}
		return result, attempt, err
	}
	p := &recordingAdmission{}
	res, err := deliverPacedPostParts(t.Context(), newPartsExecutor(t), p, partsConv, threePartText, threePartKeys, 2, callbacks)
	checkPartial(t, res, err)
	want := []string{"history key-a", "post key-a", "history key-b", "post key-b", "post key-b"}
	if !errors.Is(err, errPacedNotApplied) || len(p.records) != 3 || !reflect.DeepEqual(f.calls, want) {
		t.Fatalf("err=%v admission=%+v calls=%v", err, p.records, f.calls)
	}
}

func TestPacedPostPartsExplicitInvocationReconcilesBeforeWriting(t *testing.T) {
	for _, mode := range []string{"found", "absent", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			e, p, f := newPartsExecutor(t), &recordingAdmission{}, newPartsFake(t)
			f.post["key-b"] = func() (deliveryResult, error) { return deliveryResult{}, errors.New("lost response") }
			res, err := deliverPacedPostParts(t.Context(), e, p, partsConv, threePartText, threePartKeys, 4, pacedPartsFake(f))
			checkPartial(t, res, err)
			f.calls, p.records = nil, nil
			delete(f.post, "key-b")
			want := []string{"history key-b"}
			switch mode {
			case "found":
				f.history["key-b"] = func() (deliveryHistory, error) { return executorHistory(partsConv, "key-b", partRef("key-b")), nil }
			case "absent":
				want = append(want, "post key-b")
			case "unknown":
				f.history["key-b"] = func() (deliveryHistory, error) { return deliveryHistory{}, nil }
			}
			if mode != "unknown" {
				want = append(want, "history key-c", "post key-c")
			}
			res, err = deliverPacedPostParts(t.Context(), e, p, partsConv, threePartText, threePartKeys, 4, pacedPartsFake(f))
			if !reflect.DeepEqual(f.calls, want) {
				t.Fatalf("calls=%v want=%v", f.calls, want)
			}
			if mode == "unknown" {
				checkPartial(t, res, err)
				if len(p.records) != 0 {
					t.Fatal("uncertain history admitted another write")
				}
			} else if err != nil || !res.Complete || len(res.Refs) != 3 {
				t.Fatalf("result=%+v err=%v", res, err)
			}
		})
	}
}

func syntheticPacedParts() pacedPostPartsCallbacks {
	return pacedPostPartsCallbacks{
		history: func(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
			return executorHistory(conv, key, surface.MessageRef{}), nil
		},
		post: func(_ context.Context, conv surface.Conversation, key string, _ postContent) (deliveryResult, pacedAttempt, error) {
			return deliveryResult{Accepted: true, Key: key, Ref: surface.MessageRef{Conv: conv, ID: "message-" + key}}, pacedAttempt{state: pacedSucceeded}, nil
		},
	}
}

func TestPacedPostPartsThreadsShareChannelAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, p := newPartsExecutor(t), newPacer(time.Second)
		start := time.Now()
		// Channel B can write immediately after A; a different thread in A
		// still shares A's admission deadline. A later channel-root post does too.
		for i, conv := range []surface.Conversation{{Channel: "a", Thread: "root-one"}, {Channel: "b", Thread: "root-one"}, {Channel: "a", Thread: "root-two"}, {Channel: "a"}} {
			res, err := deliverPacedPostParts(t.Context(), e, p, conv, "text", []string{"key"}, 1, syntheticPacedParts())
			want := time.Duration(0)
			if i >= 2 {
				want = time.Duration(i-1) * time.Second
			}
			if err != nil || !res.Complete || time.Since(start) != want {
				t.Fatalf("target=%+v result=%+v err=%v elapsed=%v want=%v", conv, res, err, time.Since(start), want)
			}
		}
	})
}

func TestPacedPostPartsRateLimitRetryAndFinalCooldown(t *testing.T) {
	for _, cap := range []int{1, 2} {
		t.Run(time.Duration(cap).String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e, p := newPartsExecutor(t), newPacer(time.Second)
				callbacks := syntheticPacedParts()
				post, attempts, start := callbacks.post, 0, time.Now()
				callbacks.post = func(ctx context.Context, conv surface.Conversation, key string, content postContent) (deliveryResult, pacedAttempt, error) {
					attempts++
					if attempts == 1 {
						return deliveryResult{}, pacedAttempt{state: pacedRateLimited, retryAfter: 5 * time.Second}, nil
					}
					if time.Since(start) != 5*time.Second {
						t.Error("retry bypassed method cooldown")
					}
					return post(ctx, conv, key, content)
				}
				res, err := deliverPacedPostParts(t.Context(), e, p, partsConv, "text", []string{"key"}, cap, callbacks)
				if attempts != cap || (cap == 1 && (!errors.Is(err, errPacedRateLimited) || res.Complete)) || (cap == 2 && (err != nil || !res.Complete)) {
					t.Fatalf("result=%+v err=%v attempts=%d", res, err, attempts)
				}
				// Another channel must observe even the last attempt's delay.
				res, err = deliverPacedPostParts(t.Context(), e, p, surface.Conversation{Channel: "b"}, "text", []string{"key"}, 1, syntheticPacedParts())
				if err != nil || !res.Complete || time.Since(start) != 5*time.Second {
					t.Fatalf("shared method result=%+v err=%v elapsed=%v", res, err, time.Since(start))
				}
			})
		})
	}
}

func TestPacedPostPartsCancellationStopsMiddleAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, p, f := newPartsExecutor(t), newPacer(time.Second), newPartsFake(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var res postPartsResult
		var err error
		finished := false
		go func() {
			res, err = deliverPacedPostParts(ctx, e, p, partsConv, threePartText, threePartKeys, 3, pacedPartsFake(f))
			finished = true
		}()
		synctest.Wait()
		if finished || !reflect.DeepEqual(f.calls, []string{"history key-a", "post key-a", "history key-b"}) {
			t.Fatalf("did not wait at middle part: finished=%v calls=%v", finished, f.calls)
		}
		cancel()
		synctest.Wait()
		checkPartial(t, res, err)
		if !finished || !errors.Is(err, context.Canceled) {
			t.Fatalf("finished=%v err=%v", finished, err)
		}
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if len(f.calls) != 3 {
			t.Fatalf("write survived cancellation: %v", f.calls)
		}
	})
}

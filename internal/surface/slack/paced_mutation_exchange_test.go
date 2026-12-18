package slack

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Service bytes come from the existing real edit/delete/second-delete captures.
// Other payloads below are labelled in-memory corruptions of those captures.
func TestPacedMutationExchangeReplaysCapturesAfterAdmission(t *testing.T) {
	p := &recordingAdmission{}
	for i, name := range []string{captureUpdate, captureDelete1, captureDelete2} {
		c := loadMutationCapture(t, name)
		want := loadMutationRequestCapture(t, name)
		// A thread root must never replace the pending message's own ID.
		c.req.ref.Conv.Thread = "another-thread-root"
		fake := &fakeExchange{answer: func(context.Context) messageMutationResponse {
			if len(p.records) != i+1 || p.records[i] != (pacedAdmissionRecord{method: want.method}) {
				t.Fatalf("exchange before exact-method admission: %+v", p.records)
			}
			return c.resp
		}}
		if err := exchangePacedMessageMutation(t.Context(), p, c.req, fake.exchange); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if fake.calls != 1 || fake.method != want.method || !reflect.DeepEqual(wireFields(t, fake.body), capturedFields(t, want)) {
			t.Fatalf("%s: calls=%d method=%q body=%s", name, fake.calls, fake.method, fake.body)
		}
	}
	if len(p.records) != 3 {
		t.Fatalf("admissions=%+v, want exactly three with no cooldown inferred", p.records)
	}
}

func TestPacedMutationExchangeInvalidHasNoEffects(t *testing.T) {
	c := loadMutationCapture(t, captureUpdate)
	for _, mode := range []string{"unknown op", "no channel", "no ID", "delete with text", "bad channel", "bad ID", "bad text", "no admission", "no exchange", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			req := c.req
			p := &recordingAdmission{}
			var admission pacedAdmission = p
			fake := &fakeExchange{resp: c.resp}
			exchange := fake.exchange
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch mode {
			case "unknown op":
				req.op = messageMutationUnknown
			case "no channel":
				req.ref.Conv.Channel = ""
			case "no ID":
				req.ref.ID = ""
			case "delete with text":
				req.op = messageDelete
				req.text = "replacement"
			case "bad channel":
				req.ref.Conv.Channel += "\xff"
			case "bad ID":
				req.ref.ID += "\xff"
			case "bad text":
				req.text += "\xff"
			case "no admission":
				admission = nil
			case "no exchange":
				exchange = nil
			case "canceled":
				cancel()
			}
			err := exchangePacedMessageMutation(ctx, admission, req, exchange)
			if err == nil || len(p.records) != 0 || fake.calls != 0 {
				t.Fatalf("error=%v admissions=%+v exchanges=%d", err, p.records, fake.calls)
			}
			requireQuietError(t, mode, err, req.text, req.ref.ID, req.ref.Conv.Channel)
		})
	}
}

func TestPacedMutationExchangeUncertainNeverRetries(t *testing.T) {
	for _, name := range []string{captureUpdate, captureDelete1, captureDelete2} {
		c := loadMutationCapture(t, name)
		for _, mode := range []string{"lost response", "error with success body", "rate limit text", "HTTP 429", "truncated", "generic API failure", "wrong channel", "wrong ID", "wrong method", "canceled", "deadline"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				resp := c.resp
				switch mode {
				case "lost response":
					resp = messageMutationResponse{err: errors.New("secret transport detail")}
				case "error with success body":
					resp.err = errors.New("secret transport detail")
				case "rate limit text":
					resp.err = errors.New("429 Retry-After: 1 ratelimited secret transport detail")
				case "HTTP 429":
					resp.status = 429 // status variant; captured body proves no rate limit
				case "truncated":
					resp.body = resp.body[:len(resp.body)/2]
				case "generic API failure":
					resp.body = corruptBody(t, resp.body, func(f map[string]any) { f["ok"] = false; f["error"] = "ratelimited" })
				case "wrong channel", "wrong ID":
					resp.body = corruptBody(t, resp.body, func(f map[string]any) {
						f["ok"] = true
						delete(f, "error")
						f["channel"], f["ts"] = c.req.ref.Conv.Channel, c.req.ref.ID
						if mode == "wrong channel" {
							f["channel"] = "other-channel"
						} else {
							f["ts"] = "other-message"
						}
					})
				case "wrong method":
					other := captureUpdate
					if c.req.op == messageEdit {
						other = captureDelete1
					}
					resp = loadMutationCapture(t, other).resp
				case "canceled":
					resp.err = context.Canceled
				case "deadline":
					resp.err = context.DeadlineExceeded
				}
				p := &recordingAdmission{}
				fake := &fakeExchange{resp: resp}
				err := exchangePacedMessageMutation(t.Context(), p, c.req, fake.exchange)
				requireUnconfirmed(t, mode, err, fake.calls)
				if len(p.records) != 1 || p.records[0].delay != 0 {
					t.Fatalf("uncertain response retried or inferred a cooldown: %+v", p.records)
				}
				if resp.err != nil && (mode == "canceled" || mode == "deadline") && !errors.Is(err, resp.err) {
					t.Fatalf("context cause lost: %v", err)
				}
				requireQuietError(t, mode, err, c.req.text, c.req.ref.ID, c.req.ref.Conv.Channel, string(resp.body), "ratelimited", "secret transport detail")
			})
		}
	}
}

func TestPacedMutationExchangeHonorsSharedMethodCooldown(t *testing.T) {
	for _, name := range []string{captureUpdate, captureDelete1, captureDelete2} {
		t.Run(name, func(t *testing.T) {
			c := loadMutationCapture(t, name)
			want := loadMutationRequestCapture(t, name)
			synctest.Test(t, func(t *testing.T) {
				p := newPacer(time.Second)
				start := time.Now()
				p.retryAfter(want.method, 2*time.Second) // trusted scheduling input, not wire evidence
				var calls atomic.Int32
				done := make(chan error, 1)
				go func() {
					done <- exchangePacedMessageMutation(t.Context(), p, c.req, func(context.Context, string, []byte) messageMutationResponse {
						calls.Add(1)
						if !time.Now().Equal(start.Add(4 * time.Second)) {
							t.Errorf("exchange at %v, want extended method deadline", time.Now())
						}
						return c.resp
					})
				}()
				synctest.Wait()
				time.Sleep(time.Second)
				p.retryAfter(want.method, 3*time.Second)
				time.Sleep(3*time.Second - time.Nanosecond)
				synctest.Wait()
				if calls.Load() != 0 || len(done) != 0 {
					t.Fatal("exchange bypassed shared method cooldown")
				}
				time.Sleep(time.Nanosecond)
				synctest.Wait()
				if calls.Load() != 1 || len(done) != 1 {
					t.Fatalf("calls=%d completed=%d", calls.Load(), len(done))
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

func TestPacedMutationExchangeCancellationStopsBeforeWrite(t *testing.T) {
	c := loadMutationCapture(t, captureUpdate)
	for _, mode := range []string{"admission refused", "canceled after admission", "canceled during cooldown"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				p := &recordingAdmission{}
				var admission pacedAdmission = p
				switch mode {
				case "admission refused":
					p.waitError = context.Canceled
				case "canceled after admission":
					p.afterWait = cancel
				case "canceled during cooldown":
					real := newPacer(time.Second)
					real.retryAfter(slackChatUpdate, time.Hour)
					admission = real
					go func() { time.Sleep(time.Second); cancel() }()
				}
				fake := &fakeExchange{resp: c.resp}
				if err := exchangePacedMessageMutation(ctx, admission, c.req, fake.exchange); !errors.Is(err, context.Canceled) || fake.calls != 0 {
					t.Fatalf("error=%v exchanges=%d", err, fake.calls)
				}
			})
		})
	}
}

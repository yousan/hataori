package slack

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

// These are normalized operation outcomes and scheduling inputs, not service
// payloads. synctest controls the existing pacer's clock without wall sleeps.
type pacedAdmissionRecord struct {
	channel, method string
	delay           time.Duration
}

type recordingAdmission struct {
	records   []pacedAdmissionRecord
	waitError error
	afterWait func()
}

func (p *recordingAdmission) wait(_ context.Context, channel, method string) error {
	p.records = append(p.records, pacedAdmissionRecord{channel: channel, method: method})
	if p.afterWait != nil {
		p.afterWait()
	}
	return p.waitError
}

func (p *recordingAdmission) retryAfter(method string, delay time.Duration) {
	p.records = append(p.records, pacedAdmissionRecord{method: method, delay: delay})
}

func TestPacedCallEveryAttemptObtainsFreshAdmission(t *testing.T) {
	p := &recordingAdmission{}
	calls := 0
	result, err := callPaced(context.Background(), p, "channel", "post", pacedWrite, 3, func(context.Context) (pacedAttempt, error) {
		calls++
		if len(p.records) != 2*calls-1 && calls < 3 {
			t.Error("operation did not obtain fresh admission after cooldown")
		}
		switch calls {
		case 1:
			return pacedAttempt{state: pacedRateLimited, retryAfter: 3 * time.Second}, errors.New("confirmed rate limit")
		case 2:
			return pacedAttempt{state: pacedNotApplied}, errors.New("independently confirmed not applied")
		default:
			return pacedAttempt{state: pacedSucceeded}, nil
		}
	})
	want := []pacedAdmissionRecord{
		{channel: "channel", method: "post"},
		{method: "post", delay: 3 * time.Second},
		{channel: "channel", method: "post"},
		{channel: "channel", method: "post"},
	}
	if err != nil || result.attempt.state != pacedSucceeded || result.attempts != 3 || calls != 3 || !reflect.DeepEqual(p.records, want) {
		t.Fatalf("result=%+v error=%v calls=%d records=%+v", result, err, calls, p.records)
	}
}

func TestPacedCallUncertainWritesNeverRetry(t *testing.T) {
	for _, mode := range []string{"lost reply", "unknown nil error", "success with error"} {
		t.Run(mode, func(t *testing.T) {
			p := &recordingAdmission{}
			calls := 0
			lost := errors.New("response lost")
			result, err := callPaced(context.Background(), p, "channel", "post", pacedWrite, 4, func(context.Context) (pacedAttempt, error) {
				calls++
				if calls > 1 {
					return pacedAttempt{state: pacedSucceeded}, nil
				}
				switch mode {
				case "unknown nil error":
					return pacedAttempt{}, nil
				case "success with error":
					return pacedAttempt{state: pacedSucceeded}, lost
				default:
					return pacedAttempt{state: pacedUncertain}, lost
				}
			})
			wantErr := lost
			if mode == "unknown nil error" {
				wantErr = errPacedUncertain
			}
			if !errors.Is(err, wantErr) || result.attempt.state != pacedUncertain || result.attempts != 1 || calls != 1 || len(p.records) != 1 {
				t.Fatalf("uncertain write result=%+v error=%v calls=%d admissions=%d", result, err, calls, len(p.records))
			}
		})
	}
}

func TestPacedCallReadsCanRetryAndAttemptsAreBounded(t *testing.T) {
	for _, kind := range []pacedCallKind{pacedRead, pacedWrite} {
		for _, succeeds := range []bool{false, true} {
			p := &recordingAdmission{}
			calls := 0
			transient := errors.New("failed attempt")
			result, err := callPaced(context.Background(), p, "", "history", kind, 2, func(context.Context) (pacedAttempt, error) {
				calls++
				if succeeds && calls == 2 {
					return pacedAttempt{state: pacedSucceeded}, nil
				}
				state := pacedUncertain
				if kind == pacedWrite {
					state = pacedNotApplied
				}
				return pacedAttempt{state: state}, transient
			})
			if result.attempts != 2 || calls != 2 || len(p.records) != 2 || (succeeds && err != nil) || (!succeeds && !errors.Is(err, transient)) {
				t.Fatalf("kind=%v succeeds=%v result=%+v error=%v admissions=%v", kind, succeeds, result, err, p.records)
			}
			for _, record := range p.records {
				if record.channel != "" || record.method != "history" {
					t.Fatal("read/method keys changed")
				}
			}
		}
	}
}

func TestPacedCallIndependentChannelsKeepPostSpacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(time.Second)
		start := time.Now()
		callback := func(context.Context) (pacedAttempt, error) { return pacedAttempt{state: pacedSucceeded}, nil }
		for _, channel := range []string{"a", "b"} {
			if _, err := callPaced(context.Background(), p, channel, "post", pacedWrite, 1, callback); err != nil {
				t.Fatal(err)
			}
			if !time.Now().Equal(start) {
				t.Fatal("independent channel was delayed")
			}
		}
		if _, err := callPaced(context.Background(), p, "a", "post", pacedWrite, 1, callback); err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed != time.Second {
			t.Fatalf("same-channel spacing=%v", elapsed)
		}
	})
}

func TestPacedCallRateLimitDelaysSharedMethodBeforeRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(time.Second)
		start := time.Now()
		calls := make(chan time.Time, 3)
		finished := make(chan struct{}, 2)
		go func() {
			attempt := 0
			_, err := callPaced(context.Background(), p, "a", "post", pacedWrite, 2, func(context.Context) (pacedAttempt, error) {
				attempt++
				calls <- time.Now()
				if attempt == 1 {
					return pacedAttempt{state: pacedRateLimited, retryAfter: 5 * time.Second}, nil
				}
				return pacedAttempt{state: pacedSucceeded}, nil
			})
			if err != nil {
				t.Error(err)
			}
			finished <- struct{}{}
		}()
		synctest.Wait()
		if len(calls) != 1 || !((<-calls).Equal(start)) {
			t.Fatal("missing initial call")
		}
		go func() {
			_, err := callPaced(context.Background(), p, "b", "post", pacedWrite, 1, func(context.Context) (pacedAttempt, error) {
				calls <- time.Now()
				return pacedAttempt{state: pacedSucceeded}, nil
			})
			if err != nil {
				t.Error(err)
			}
			finished <- struct{}{}
		}()
		synctest.Wait()
		if _, err := callPaced(context.Background(), p, "", "edit", pacedWrite, 1, func(context.Context) (pacedAttempt, error) { return pacedAttempt{state: pacedSucceeded}, nil }); err != nil {
			t.Fatal(err)
		}
		if !time.Now().Equal(start) {
			t.Fatal("unrelated method delayed")
		}
		time.Sleep(5*time.Second - time.Nanosecond)
		synctest.Wait()
		if len(calls) != 0 || len(finished) != 0 {
			t.Fatal("method admitted a retry or another channel before Retry-After")
		}
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		if len(calls) != 2 || len(finished) != 2 {
			t.Fatal("calls did not resume at method deadline")
		}
		for range 2 {
			if got := <-calls; !got.Equal(start.Add(5 * time.Second)) {
				t.Fatalf("call at %v", got)
			}
		}
	})
}

func TestPacedCallLastRateLimitStillDelaysOtherCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPacer(time.Second)
		start := time.Now()
		result, err := callPaced(context.Background(), p, "a", "post", pacedWrite, 1, func(context.Context) (pacedAttempt, error) {
			return pacedAttempt{state: pacedRateLimited, retryAfter: 3 * time.Second}, nil
		})
		if err != errPacedRateLimited || result.attempts != 1 {
			t.Fatalf("exhausted rate limit = %+v, %v", result, err)
		}
		_, err = callPaced(context.Background(), p, "b", "post", pacedWrite, 1, func(context.Context) (pacedAttempt, error) {
			if time.Since(start) != 3*time.Second {
				t.Error("another caller bypassed the final attempt's method delay")
			}
			return pacedAttempt{state: pacedSucceeded}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

func TestPacedCallCancellationAndAdmissionFailureInvokeNoCallback(t *testing.T) {
	for _, mode := range []string{"before admission", "admission error", "after admission"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := &recordingAdmission{}
			admissionErr := errors.New("admission refused")
			wantErr := error(context.Canceled)
			switch mode {
			case "before admission":
				cancel()
			case "admission error":
				p.waitError = admissionErr
				wantErr = admissionErr
			case "after admission":
				p.afterWait = cancel
			}
			result, err := callPaced(ctx, p, "channel", "post", pacedWrite, 3, func(context.Context) (pacedAttempt, error) {
				t.Error("callback invoked without uncanceled successful admission")
				return pacedAttempt{state: pacedSucceeded}, nil
			})
			if !errors.Is(err, wantErr) || result.attempts != 0 || (mode == "before admission" && len(p.records) != 0) {
				t.Fatalf("result=%+v error=%v admissions=%v", result, err, p.records)
			}
		})
	}
}

func TestPacedCallCancellationWhileWaitingStopsRetryLoop(t *testing.T) {
	for _, mode := range []string{"initial admission", "retry admission"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newPacer(time.Second)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if mode == "initial admission" {
					p.retryAfter("post", 5*time.Second)
				}
				var result pacedCallResult
				var err error
				calls := 0
				finished := false
				go func() {
					result, err = callPaced(ctx, p, "channel", "post", pacedWrite, 3, func(context.Context) (pacedAttempt, error) {
						calls++
						return pacedAttempt{state: pacedNotApplied}, nil
					})
					finished = true
				}()
				synctest.Wait()
				wantCalls := 0
				if mode == "retry admission" {
					wantCalls = 1
				}
				if finished || calls != wantCalls {
					t.Fatalf("did not wait: finished=%v calls=%d", finished, calls)
				}
				cancel()
				synctest.Wait()
				if !finished || !errors.Is(err, context.Canceled) || result.attempts != wantCalls || calls != wantCalls {
					t.Fatalf("canceled wait: finished=%v result=%+v error=%v calls=%d", finished, result, err, calls)
				}
				time.Sleep(10 * time.Second)
				synctest.Wait()
				if calls != wantCalls {
					t.Fatal("retry loop survived return")
				}
			})
		})
	}
}

func TestPacedCallRejectsInvalidOutcomesWithoutRetry(t *testing.T) {
	for _, attempt := range []pacedAttempt{{state: pacedCallState(255)}, {state: pacedRateLimited}, {state: pacedRateLimited, retryAfter: -time.Second}} {
		p := &recordingAdmission{}
		calls := 0
		result, err := callPaced(context.Background(), p, "channel", "post", pacedWrite, 3, func(context.Context) (pacedAttempt, error) {
			calls++
			return attempt, nil
		})
		if err != errPacedInvalid || result.attempts != 1 || calls != 1 || len(p.records) != 1 {
			t.Fatalf("invalid outcome: result=%+v error=%v calls=%d admissions=%+v", result, err, calls, p.records)
		}
	}
}

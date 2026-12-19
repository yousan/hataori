package slack

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// These are normalized executor inputs and outcomes, not captured Slack
// responses: the executor decodes nothing from the service.

type lampWriteRecorder struct {
	writes  []lampIntent
	outcome func(call int, intent lampIntent) (lampOutcome, error)
}

func (r *lampWriteRecorder) write(_ context.Context, intent lampIntent) (lampOutcome, error) {
	r.writes = append(r.writes, intent)
	return r.outcome(len(r.writes), intent)
}

func lampApplied(_ int, intent lampIntent) (lampOutcome, error) {
	return lampOutcome{intent: intent, state: lampOutcomeApplied}, nil
}

func ownLamps(statuses ...surface.Status) []lampObservation {
	var observed []lampObservation
	for _, status := range statuses {
		observed = append(observed, lampObservation{Message: lampTestMessage, Status: status, Owned: true})
	}
	return observed
}

func lampAdd(status surface.Status) lampIntent {
	return lampIntent{Message: lampTestMessage, Status: status, Add: true}
}

func lampRemove(status surface.Status) lampIntent {
	return lampIntent{Message: lampTestMessage, Status: status}
}

func runLamps(t *testing.T, ctx context.Context, recorder *lampWriteRecorder, maxAttempts int, desired surface.Status, observed []lampObservation) (*recordingAdmission, lampReport, error) {
	t.Helper()
	admission := &recordingAdmission{}
	report, err := applyLamps(ctx, lampExecution{admission: admission, maxAttempts: maxAttempts, write: recorder.write}, lampTestMessage, desired, observed)
	return admission, report, err
}

func checkLampReport(t *testing.T, got lampReport, confirmed, unconfirmed []lampIntent) {
	t.Helper()
	if !reflect.DeepEqual(got.confirmed, confirmed) || !reflect.DeepEqual(got.unconfirmed, unconfirmed) {
		t.Fatalf("report = confirmed %+v, unconfirmed %+v; want %+v, %+v", got.confirmed, got.unconfirmed, confirmed, unconfirmed)
	}
}

func TestLampExecutorConfirmsReplacementBeforeRemoval(t *testing.T) {
	recorder := &lampWriteRecorder{outcome: lampApplied}
	admission, report, err := runLamps(t, context.Background(), recorder, 1, surface.Done, ownLamps(surface.Working, surface.Waiting))
	if err != nil {
		t.Fatal(err)
	}
	want := []lampIntent{lampAdd(surface.Done), lampRemove(surface.Working), lampRemove(surface.Waiting)}
	if !reflect.DeepEqual(recorder.writes, want) {
		t.Fatalf("writes = %+v, want %+v", recorder.writes, want)
	}
	checkLampReport(t, report, want, nil)
	wantAdmissions := []pacedAdmissionRecord{{method: lampAddMethod}, {method: lampRemoveMethod}, {method: lampRemoveMethod}}
	if !reflect.DeepEqual(admission.records, wantAdmissions) {
		t.Fatalf("admissions = %+v, want %+v", admission.records, wantAdmissions)
	}
}

func TestLampExecutorNoStatusRemovesOnlyNamedOwnLamps(t *testing.T) {
	other := lampTestMessage
	other.ID = "other-message"
	observed := []lampObservation{
		{Message: lampTestMessage, Status: surface.Working, Owned: true},
		{Message: lampTestMessage, Status: surface.Done},                    // another person's lamp
		{Message: lampTestMessage, Status: surface.Status(99), Owned: true}, // unrelated reaction
		{Message: other, Status: surface.Failed, Owned: true},               // another message
	}
	recorder := &lampWriteRecorder{outcome: lampApplied}
	_, report, err := runLamps(t, context.Background(), recorder, 1, surface.NoStatus, observed)
	if err != nil {
		t.Fatal(err)
	}
	want := []lampIntent{lampRemove(surface.Working)}
	if !reflect.DeepEqual(recorder.writes, want) {
		t.Fatalf("writes = %+v, want %+v", recorder.writes, want)
	}
	checkLampReport(t, report, want, nil)
}

func TestLampExecutorAcceptsMatchingAlreadyOutcomes(t *testing.T) {
	recorder := &lampWriteRecorder{outcome: func(_ int, intent lampIntent) (lampOutcome, error) {
		state := lampOutcomeAlreadyAbsent
		if intent.Add {
			state = lampOutcomeAlreadyPresent
		}
		return lampOutcome{intent: intent, state: state}, nil
	}}
	_, report, err := runLamps(t, context.Background(), recorder, 1, surface.Failed, ownLamps(surface.Working))
	if err != nil {
		t.Fatal(err)
	}
	checkLampReport(t, report, []lampIntent{lampAdd(surface.Failed), lampRemove(surface.Working)}, nil)
}

func TestLampExecutorAddThatIsNotConfirmedStopsBeforeRemoval(t *testing.T) {
	other := lampTestMessage
	other.Conv.Thread = "other-thread"
	failure := errors.New("confirmed failure")
	for _, tc := range []struct {
		name    string
		outcome lampOutcome
		bind    bool
		err     error
		want    error
	}{
		{name: "uncertain", bind: true, outcome: lampOutcome{state: lampOutcomeUncertain}, want: errPacedUncertain},
		{name: "unknown state", bind: true, outcome: lampOutcome{state: lampOutcomeState(200)}, want: errPacedUncertain},
		{name: "applied with error", bind: true, outcome: lampOutcome{state: lampOutcomeApplied}, err: failure, want: failure},
		{name: "not applied", bind: true, outcome: lampOutcome{state: lampOutcomeNotApplied}, err: failure, want: failure},
		{name: "rate limited", bind: true, outcome: lampOutcome{state: lampOutcomeRateLimited, retryAfter: time.Second}, want: errPacedRateLimited},
		{name: "already absent for an add", bind: true, outcome: lampOutcome{state: lampOutcomeAlreadyAbsent}, want: errLampMismatch},
		{name: "wrong message", outcome: lampOutcome{intent: lampIntent{Message: other, Status: surface.Done, Add: true}, state: lampOutcomeApplied}, want: errLampMismatch},
		{name: "wrong status", outcome: lampOutcome{intent: lampAdd(surface.Waiting), state: lampOutcomeApplied}, want: errLampMismatch},
		{name: "wrong action", outcome: lampOutcome{intent: lampRemove(surface.Done), state: lampOutcomeApplied}, want: errLampMismatch},
		{name: "empty evidence", outcome: lampOutcome{intent: lampIntent{}, state: lampOutcomeApplied}, want: errLampMismatch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &lampWriteRecorder{outcome: func(_ int, intent lampIntent) (lampOutcome, error) {
				outcome := tc.outcome
				if tc.bind {
					outcome.intent = intent
				}
				return outcome, tc.err
			}}
			_, report, err := runLamps(t, context.Background(), recorder, 1, surface.Done, ownLamps(surface.Working))
			if !errors.Is(err, errLampIncomplete) || !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v and %v", err, errLampIncomplete, tc.want)
			}
			if want := []lampIntent{lampAdd(surface.Done)}; !reflect.DeepEqual(recorder.writes, want) {
				t.Fatalf("writes = %+v, want only %+v", recorder.writes, want)
			}
			checkLampReport(t, report, nil, []lampIntent{lampAdd(surface.Done), lampRemove(surface.Working)})
		})
	}
}

func TestLampExecutorCancellationStopsBeforeRemoval(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	recorder := &lampWriteRecorder{outcome: func(_ int, intent lampIntent) (lampOutcome, error) {
		cancel()
		return lampOutcome{intent: intent, state: lampOutcomeApplied}, nil
	}}
	_, report, err := runLamps(t, ctx, recorder, 1, surface.Done, ownLamps(surface.Working))
	if !errors.Is(err, errLampIncomplete) || !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want incomplete and canceled", err)
	}
	if want := []lampIntent{lampAdd(surface.Done)}; !reflect.DeepEqual(recorder.writes, want) {
		t.Fatalf("writes = %+v, want %+v", recorder.writes, want)
	}
	checkLampReport(t, report, []lampIntent{lampAdd(surface.Done)}, []lampIntent{lampRemove(surface.Working)})

	recorder = &lampWriteRecorder{outcome: lampApplied}
	admission, report, err := runLamps(t, ctx, recorder, 1, surface.Done, ownLamps(surface.Working))
	if !errors.Is(err, context.Canceled) || len(recorder.writes) != 0 || len(admission.records) != 0 {
		t.Fatalf("done context: error %v, writes %+v, admissions %+v", err, recorder.writes, admission.records)
	}
	checkLampReport(t, report, nil, []lampIntent{lampAdd(surface.Done), lampRemove(surface.Working)})
}

func TestLampExecutorPartialRemovalReportsIncompleteWork(t *testing.T) {
	recorder := &lampWriteRecorder{outcome: func(call int, intent lampIntent) (lampOutcome, error) {
		if call == 3 {
			return lampOutcome{intent: intent}, nil
		}
		return lampOutcome{intent: intent, state: lampOutcomeApplied}, nil
	}}
	observed := ownLamps(surface.Working, surface.Waiting, surface.Failed)
	_, report, err := runLamps(t, context.Background(), recorder, 3, surface.Done, observed)
	if !errors.Is(err, errLampIncomplete) || !errors.Is(err, errPacedUncertain) {
		t.Fatalf("error = %v, want incomplete and uncertain", err)
	}
	// The uncertain removal is not retried and stops the remaining removal.
	wantWrites := []lampIntent{lampAdd(surface.Done), lampRemove(surface.Working), lampRemove(surface.Waiting)}
	if !reflect.DeepEqual(recorder.writes, wantWrites) {
		t.Fatalf("writes = %+v, want %+v", recorder.writes, wantWrites)
	}
	checkLampReport(t, report, wantWrites[:2], []lampIntent{lampRemove(surface.Waiting), lampRemove(surface.Failed)})

	// Nothing is cached: the same stale observation plans the full change
	// again, and only a new observation narrows it to the remaining work.
	recorder = &lampWriteRecorder{outcome: lampApplied}
	if _, _, err := runLamps(t, context.Background(), recorder, 1, surface.Done, observed); err != nil {
		t.Fatal(err)
	}
	if want := []lampIntent{lampAdd(surface.Done), lampRemove(surface.Working), lampRemove(surface.Waiting), lampRemove(surface.Failed)}; !reflect.DeepEqual(recorder.writes, want) {
		t.Fatalf("stale observation writes = %+v, want %+v", recorder.writes, want)
	}
	recorder = &lampWriteRecorder{outcome: lampApplied}
	if _, _, err := runLamps(t, context.Background(), recorder, 1, surface.Done, ownLamps(surface.Done, surface.Waiting, surface.Failed)); err != nil {
		t.Fatal(err)
	}
	if want := []lampIntent{lampRemove(surface.Waiting), lampRemove(surface.Failed)}; !reflect.DeepEqual(recorder.writes, want) {
		t.Fatalf("new observation writes = %+v, want %+v", recorder.writes, want)
	}
}

func TestLampExecutorRetriesOnlyConfirmedRejections(t *testing.T) {
	recorder := &lampWriteRecorder{outcome: func(call int, intent lampIntent) (lampOutcome, error) {
		switch call {
		case 1:
			return lampOutcome{intent: intent, state: lampOutcomeRateLimited, retryAfter: 2 * time.Second}, nil
		case 2:
			return lampOutcome{intent: intent, state: lampOutcomeNotApplied}, nil
		}
		return lampOutcome{intent: intent, state: lampOutcomeApplied}, nil
	}}
	admission, report, err := runLamps(t, context.Background(), recorder, 3, surface.Waiting, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkLampReport(t, report, []lampIntent{lampAdd(surface.Waiting)}, nil)
	wantAdmissions := []pacedAdmissionRecord{{method: lampAddMethod}, {method: lampAddMethod, delay: 2 * time.Second}, {method: lampAddMethod}, {method: lampAddMethod}}
	if !reflect.DeepEqual(admission.records, wantAdmissions) {
		t.Fatalf("admissions = %+v, want %+v", admission.records, wantAdmissions)
	}

	for _, outcome := range []lampOutcome{{state: lampOutcomeUncertain}, {intent: lampAdd(surface.Done), state: lampOutcomeApplied}} {
		recorder = &lampWriteRecorder{outcome: func(_ int, intent lampIntent) (lampOutcome, error) {
			if outcome.intent == (lampIntent{}) {
				return lampOutcome{intent: intent, state: outcome.state}, nil
			}
			return outcome, nil
		}}
		_, _, err = runLamps(t, context.Background(), recorder, 3, surface.Waiting, nil)
		if !errors.Is(err, errLampIncomplete) || len(recorder.writes) != 1 {
			t.Fatalf("outcome %+v: error %v after %d writes, want one unretried write", outcome, err, len(recorder.writes))
		}
	}
}

func TestLampExecutorRejectsInvalidInputWithoutWrites(t *testing.T) {
	recorder := &lampWriteRecorder{outcome: lampApplied}
	admission := &recordingAdmission{}
	for _, tc := range []struct {
		exec    lampExecution
		message surface.MessageRef
		desired surface.Status
	}{
		{exec: lampExecution{maxAttempts: 1, write: recorder.write}, message: lampTestMessage, desired: surface.Done},
		{exec: lampExecution{admission: admission, write: recorder.write}, message: lampTestMessage, desired: surface.Done},
		{exec: lampExecution{admission: admission, maxAttempts: 1}, message: lampTestMessage, desired: surface.Done},
		{exec: lampExecution{admission: admission, maxAttempts: 1, write: recorder.write}, desired: surface.Done},
		{exec: lampExecution{admission: admission, maxAttempts: 1, write: recorder.write}, message: lampTestMessage, desired: surface.Status(99)},
	} {
		if _, err := applyLamps(context.Background(), tc.exec, tc.message, tc.desired, nil); err == nil {
			t.Fatalf("%+v: no error", tc)
		}
	}
	if len(recorder.writes) != 0 || len(admission.records) != 0 {
		t.Fatalf("writes %+v, admissions %+v; want none", recorder.writes, admission.records)
	}
}

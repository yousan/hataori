package slack

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

type lampOutcomeState uint8

const (
	// The zero value is uncertain, so an outcome nobody filled in claims nothing.
	lampOutcomeUncertain lampOutcomeState = iota
	// lampOutcomeApplied confirms this call added or removed the own lamp.
	lampOutcomeApplied
	// lampOutcomeAlreadyPresent confirms an add found the own lamp already there.
	lampOutcomeAlreadyPresent
	// lampOutcomeAlreadyAbsent confirms a removal found the own lamp already gone.
	lampOutcomeAlreadyAbsent
	// lampOutcomeNotApplied confirms the call was rejected without any effect.
	lampOutcomeNotApplied
	// lampOutcomeRateLimited confirms a rejection without effect, with a
	// positive retryAfter.
	lampOutcomeRateLimited
)

// Method keys for pacing. Reactions have no channel post spacing.
const (
	lampAddMethod    = "reactions.add"
	lampRemoveMethod = "reactions.remove"
)

// lampOutcome is normalized evidence for one own-reaction write, not a Slack
// payload. Intent names the exact message, status and action the evidence is
// about; an outcome for anything other than the requested intent is not
// evidence for it.
type lampOutcome struct {
	intent     lampIntent
	state      lampOutcomeState
	retryAfter time.Duration
}

// lampExecution supplies the write seam and the pacing contract. Write performs
// one add or removal of the own reaction named by its intent; it must return
// normally and honor ctx when blocking. Admission and attempts are passed to
// callPaced: only confirmed non-applied or rate-limited writes are retried.
type lampExecution struct {
	admission   pacedAdmission
	maxAttempts int
	write       func(context.Context, lampIntent) (lampOutcome, error)
}

// lampReport says which planned writes were confirmed, in plan order, and which
// were not. Unconfirmed starts with the write that stopped the plan, if any,
// followed by every write not attempted. A report with unconfirmed writes is
// incomplete; nothing here is remembered for a later call.
type lampReport struct {
	confirmed   []lampIntent
	unconfirmed []lampIntent
}

var (
	errLampInvalid    = errors.New("slack: lamp execution needs pacing, a positive attempt limit and a write callback")
	errLampMismatch   = errors.New("slack: lamp outcome is for another message, status or action; reconciliation required")
	errLampIncomplete = errors.New("slack: lamp plan was not fully applied; observe again before another attempt")
)

// applyLamps plans from the supplied observation and executes the plan through
// exec. Every call needs a fresh observation: no success from an earlier call
// is cached or assumed. The planner orders a replacement add before removals,
// and only own lamps of message named by the observation are ever removed.
//
// Each write must be confirmed (applied, or already present for an add, or
// already absent for a removal) before the next one starts. An add failure,
// cancellation, mismatch or uncertain outcome stops the plan before any
// removal; a removal failure stops the remaining removals. Either way the
// returned error wraps errLampIncomplete and the cause. Uncertain writes are
// never retried.
//
// Invalid input or a context already done performs no write.
func applyLamps(ctx context.Context, exec lampExecution, message surface.MessageRef, desired surface.Status, observed []lampObservation) (lampReport, error) {
	if exec.admission == nil || exec.maxAttempts <= 0 || exec.write == nil {
		return lampReport{}, errLampInvalid
	}
	plan, err := planLamps(message, desired, observed)
	if err != nil {
		return lampReport{}, err
	}
	if err := ctx.Err(); err != nil {
		return lampReport{unconfirmed: plan}, fmt.Errorf("%w: %w", errLampIncomplete, err)
	}
	var report lampReport
	for i, intent := range plan {
		if err := applyLamp(ctx, exec, intent); err != nil {
			report.unconfirmed = plan[i:]
			return report, fmt.Errorf("%w: %w", errLampIncomplete, err)
		}
		report.confirmed = append(report.confirmed, intent)
	}
	return report, nil
}

// applyLamp confirms one write. A mismatched or contradictory outcome is
// treated as uncertain so callPaced never retries it.
func applyLamp(ctx context.Context, exec lampExecution, intent lampIntent) error {
	method := lampRemoveMethod
	if intent.Add {
		method = lampAddMethod
	}
	_, err := callPaced(ctx, exec.admission, "", method, pacedWrite, exec.maxAttempts, func(ctx context.Context) (pacedAttempt, error) {
		outcome, err := exec.write(ctx, intent)
		if outcome.intent != intent {
			return pacedAttempt{state: pacedUncertain}, errors.Join(errLampMismatch, err)
		}
		switch outcome.state {
		case lampOutcomeApplied:
			return pacedAttempt{state: pacedSucceeded}, err
		case lampOutcomeAlreadyPresent, lampOutcomeAlreadyAbsent:
			if (outcome.state == lampOutcomeAlreadyPresent) != intent.Add {
				return pacedAttempt{state: pacedUncertain}, errors.Join(errLampMismatch, err)
			}
			return pacedAttempt{state: pacedSucceeded}, err
		case lampOutcomeNotApplied:
			return pacedAttempt{state: pacedNotApplied}, err
		case lampOutcomeRateLimited:
			return pacedAttempt{state: pacedRateLimited, retryAfter: outcome.retryAfter}, err
		default:
			return pacedAttempt{state: pacedUncertain}, err
		}
	})
	return err
}

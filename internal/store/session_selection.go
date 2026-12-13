package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// sessionSelectionMigration is deliberately not registered yet. The shared
// model-control authority/dispatcher and runner admission seams must be
// integrated before this journal can be exposed (issue #1232).
var sessionSelectionMigration = Migration{Name: "session selection intents", Up: execAll(
	`CREATE TABLE session_selections (
  session_id INTEGER PRIMARY KEY REFERENCES sessions(id),
  revision INTEGER NOT NULL CHECK(revision > 0),
  record TEXT NOT NULL
 )`,
	`CREATE TABLE session_selection_attempts (
  session_id INTEGER NOT NULL REFERENCES sessions(id),
  attempt TEXT NOT NULL,
  revision INTEGER NOT NULL,
  PRIMARY KEY(session_id, attempt)
 )`,
	`CREATE TABLE session_selection_history (
  session_id INTEGER NOT NULL REFERENCES sessions(id),
  revision INTEGER NOT NULL,
  record TEXT NOT NULL,
  PRIMARY KEY(session_id, revision)
 )`,
	`CREATE TABLE session_selection_receipts (
  session_id INTEGER NOT NULL REFERENCES sessions(id),
  actor TEXT NOT NULL,
  key TEXT NOT NULL,
  payload TEXT NOT NULL,
  receipt TEXT NOT NULL,
  PRIMARY KEY(session_id,actor,key)
 )`,
)}

var (
	ErrSelectionConflict = errors.New("session selection revision or request conflict")
	ErrSelectionInvalid  = errors.New("invalid session selection operation")
	ErrSelectionBusy     = errors.New("session selection cannot apply at this boundary")
)

// SelectionBinding is a persisted comparison tuple, never a grant. The core
// must obtain it through the shared model-control checker and adapter validator
// on every operation, including receipt replay and recovery. Authority, Config,
// Capability and Target are monotonic binding revisions, not hashes of values
// that can disappear and return. Target includes execution platform/protocol.
// Native is the conversation, not the replaceable process generation.
type SelectionBinding struct {
	Session, Thread                              int64
	Scope, Agent, Native                         string
	Actor, Authority, Config, Capability, Target string
}

func (b SelectionBinding) valid() bool {
	return b.Session > 0 && b.Thread > 0 && b.Scope != "" && b.Agent != "" && b.Native != "" &&
		b.Actor != "" && b.Authority != "" && b.Config != "" && b.Capability != "" && b.Target != ""
}

// SelectionPair contains exact names already resolved by the shared validator.
// Empty actual values remain unknown; this journal does not infer defaults.
type SelectionPair struct{ Model, Effort string }

// SelectionOverride uses empty fields for inheritance. This is only the
// session's explicit choice; ordinary/supervisor default storage is elsewhere.
type SelectionOverride struct{ Model, Effort string }

type SelectionIntent struct {
	Key       string
	Binding   SelectionBinding
	Overrides SelectionOverride
	Requested SelectionPair
	Source    string
	When      string
	State     string // pending, applying, unknown, applied, failed, cancelled, invalidated
	Reason    string
	// Attempt is assigned before native I/O, committed, and never replayed.
	Attempt           string
	StartedGeneration string
	OutcomeEvidence   string
	ReconciledBy      SelectionBinding
}

type SelectionActual struct {
	Pair                                                              SelectionPair
	Native, Generation, Adapter, Capability, Target, Source, Evidence string
	Revision                                                          int64
}

// SessionSelection separates the latest intent from the last verified actual
// pair and applied overrides. Cancelling/invalidating an intent does not
// rewrite actual history or erase an existing explicit same-session selection.
type SessionSelection struct {
	Session, Revision int64
	Intent            *SelectionIntent
	Overrides         SelectionOverride
	Actual            *SelectionActual
}

// BlocksInput includes unknown application: allowing a new turn there would
// deliver it under an unacknowledged selection. Exact open-request answers and
// durable deferred management input need the existing authority paths instead.
func (s SessionSelection) BlocksInput() bool {
	return s.Intent != nil && (s.Intent.State == "pending" || s.Intent.State == "applying" || s.Intent.State == "unknown")
}

type selectionQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func ReadSessionSelection(ctx context.Context, q selectionQuery, session int64) (SessionSelection, error) {
	s := SessionSelection{Session: session}
	var raw string
	err := q.QueryRowContext(ctx, `SELECT record FROM session_selections WHERE session_id=?`, session).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	err = json.Unmarshal([]byte(raw), &s)
	return s, err
}

// SelectionChange is a request, not an authorization context. Nil fields retain
// the requested override; a pointer to empty explicitly clears it. The core
// resolves inheritance and validates the complete result before calling here.
type SelectionChange struct {
	Key           string
	Expected      int64
	Replace       bool
	Model, Effort *string
	When          string
}

// SelectionResolved is supplied by trusted integration code AFTER current
// authority and the common adapter validator have succeeded. Never deserialize
// it from a frontend. No public control operation accepts this type.
type SelectionResolved struct {
	Binding SelectionBinding
	Pair    SelectionPair
	Source  string
}

// SelectionBoundary must be observed under the runner's delivery/turn lock.
// Known includes authoritative native turn attribution and host attachment
// observation. Zero values refuse. The transaction checks durable work too.
type SelectionBoundary struct {
	Known, Detached, Quiescent bool
	Native, Generation         string
}

func (tx *Tx) selectionCurrent(ctx context.Context, b SelectionBinding) error {
	var matches bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions s JOIN threads t ON t.id=s.thread_id
  WHERE s.id=? AND s.thread_id=? AND t.scope=? AND s.agent=? AND s.agent_session_id=?
  AND s.state NOT IN ('closed','removed','failed') AND t.state NOT IN ('closed','removed')
  AND NOT EXISTS(SELECT 1 FROM sessions n WHERE n.thread_id=s.thread_id AND n.id>s.id))`,
		b.Session, b.Thread, b.Scope, b.Agent, b.Native).Scan(&matches)
	if err != nil {
		return err
	}
	if !matches {
		return ErrSelectionConflict
	}
	return nil
}

func (tx *Tx) selectionIdle(ctx context.Context, b SelectionBinding, boundary SelectionBoundary) (bool, error) {
	if !boundary.Known || !boundary.Detached || !boundary.Quiescent || boundary.Native != b.Native || boundary.Generation == "" {
		return false, nil
	}
	var idle bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions s WHERE s.id=? AND s.state='idle'
  AND s.launch=0 AND s.first_input='' AND s.set_aside IS NULL
  AND NOT EXISTS(SELECT 1 FROM turns WHERE session_id=s.id AND ended_at IS NULL)
  AND coalesce((SELECT background FROM turns WHERE session_id=s.id ORDER BY id DESC LIMIT 1),0)=0
  AND NOT EXISTS(SELECT 1 FROM requests WHERE session_id=s.id AND state='open')
  AND NOT EXISTS(SELECT 1 FROM pending_inputs WHERE session_id=s.id))`, b.Session).Scan(&idle)
	return idle, err
}

func (tx *Tx) saveSelection(ctx context.Context, s *SessionSelection) error {
	if s.Revision == math.MaxInt64 {
		return ErrSelectionConflict
	}
	previous := s.Revision
	if previous > 0 {
		var old string
		if err := tx.QueryRowContext(ctx, `SELECT record FROM session_selections WHERE session_id=? AND revision=?`, s.Session, previous).Scan(&old); err != nil {
			return err
		}
		unchanged, err := json.Marshal(s)
		if err != nil {
			return err
		}
		if string(unchanged) == old {
			return nil
		}
	}
	s.Revision++
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO session_selections(session_id,revision,record) VALUES(?,?,?)
  ON CONFLICT(session_id) DO UPDATE SET revision=excluded.revision,record=excluded.record WHERE session_selections.revision=?`, s.Session, s.Revision, string(raw), previous)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrSelectionConflict
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO session_selection_history(session_id,revision,record) VALUES(?,?,?)`, s.Session, s.Revision, string(raw))
	return err
}

// RequestSessionSelection commits only an intent. Callers must serialize this
// transaction with Send/Answer admission and runner delivery. No native I/O,
// launch, stop, session relabelling or default mutation occurs here. A returned
// receipt is meaningful only after the enclosing transaction commits.
func (tx *Tx) RequestSessionSelection(ctx context.Context, change SelectionChange, resolved SelectionResolved, boundary SelectionBoundary) (SessionSelection, error) {
	b := resolved.Binding
	if !b.valid() || change.Key == "" || change.Expected < 0 || (change.Model == nil && change.Effort == nil) || resolved.Pair.Model == "" || resolved.Pair.Effort == "" || resolved.Source == "" {
		return SessionSelection{}, ErrSelectionInvalid
	}
	if change.When == "" {
		change.When = "idle"
	}
	if change.When != "idle" && change.When != "refuse" {
		return SessionSelection{}, ErrSelectionInvalid
	}
	// The original request, including its expected revisions, is immutable.
	payload, err := json.Marshal(struct {
		Change   SelectionChange
		Resolved SelectionResolved
	}{change, resolved})
	if err != nil {
		return SessionSelection{}, err
	}
	var oldPayload, receipt string
	err = tx.QueryRowContext(ctx, `SELECT payload,receipt FROM session_selection_receipts WHERE session_id=? AND actor=? AND key=?`, b.Session, b.Actor, change.Key).Scan(&oldPayload, &receipt)
	if err == nil {
		if oldPayload != string(payload) {
			return SessionSelection{}, ErrSelectionConflict
		}
		if err = tx.selectionCurrent(ctx, b); err != nil {
			return SessionSelection{}, err
		}
		var old SessionSelection
		err = json.Unmarshal([]byte(receipt), &old)
		return old, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return SessionSelection{}, err
	}
	if err = tx.selectionCurrent(ctx, b); err != nil {
		return SessionSelection{}, err
	}
	s, err := ReadSessionSelection(ctx, tx, b.Session)
	if err != nil {
		return s, err
	}
	if s.Revision != change.Expected {
		return s, ErrSelectionConflict
	}
	if s.Actual != nil && (s.Actual.Native != b.Native || s.Actual.Adapter != b.Agent) {
		return s, ErrSelectionConflict
	}
	if s.BlocksInput() && (!change.Replace || s.Intent.State != "pending") {
		return s, ErrSelectionConflict
	}
	overrides := s.Overrides
	if s.Intent != nil && s.Intent.State == "pending" {
		overrides = s.Intent.Overrides
	}
	if change.Model != nil {
		overrides.Model = *change.Model
	}
	if change.Effort != nil {
		overrides.Effort = *change.Effort
	}
	if overrides.Model != "" && overrides.Model != resolved.Pair.Model || overrides.Effort != "" && overrides.Effort != resolved.Pair.Effort {
		return s, ErrSelectionInvalid
	}
	idle, err := tx.selectionIdle(ctx, b, boundary)
	if err != nil {
		return s, err
	}
	if !idle && change.When == "refuse" {
		return s, ErrSelectionBusy
	}
	reason := "awaiting verified idle boundary"
	if idle {
		reason = "awaiting application"
	}
	s.Intent = &SelectionIntent{Key: change.Key, Binding: b, Overrides: overrides, Requested: resolved.Pair, Source: resolved.Source, When: change.When, State: "pending", Reason: reason}
	if err = tx.saveSelection(ctx, &s); err != nil {
		return s, err
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return s, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO session_selection_receipts(session_id,actor,key,payload,receipt) VALUES(?,?,?,?,?)`, b.Session, b.Actor, change.Key, string(payload), string(raw))
	return s, err
}

// SelectionDispatch exists only for a newly committed application attempt.
// Integration must require this token AND successful transaction commit before
// native I/O. A saved invalidation returns no token, despite a nil storage error.
// This is a dispatch identity, never a replacement for the shared authority check.
type SelectionDispatch struct {
	session, revision int64
	attempt           string
}

func (d *SelectionDispatch) Identity() (session, revision int64, attempt string) {
	if d == nil {
		return 0, 0, ""
	}
	return d.session, d.revision, d.attempt
}

// BeginSessionSelection persists a single application attempt BEFORE any native
// side effect. Repeating it, including after reconnect, never authorizes replay.
// Call RecoverSessionSelection instead after a crash/ambiguous transport result.
func (tx *Tx) BeginSessionSelection(ctx context.Context, session, expected int64, current SelectionResolved, boundary SelectionBoundary, attempt string) (SessionSelection, *SelectionDispatch, error) {
	s, err := ReadSessionSelection(ctx, tx, session)
	if err != nil {
		return s, nil, err
	}
	if s.Revision != expected || s.Intent == nil || s.Intent.State != "pending" {
		return s, nil, ErrSelectionConflict
	}
	if attempt == "" {
		return s, nil, ErrSelectionInvalid
	}
	i := s.Intent
	if !current.Binding.valid() || i.Binding != current.Binding || i.Requested != current.Pair || i.Source != current.Source {
		i.State, i.Reason = "invalidated", "authority, configuration or capability binding changed"
		return s, nil, tx.saveSelection(ctx, &s)
	}
	if err = tx.selectionCurrent(ctx, i.Binding); errors.Is(err, ErrSelectionConflict) {
		i.State, i.Reason = "invalidated", "session closed, replaced or native identity changed"
		return s, nil, tx.saveSelection(ctx, &s)
	} else if err != nil {
		return s, nil, err
	}
	idle, err := tx.selectionIdle(ctx, i.Binding, boundary)
	if err != nil {
		return s, nil, err
	}
	if !idle {
		return s, nil, ErrSelectionBusy
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO session_selection_attempts(session_id,attempt,revision) VALUES(?,?,?) ON CONFLICT DO NOTHING`, session, attempt, s.Revision+1)
	if err != nil {
		return s, nil, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return s, nil, err
	}
	if count != 1 {
		return s, nil, ErrSelectionConflict
	}
	i.State, i.Reason, i.Attempt = "applying", "awaiting authoritative selection readback", attempt
	i.StartedGeneration = boundary.Generation
	if err := tx.saveSelection(ctx, &s); err != nil {
		return s, nil, err
	}
	return s, &SelectionDispatch{session: s.Session, revision: s.Revision, attempt: attempt}, nil
}

// CancelSessionSelection cancels only an unsent intent at its exact revision.
// Applying/unknown must be reconciled, since cancellation cannot undo native I/O.
// Current human authority must be checked by the shared checker before calling.
func (tx *Tx) CancelSessionSelection(ctx context.Context, session, expected int64) (SessionSelection, error) {
	s, err := ReadSessionSelection(ctx, tx, session)
	if err != nil {
		return s, err
	}
	if s.Revision != expected || s.Intent == nil || s.Intent.State != "pending" {
		return s, ErrSelectionConflict
	}
	s.Intent.State, s.Intent.Reason = "cancelled", "cancelled before application"
	return s, tx.saveSelection(ctx, &s)
}

// RecoverSessionSelection fences an ambiguous application; it never sends a
// native request. Repeated recovery keeps the same revision and attempt.
func (tx *Tx) RecoverSessionSelection(ctx context.Context, session int64) (SessionSelection, error) {
	s, err := ReadSessionSelection(ctx, tx, session)
	if err != nil {
		return s, err
	}
	if s.Intent == nil || s.Intent.State != "applying" {
		return s, nil
	}
	s.Intent.State, s.Intent.Reason = "unknown", "application may have occurred; authoritative reconciliation required"
	return s, tx.saveSelection(ctx, &s)
}

// SelectionEvidence is an adapter's authoritative readback of the EXACT native
// conversation/pair after Attempt, not launch flags, a UI label or local config.
// The integration must verify capture/protocol support and confinement first.
// A proved refusal may supply NotApplied and a nonempty reason instead; a
// timeout/EOF is not a proved refusal. No public operation accepts this type.
type SelectionEvidence struct {
	OriginGeneration, Target string
	Attempt                  string
	Actual                   SelectionActual
	NotApplied               bool
	NoEffectEvidence         string
	Reason                   string
}

func (tx *Tx) FinishSessionSelection(ctx context.Context, session, expected int64, current SelectionResolved, proof SelectionEvidence) (SessionSelection, error) {
	s, err := ReadSessionSelection(ctx, tx, session)
	if err != nil {
		return s, err
	}
	if s.Revision != expected || s.Intent == nil || (s.Intent.State != "applying" && s.Intent.State != "unknown") || proof.Attempt != s.Intent.Attempt {
		return s, ErrSelectionConflict
	}
	i := s.Intent
	if proof.OriginGeneration != i.StartedGeneration || proof.Target != i.Binding.Target {
		i.State, i.Reason = "unknown", "evidence does not bind the attempted process and execution target"
		return s, tx.saveSelection(ctx, &s)
	}
	if err = tx.selectionCurrent(ctx, i.Binding); err != nil && !errors.Is(err, ErrSelectionConflict) {
		return s, err
	}
	// A fresh authorized reconciler may retire the OLD attempt on positive
	// no-effect evidence despite changed authority/config revisions. It never
	// adopts the old grant or dispatches another native request. Identity must
	// still be the same current session/conversation.
	sameIdentity := current.Binding.valid() && current.Binding.Session == i.Binding.Session &&
		current.Binding.Thread == i.Binding.Thread && current.Binding.Scope == i.Binding.Scope &&
		current.Binding.Agent == i.Binding.Agent && current.Binding.Native == i.Binding.Native
	if proof.NotApplied && err == nil && sameIdentity {
		if proof.Reason == "" || proof.NoEffectEvidence == "" || proof.Actual != (SelectionActual{}) {
			return s, ErrSelectionInvalid
		}
		i.State, i.Reason = "failed", proof.Reason
		i.OutcomeEvidence, i.ReconciledBy = proof.NoEffectEvidence, current.Binding
		return s, tx.saveSelection(ctx, &s)
	}
	if err != nil || !sameIdentity {
		i.State, i.Reason = "unknown", "binding changed after application began; reconciliation required"
		return s, tx.saveSelection(ctx, &s)
	}
	if proof.NotApplied || proof.NoEffectEvidence != "" {
		return s, ErrSelectionInvalid
	}
	actual := proof.Actual
	if actual.Pair.Model == "" || actual.Pair.Effort == "" || actual.Native != i.Binding.Native || actual.Adapter != i.Binding.Agent ||
		actual.Capability != current.Binding.Capability || actual.Target != current.Binding.Target || actual.Generation == "" || actual.Source == "" || actual.Evidence == "" {
		i.State, i.Reason = "unknown", "native identity or exact selected pair not verified"
		return s, tx.saveSelection(ctx, &s)
	}
	// Exact readback bound to the attempt always ends the ambiguity: the
	// native values are known, so the fence must not outlive them. A changed
	// current resolution does not keep the fence either; the integration
	// raises a new intent for it.
	actual.Revision = s.Revision + 1
	s.Actual = &actual
	i.OutcomeEvidence, i.ReconciledBy = actual.Evidence, current.Binding
	switch {
	case actual.Pair != i.Requested:
		i.State = "failed"
		i.Reason = fmt.Sprintf("native conversation runs %s/%s, not the requested %s/%s", actual.Pair.Model, actual.Pair.Effort, i.Requested.Model, i.Requested.Effort)
	case i.Binding != current.Binding:
		s.Overrides = i.Overrides
		i.State, i.Reason = "applied", "previous attempt reconciled under current authority; no new dispatch"
	default:
		s.Overrides = i.Overrides
		i.State, i.Reason = "applied", "verified by adapter readback"
	}
	if i.Requested != current.Pair || current.Binding.Target != i.Binding.Target {
		i.Reason += "; current resolution differs from the request, so a new intent is required"
	}
	return s, tx.saveSelection(ctx, &s)
}

// SelectionPendingError lets the admission seam report the exact receipt
// revision without consuming a new input key. It is not an answer grant.
func (s SessionSelection) SelectionPendingError() error {
	if !s.BlocksInput() {
		return nil
	}
	return fmt.Errorf("session selection %d is %s: %w", s.Revision, s.Intent.State, ErrSelectionBusy)
}

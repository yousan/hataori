package supervisor

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

type fallbackRuntime struct {
	State                fallbackSelectionState
	Session, MainSession int64
	Seen                 uint64
	MainLimitPos         uint64
	FallbackFailedAt     time.Time
	// A nonfull window cannot reopen a different, unreported limiting window.
	MainWindows []string
}

// fallbackPlan runs under the same write lock for preview and acceptance.
// It reads only local normalized evidence and configured adapter metadata.
func (s *Sessions) fallbackPlan(ctx context.Context, tx *store.Tx, scope string, thread control.ThreadID, sid int64, now time.Time) (fallbackRuntime, fallbackWake, bool, error) {
	var empty fallbackWake
	sv := s.Scopes[scope]
	if sv.Fallback == nil {
		return fallbackRuntime{}, empty, true, nil
	}
	main := cmp.Or(sv.Agent, s.Core.Agent)
	model, effort := s.Core.ModelOf(scope, main, sv.Model, cmp.Or(sv.Effort, DefaultEffort))
	f := sv.Fallback
	fm, fe := s.Core.ModelOf(scope, f.Agent, f.Model, cmp.Or(f.Effort, DefaultEffort))
	cfg := fallbackConfig{Main: fallbackAgent{main, model, effort}, Fallback: &fallbackAgent{f.Agent, fm, fe}}
	if agent.CheckConfined(s.Adapters[f.Agent], fm, fe) == nil {
		cfg.Confined = fallbackYes
	}
	var dir, current, machine string
	if err := tx.QueryRowContext(ctx, `SELECT t.workspace,s.agent,t.machine FROM threads t JOIN sessions s ON s.thread_id=t.id WHERE t.id=? AND s.id=? AND t.kind='supervisor' AND t.confined=1`, int64(thread), sid).Scan(&dir, &current, &machine); err != nil {
		return fallbackRuntime{}, empty, false, err
	}
	if machine != store.LocalMachine {
		return fallbackRuntime{}, empty, false, nil
	}
	r := fallbackRuntime{State: fallbackSelectionState{Thread: thread, Directory: dir, Role: fallbackRoleMain}, Session: sid, MainSession: sid}
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT state FROM supervisor_fallbacks WHERE scope=? AND thread=?`, scope, int64(thread)).Scan(&raw)
	if err == nil {
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return r, empty, false, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return r, empty, false, err
	}
	if r.State.Thread != thread || r.State.Directory != dir {
		return r, empty, false, nil
	}
	if r.Session != sid {
		inherited, err := fallbackSuccessor(ctx, tx, thread, r.Session, sid)
		if err != nil {
			return r, empty, false, err
		}
		if !inherited {
			return r, empty, false, nil
		}
		r.Session = sid
		// Keep MainSession bound to the login of the failed primary,
		// including when its native conversation was replaced meanwhile.
	}
	if r.State.Role == fallbackRoleMain && current != main || r.State.Role == fallbackRoleFallback && current != f.Agent {
		return r, empty, false, nil
	}
	mainLogin, err := s.fallbackLogin(ctx, tx, r.MainSession, main)
	if err != nil {
		return r, empty, false, err
	}
	if r.State.Role == fallbackRoleMain && r.MainSession != sid {
		latest, err := s.fallbackLogin(ctx, tx, sid, main)
		if err != nil {
			return r, empty, false, err
		}
		if latest != mainLogin {
			return r, empty, false, nil
		}
		r.MainSession = sid
	}
	fallbackLogin := session.Login{Agent: f.Agent, Dir: agent.LoginDir(s.Adapters[f.Agent], agent.Spec{})}
	if r.State.Role == fallbackRoleFallback {
		fallbackLogin, err = s.fallbackLogin(ctx, tx, sid, f.Agent)
		if err != nil {
			return r, empty, false, err
		}
	}
	at, exhausted, err := accountWindowEvidence(ctx, tx, fallbackLogin, now)
	if err != nil {
		return r, empty, false, err
	}
	if !at.IsZero() && !exhausted && (r.FallbackFailedAt.IsZero() || at.After(r.FallbackFailedAt)) {
		outage, err := session.OpenOutage(ctx, tx, fallbackLogin)
		if err != nil {
			return r, empty, false, err
		}
		if outage == 0 {
			cfg.Available = fallbackYes
		}
	}
	stop, relevant, err := s.fallbackStopTx(ctx, tx, scope, mainLogin)
	if err != nil {
		return r, empty, false, err
	}
	if stop.Pos != 0 && !relevant {
		return r, empty, false, nil
	}
	if relevant && stop.Pos > r.MainLimitPos {
		if stop.At.IsZero() || stop.At.After(now) {
			return r, empty, false, nil
		}
		r.MainSession, r.MainLimitPos = stop.Session, stop.Pos
		var raw string
		err := tx.QueryRowContext(ctx, `SELECT windows FROM agent_limits WHERE machine='local' AND agent=? AND config_dir=?`, mainLogin.Agent, mainLogin.Dir).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return r, empty, false, err
		}
		var windows []control.LimitWindow
		if json.Unmarshal([]byte(raw), &windows) == nil {
			for _, w := range windows {
				if w.Used == 100 {
					r.MainWindows = appendUnique(r.MainWindows, w.Name)
				}
			}
		}
		obs := fallbackObservation{Kind: fallbackObservedLimit, Role: fallbackRoleMain, Generation: r.State.Generation, At: stop.At}
		if r.State.Role == fallbackRoleFallback {
			// Another main-login conversation can exhaust the same scope
			// while fallback is selected. Its evidence moves forward only.
			obs = fallbackObservation{Kind: fallbackObservedMainWindow, Window: mainWindowExhausted, At: stop.At}
		}
		r.State, _, _ = reduceFallbackSelection(r.State, cfg, obs, now)
	}
	var pos uint64
	var ms int64
	var data []byte
	err = tx.QueryRowContext(ctx, `SELECT pos,time,data FROM events WHERE thread_id=? AND kind='turn_ended' AND pos>? AND json_extract(data,'$.session')=? ORDER BY pos DESC LIMIT 1`, int64(thread), int64(r.Seen), sid).Scan(&pos, &ms, &data)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, empty, false, err
	}
	if err == nil {
		r.Seen = pos
		if limitFailure(control.Event{Kind: TurnEnded, Data: data}) && current == f.Agent {
			failedAt := time.UnixMilli(ms)
			if ms <= 0 || failedAt.After(now) {
				return r, empty, false, nil
			}
			r.FallbackFailedAt = failedAt
			if !at.After(failedAt) {
				cfg.Available = fallbackUnknown
			}
		}
	}
	at, exhausted, err = accountWindowEvidence(ctx, tx, mainLogin, now)
	if err != nil {
		return r, empty, false, err
	}
	if !at.IsZero() {
		window := mainWindowUnknown
		if exhausted {
			window = mainWindowExhausted
		} else if len(r.MainWindows) > 0 && at.After(r.State.MainUsedUpAt) {
			var raw string
			if err := tx.QueryRowContext(ctx, `SELECT windows FROM agent_limits WHERE machine='local' AND agent=? AND config_dir=?`, mainLogin.Agent, mainLogin.Dir).Scan(&raw); err != nil {
				return r, empty, false, err
			}
			var windows []control.LimitWindow
			if err := json.Unmarshal([]byte(raw), &windows); err != nil {
				return r, empty, false, err
			}
			reopened := true
			for _, name := range r.MainWindows {
				found := false
				for _, w := range windows {
					if w.Name == name && w.Used < 100 {
						found = true
					}
				}
				reopened = reopened && found
			}
			if reopened {
				window = mainWindowReopened
			}
		}
		r.State, _, _ = reduceFallbackSelection(r.State, cfg, fallbackObservation{Kind: fallbackObservedMainWindow, Window: window, At: at}, now)
	}
	if stop.Pos != 0 && stop.Pos != r.MainLimitPos {
		return r, empty, false, nil
	}
	// A refusal and an unknown fallback stay held. Elapsed reset estimates
	// never override the main's evidence or a fallback's own limit failure.
	if r.State.Role == fallbackRoleMain && r.State.mainUsedUp() && stop.Pos != 0 {
		return r, empty, false, nil
	}
	wake, err := planFallbackWake(r.State, cfg, r.State.decision(fallbackNoticeNone), false)
	return r, wake, err == nil, nil
}

func appendUnique(names []string, name string) []string {
	for _, n := range names {
		if n == name {
			return names
		}
	}
	return append(names, name)
}

func (s *Sessions) fallbackLogin(ctx context.Context, tx *store.Tx, sid int64, name string) (session.Login, error) {
	var raw, adapter string
	if err := tx.QueryRowContext(ctx, `SELECT spec,agent FROM sessions WHERE id=?`, sid).Scan(&raw, &adapter); err != nil {
		return session.Login{}, err
	}
	if adapter != name {
		return session.Login{}, fmt.Errorf("supervisor: fallback primary identity changed")
	}
	var spec struct{ Spec agent.Spec }
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		return session.Login{}, err
	}
	return session.Login{Agent: adapter, Dir: agent.LoginDir(s.Adapters[adapter], spec.Spec)}, nil
}

// SelectFresh is reachable only from the daemon's AsFresh caller. An exact
// durable own wake, not a supplied key prefix, authorizes the stopped input.
func (s *Sessions) SelectFresh(ctx context.Context, tx *store.Tx, thread control.ThreadID, sid int64, key string) (*core.FreshSelection, error) {
	to, target, ok := ParseWakeKey(key)
	if !ok || target != thread {
		return nil, nil
	}
	var scope string
	err := tx.QueryRowContext(ctx, `SELECT t.scope FROM threads t JOIN supervisor_wakes w ON w.scope=t.scope
        WHERE t.id=? AND t.kind='supervisor' AND w.send_key=? AND w.send_to=?
        AND t.id=(SELECT id FROM threads WHERE scope=t.scope AND kind='supervisor'
            AND state NOT IN ('closed','removed') ORDER BY id DESC LIMIT 1)`, int64(thread), key, int64(to)).Scan(&scope)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if s.Scopes[scope].Fallback == nil {
		return nil, nil
	}
	r, wake, ready, err := s.fallbackPlan(ctx, tx, scope, thread, sid, s.fallbackNow())
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, core.ErrBusy
	}
	return &core.FreshSelection{Agent: wake.Agent.Agent, Model: wake.Agent.Model, Effort: wake.Agent.Effort, StopPos: r.MainLimitPos, Selected: func(next int64) error {
		r.Session = next
		if wake.Role == fallbackRoleMain {
			r.MainSession = next
		}
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO supervisor_fallbacks(scope,thread,state) VALUES(?,?,?) ON CONFLICT(scope) DO UPDATE SET thread=excluded.thread,state=excluded.state`, scope, int64(thread), string(raw)); err != nil {
			return err
		}
		if wake.Role == fallbackRoleMain && !r.State.mainUsedUp() {
			if _, err := tx.ExecContext(ctx, `UPDATE supervisor_stops SET active=0 WHERE scope=? AND pos=?`, scope, int64(r.MainLimitPos)); err != nil {
				return err
			}
		}
		if next != sid {
			_, err = tx.ExecContext(ctx, `INSERT INTO supervisor_fallback_notices(session,scope,thread,agent) VALUES(?,?,?,?)`, next, scope, int64(thread), wake.Agent.Agent)
		}
		return err
	}}, nil
}

func (s *Sessions) fallbackNow() time.Time {
	if s.Core.Machine.Now != nil {
		return s.Core.Machine.Now()
	}
	return time.Now()
}

// FallbackReady previews the same facts that admission rechecks atomically.
func (s *Sessions) FallbackReady(ctx context.Context, scope string) (bool, error) {
	ready := false
	err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
		var thread control.ThreadID
		var sid int64
		err := tx.QueryRowContext(ctx, `SELECT t.id,s.id FROM threads t JOIN sessions s ON s.thread_id=t.id WHERE t.scope=? AND t.kind='supervisor' AND t.state NOT IN ('closed','removed') ORDER BY t.id DESC,s.id DESC LIMIT 1`, scope).Scan(&thread, &sid)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		_, _, ready, err = s.fallbackPlan(ctx, tx, scope, thread, sid, s.fallbackNow())
		return err
	})
	return ready, err
}

// SessionConfig gives fallback choices only to the durable selected own session.
func (s *Sessions) SessionConfig(ctx context.Context, sid int64, cfg runner.LaunchConfig) (runner.LaunchConfig, error) {
	var scope, raw, name string
	err := s.Core.Store.DB.QueryRowContext(ctx, `SELECT f.scope,f.state,s.agent FROM supervisor_fallbacks f JOIN sessions s ON s.thread_id=f.thread WHERE s.id=?`, sid).Scan(&scope, &raw, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	var r fallbackRuntime
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return cfg, err
	}
	if r.Session != sid {
		var thread control.ThreadID
		if err := s.Core.Store.DB.QueryRowContext(ctx, `SELECT thread FROM supervisor_fallbacks WHERE scope=?`, scope).Scan(&thread); err != nil {
			return cfg, err
		}
		inherited, err := fallbackSuccessor(ctx, s.Core.Store.DB, thread, r.Session, sid)
		if err != nil || !inherited {
			return cfg, err
		}
	}
	if r.State.Role == fallbackRoleFallback && s.Scopes[scope].Fallback != nil {
		f := s.Scopes[scope].Fallback
		if f.Agent != name {
			return cfg, nil
		}
		cfg.Model, cfg.Effort = s.Core.ModelOf(scope, f.Agent, f.Model, cmp.Or(f.Effort, DefaultEffort))
	}
	return cfg, nil
}

func (s *Sessions) FallbackNotices(ctx context.Context, scope string, tell func(context.Context, control.ThreadID, string, string) error) error {
	if tell == nil {
		return nil
	}
	rows, err := s.Core.Store.DB.QueryContext(ctx, `SELECT session,thread,agent FROM supervisor_fallback_notices WHERE scope=? AND told=0 ORDER BY session`, scope)
	if err != nil {
		return err
	}
	type notice struct {
		sid    int64
		thread control.ThreadID
		agent  string
	}
	var notices []notice
	for rows.Next() {
		var n notice
		if err := rows.Scan(&n.sid, &n.thread, &n.agent); err != nil {
			rows.Close()
			return err
		}
		notices = append(notices, n)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, n := range notices {
		if err := tell(ctx, n.thread, "hataori-fallback-"+strconv.FormatInt(n.sid, 10), "The supervisor's next wake switched to "+n.agent+" in a new conversation of this thread."); err != nil {
			return err
		}
		if _, err := s.Core.Store.DB.ExecContext(ctx, `UPDATE supervisor_fallback_notices SET told=1 WHERE session=?`, n.sid); err != nil {
			return err
		}
	}
	return nil
}

// Native recovery and the core's authorized start-again choices retain the
// selected role and generation. Only their recorded forward replacements on
// the same confined own thread and adapter establish succession.
func fallbackSuccessor(ctx context.Context, q store.RowQuerier, thread control.ThreadID, old, next int64) (bool, error) {
	var found bool
	err := q.QueryRowContext(ctx, `WITH RECURSIVE successors(id) AS (
        SELECT ? UNION
        SELECT json_extract(e.data,'$.new_session') FROM events e JOIN successors x
        ON json_extract(e.data,'$.session')=x.id
        JOIN sessions a ON a.id=x.id JOIN sessions b ON b.id=json_extract(e.data,'$.new_session')
        JOIN threads t ON t.id=a.thread_id
        WHERE e.thread_id=? AND e.kind='session_replaced' AND json_extract(e.data,'$.reason') IN (?,?,?)
        AND a.thread_id=e.thread_id AND a.thread_id=b.thread_id AND a.agent=b.agent AND b.id>a.id
        AND t.kind='supervisor' AND t.confined=1
    ) SELECT EXISTS(SELECT 1 FROM successors WHERE id=?)`, old, int64(thread), string(agent.CannotResume), core.ReasonTrusted, core.ReasonWithoutSettings, next).Scan(&found)
	return found, err
}

type primaryFallbackStop struct {
	Pos     uint64
	Session int64
	At      time.Time
}

// fallbackStopTx binds the shared scope stop to the actual failed local
// login. A conversation's limit may qualify; an unrelated provider or
// login keeps newest main's ordinary scope barrier instead.
func (s *Sessions) fallbackStopTx(ctx context.Context, tx *store.Tx, scope string, expected session.Login) (primaryFallbackStop, bool, error) {
	var stop primaryFallbackStop
	err := tx.QueryRowContext(ctx, `SELECT pos FROM supervisor_stops WHERE scope=? AND active=1`, scope).Scan(&stop.Pos)
	if errors.Is(err, sql.ErrNoRows) {
		return stop, false, nil
	}
	if err != nil {
		return stop, false, err
	}
	var ms int64
	var data []byte
	err = tx.QueryRowContext(ctx, `SELECT data,time FROM events WHERE pos=? AND scope=? AND kind='turn_ended'`, int64(stop.Pos), scope).Scan(&data, &ms)
	if errors.Is(err, sql.ErrNoRows) {
		return stop, false, nil
	}
	if err != nil {
		return stop, false, err
	}
	if !limitFailure(control.Event{Kind: TurnEnded, Data: data}) {
		return stop, false, nil
	}
	var d struct {
		Session int64 `json:"session"`
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return stop, false, err
	}
	var name, machine string
	err = tx.QueryRowContext(ctx, `SELECT s.agent,t.machine FROM sessions s JOIN threads t ON t.id=s.thread_id WHERE s.id=?`, d.Session).Scan(&name, &machine)
	if errors.Is(err, sql.ErrNoRows) {
		return stop, false, nil
	}
	if err != nil {
		return stop, false, err
	}
	if name != expected.Agent || machine != store.LocalMachine {
		return stop, false, nil
	}
	login, err := s.fallbackLogin(ctx, tx, d.Session, name)
	if err != nil {
		return stop, false, err
	}
	stop.Session, stop.At = d.Session, time.UnixMilli(ms)
	return stop, login == expected, nil
}

// FallbackStop tells the own reader whether observed reopening, rather
// than an elapsed reset estimate, must release the current scope stop.
func (s *Sessions) FallbackStop(ctx context.Context, scope string) (bool, error) {
	relevant := false
	err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
		var sid int64
		err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT json_extract(f.state,'$.MainSession') FROM supervisor_fallbacks f WHERE f.scope=t.scope AND f.thread=t.id),s.id)
            FROM threads t JOIN sessions s ON s.thread_id=t.id
            WHERE t.scope=? AND t.kind='supervisor' AND t.state NOT IN ('closed','removed')
            ORDER BY t.id DESC,s.id DESC LIMIT 1`, scope).Scan(&sid)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		login, err := s.fallbackLogin(ctx, tx, sid, cmp.Or(s.Scopes[scope].Agent, s.Core.Agent))
		if err != nil {
			return err
		}
		_, relevant, err = s.fallbackStopTx(ctx, tx, scope, login)
		return err
	})
	return relevant, err
}

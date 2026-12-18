package core

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/approvaltext"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// proposalCall is what an approved proposal runs, as stored with it: a
// send's text, or a start's repository, agent, model, effort and first
// text. The model and the effort are those the proposal showed.
type proposalCall struct {
	Attachments []control.IncomingFile `json:"attachments,omitempty"`
	Deferred    int64                  `json:"deferred,omitempty"`
	Machine     string                 `json:"machine,omitempty"`
	Text        string                 `json:"text"`
	Repo        string                 `json:"repo,omitempty"`
	Agent       string                 `json:"agent,omitempty"`
	Model       string                 `json:"model,omitempty"`
	Effort      string                 `json:"effort,omitempty"`
	// Research is the start's (control.StartRequest.Research), kept from a
	// caller that may ask for it.
	Research bool `json:"research,omitempty"`
}

// The outcomes of a proposal, in its proposal_answered event and its row.
const (
	proposalRun     = "run"     // approved, and the call was made
	proposalRefused = "refused" // a person refused it
	proposalBusy    = "busy"    // approved; the thread ran a turn, or waited on a question it did not answer
	proposalEnded   = "ended"   // approved; the question it answered was no longer open
	proposalClosed  = "closed"  // approved; the thread was closed or removed
	proposalFailed  = "failed"  // approved; the call was refused for another reason, said in reason
)

// proposalReason is why an approved proposal failed: a stable code, its
// named parameters, and the same reason in hataori's English words, which
// the event keeps for readers that know no code. The codes are listed in
// docs/protocol.md (proposal_answered); chat front ends choose the words
// they show from the code. The zero value is no reason.
type proposalReason struct {
	code   string
	params map[string]string
	text   string
}

// asksHere checks that the caller has a thread to ask in, of scope.
func (a *api) asksHere(ctx context.Context, name, scope string) error {
	if a.caller.AsksIn == 0 {
		return a.refused(name, scope, "no thread to propose in")
	}
	var askScope string
	if err := a.c.Store.DB.QueryRowContext(ctx, `SELECT scope FROM threads WHERE id = ?`, a.caller.AsksIn).Scan(&askScope); err != nil || askScope != scope {
		return a.refused(name, scope, "the thread to propose in is not in the scope")
	}
	return nil
}

// proposeStart stores the Start r of a caller with Propose, which the
// start checked up to the point where it would run, with the agent, the
// model and the effort it would run with.
func (a *api) proposeStart(ctx context.Context, r control.StartRequest, agent, model, effort string) error {
	if err := a.asksHere(ctx, "Start", r.Scope); err != nil {
		return err
	}
	call := proposalCall{Attachments: r.Input.Attachments, Machine: r.Machine, Text: r.Input.Text, Repo: r.Repo, Agent: agent, Model: model, Effort: effort, Research: r.Research}
	return a.propose(ctx, "start", r.Key, call, func(tx *store.Tx, d map[string]any) (control.ThreadID, string, error) {
		// propose returns an existing key before calling this: replays keep
		// their proposal, but a new one needs a permitted destination.
		if err := a.c.checkLocalStart(r.Scope); err != nil {
			return 0, "", err
		}
		d["repo"], d["agent"], d["model"], d["effort"] = r.Repo, agent, model, effort
		if r.Machine != "" {
			d["machine"] = r.Machine
		}
		if r.Research {
			d["research"] = true // since protocol 3.34
		}
		return 0, "", nil
	})
}

// proposeSend stores the Send of in to thread id of scope by a caller with
// Propose, which the send checked up to the point where it would run. A
// thread waiting on a question when it is proposed gets it as the answer
// to that question, if any.
func (a *api) proposeSend(ctx context.Context, scope string, id control.ThreadID, key string, in control.Input) error {
	if err := a.asksHere(ctx, "Send", scope); err != nil {
		return err
	}
	if id == a.caller.AsksIn {
		return a.refused("Send", scope, "cannot propose a send to the thread it proposes in")
	}
	call := proposalCall{Text: in.Text, Attachments: in.Attachments}
	return a.propose(ctx, "send", key, call, func(tx *store.Tx, d map[string]any) (control.ThreadID, string, error) {
		sid, state, err := a.c.current(ctx, tx, id)
		if err != nil {
			return 0, "", err
		}
		if state == control.Closed || state == control.Removed {
			return 0, "", fmt.Errorf("core: send to %v: %w", id, ErrClosed)
		}
		if state == control.Failed {
			// As a send to it is now: its session takes nothing more.
			return 0, "", fmt.Errorf("core: send to %v: the thread failed: %w", id, session.ErrRefused)
		}
		var question string
		if questionOpen(state) {
			err := tx.QueryRowContext(ctx, `SELECT handle FROM requests WHERE session_id = ? AND state = 'open' ORDER BY id DESC LIMIT 1`, sid).Scan(&question)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return 0, "", fmt.Errorf("core: request: %w", err)
			}
		}
		var model, effort string
		if err := tx.QueryRowContext(ctx, `SELECT model, effort FROM sessions WHERE id = ?`, sid).Scan(&model, &effort); err != nil {
			return 0, "", fmt.Errorf("core: session: %w", err)
		}
		d["target"] = id
		if question != "" {
			d["question"] = question
		}
		if model != "" {
			d["model"] = model
		}
		if effort != "" {
			d["effort"] = effort
		}
		return id, question, nil
	})
}

// propose stores one proposal of action and writes its proposal_made in
// the caller's AsksIn thread, and returns it as a *control.Proposed. A key
// the caller proposed with before returns that proposal. what reads, in
// the same transaction, the target, the question and the event's fields
// of action.
func (a *api) propose(ctx context.Context, action, key string, call proposalCall,
	what func(tx *store.Tx, d map[string]any) (control.ThreadID, string, error)) error {
	if err := approvaltext.Validate(call.Text); err != nil {
		return fmt.Errorf("core: proposal text: %v: %w", err, session.ErrRefused)
	}
	var askKey any
	if key != "" {
		askKey = action + ":" + key
	}
	var number int64
	err := a.c.Store.Update(ctx, func(tx *store.Tx) error {
		if askKey != nil {
			err := tx.QueryRowContext(ctx, `SELECT id FROM proposals WHERE asks_in = ? AND ask_key = ?`, a.caller.AsksIn, askKey).Scan(&number)
			if err == nil {
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		d := map[string]any{"action": action, "text": call.Text, "principal": string(a.caller.Principal), "from": a.caller.From}
		if err := a.requestMarks(ctx, tx, a.caller.AsksIn, d); err != nil {
			return err
		}
		if d["outside"] != nil {
			var scope string
			if err := tx.QueryRowContext(ctx, `SELECT scope FROM threads WHERE id = ?`, int64(a.caller.AsksIn)).Scan(&scope); err != nil {
				return err
			}
			if err := store.OutsideQuota(ctx, tx, scope, a.c.now(), a.caller.OutsideSends); err != nil {
				return err
			}
		}
		target, question, err := what(tx, d)
		if err != nil {
			return err
		}
		for _, name := range []string{"repo", "agent", "model", "effort", "machine"} {
			if text, ok := d[name].(string); ok {
				if err := approvaltext.Validate(text); err != nil {
					return fmt.Errorf("core: proposal %s: %v: %w", name, err, session.ErrRefused)
				}
			}
		}
		for k, v := range d {
			if s, ok := v.(string); ok && s == "" && k != "text" {
				delete(d, k) // optional fields are left out, not empty
			}
		}
		var targetCol any
		if target != 0 {
			targetCol = int64(target)
		}
		b, _ := json.Marshal(call)
		var handle string
		err = tx.QueryRowContext(ctx, `INSERT INTO proposals (handle, asks_in, action, target, question, call, mark, principal, from_id, ask_key, state, opened_at)
			VALUES ('proposal-' || lower(hex(randomblob(16))), ?, ?, ?, ?, ?, ?, ?, ?, ?, 'open', ?) RETURNING id, handle`,
			a.caller.AsksIn, action, targetCol, question, string(b), a.caller.Mark, string(a.caller.Principal), a.caller.From, askKey,
			time.Now().UnixMilli()).Scan(&number, &handle)
		if err != nil {
			return fmt.Errorf("core: proposal: %w", err)
		}
		d["request"], d["number"] = handle, number
		data, _ := json.Marshal(d)
		_, err = tx.Append(ctx, control.Event{Thread: a.caller.AsksIn, Time: a.c.now(), Kind: "proposal_made", Data: data})
		return err
	})
	if err != nil {
		return err
	}
	return &control.Proposed{Number: number}
}

// decider is who decided a proposal, as its proposal_answered names them.
type decider struct {
	principal, from, via string
	link                 *control.LinkRef
}

// answerProposal decides proposal req: refused, or approved and run once,
// as the caller that proposed it, under a key made from it. Who may decide
// it is as for an approval: a person of its scope other than the one who
// proposed it. An approval is stored before the call is made, and the
// outcome after it, once, in one proposal_answered that names who
// approved it; a proposal decided before is ErrNotOpen. When the call
// failed in a way that may pass later (no outcome), or the daemon died
// before the outcome was stored, the proposal stays approved and is still
// listed: the next answer, whatever it says, makes the same call again
// under the same key, which runs it once, and records the outcome as the
// first approval's.
func (a *api) answerProposal(ctx context.Context, req control.RequestID, ans control.Answer) error {
	unlock := a.c.locks.lock("proposal:" + string(req))
	defer unlock()
	var (
		number                                                          int64
		scope, action, question, callJSON, mark, principal, from, state string
		thread                                                          control.ThreadID
		target                                                          sql.NullInt64
		approved                                                        decider
		approvedLink                                                    sql.NullString
	)
	err := a.c.Store.DB.QueryRowContext(ctx, `SELECT p.id, t.scope, p.asks_in, p.action, p.target, p.question, p.call, p.mark, p.principal, p.from_id, p.state,
		p.approved_by, p.approved_from, p.approved_link, p.approved_via
		FROM proposals p JOIN threads t ON t.id = p.asks_in WHERE p.handle = ?`, req).
		Scan(&number, &scope, &thread, &action, &target, &question, &callJSON, &mark, &principal, &from, &state,
			&approved.principal, &approved.from, &approvedLink, &approved.via)
	if errors.Is(err, sql.ErrNoRows) {
		a.c.Log.Warn("control call refused", "op", "Answer", "principal", string(a.caller.Principal), "request", string(req), "reason", ErrNotFound)
		return noRequestErr(req)
	}
	if err != nil {
		return err
	}
	if !slices.Contains(a.caller.Scopes, scope) {
		a.hidden("Answer", "request", string(req), scope)
		return noRequestErr(req)
	}
	if err := a.act(ctx, control.OpAnswer, "Answer", scope); err != nil {
		return err
	}
	if err := a.subscriptionThread(ctx, "Answer", scope, thread); err != nil {
		return err
	}
	if err := a.ordinaryOnly(ctx, "Answer", scope, thread); err != nil {
		return err
	}
	if string(a.caller.Principal) == principal {
		return a.refused("Answer", scope, "the one who proposed it may not decide it")
	}
	var call proposalCall
	if err := json.Unmarshal([]byte(callJSON), &call); err != nil {
		return fmt.Errorf("core: proposal %d: %w", number, err)
	}
	if target.Valid {
		if err := a.subscriptionThread(ctx, "Answer", scope, control.ThreadID(target.Int64)); err != nil {
			return err
		}
	} else if action == "start" {
		if err := a.subscriptionStart(ctx, "Answer", scope, cmp.Or(call.Agent, a.c.Scopes[scope].Agent, a.c.Agent), call.Machine); err != nil {
			return err
		}
	}
	if call.Deferred != 0 {
		if a.c.Deferred == nil {
			return control.ErrNotSupported
		}
		return a.c.Deferred.answerProposal(ctx, a, req, ans, number, thread, call.Deferred)
	}
	// The outcome is written whatever the caller's context says by now.
	record := func(outcome string, reason proposalReason, allow bool, by decider, was string) error {
		ctx := context.WithoutCancel(ctx)
		return a.c.Store.Update(ctx, func(tx *store.Tx) error {
			var targetCol any
			if target.Valid {
				targetCol = target.Int64
			}
			res, err := tx.ExecContext(ctx, `UPDATE proposals SET state = ?, target = ?, closed_at = ? WHERE handle = ? AND state = ?`,
				outcome, targetCol, time.Now().UnixMilli(), req, was)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil || n == 0 {
				return err
			}
			d := map[string]any{"request": req, "number": number, "action": action, "allow": allow, "outcome": outcome}
			if by.principal != "" {
				d["principal"] = by.principal
			}
			if by.from != "" {
				d["from"] = by.from
			}
			if by.link != nil {
				d["link"] = by.link
			}
			if by.via != "" {
				d["via"] = by.via
			}
			if target.Valid {
				d["target"] = target.Int64
			}
			if reason.text != "" {
				d["reason"] = reason.text
			}
			if reason.code != "" {
				d["reason_code"] = reason.code
			}
			if len(reason.params) > 0 {
				d["reason_params"] = reason.params
			}
			data, _ := json.Marshal(d)
			_, err = tx.Append(ctx, control.Event{Thread: thread, Time: a.c.now(), Kind: "proposal_answered", Data: data})
			return err
		})
	}
	key := ProposalKeyPrefix + string(req)
	if state != "open" && state != "approved" {
		return ErrNotOpen
	}
	// What an earlier approval's call took under the key, if anything: then
	// that call ran, and its outcome is that approval's, whatever this
	// answer says. An approval whose call took nothing is decided again by
	// this answer, as an open proposal is.
	var ran bool
	if state == "approved" {
		var took control.ThreadID
		if ran, took, err = a.c.proposalRan(ctx, action, scope, key, control.ThreadID(target.Int64)); err != nil {
			return err
		}
		if action == "start" && ran {
			target = sql.NullInt64{Int64: int64(took), Valid: true}
		}
	}
	if ran {
		if approvedLink.Valid {
			json.Unmarshal([]byte(approvedLink.String), &approved.link)
		}
		return record(proposalRun, proposalReason{}, true, approved, "approved")
	}
	// The proposing conversation's marks, as stored with the proposal,
	// mark the worker's conversation with this input. Read before
	// the approval is stored, so a failed read decides nothing.
	outside, err := proposalMarks(ctx, a.c.Store.DB, thread, number)
	if err != nil {
		return err
	}
	link, err := a.c.ownLink(ctx, a.c.Store.DB, thread, ans.Link, a.caller.From)
	if err != nil {
		return err
	}
	approved = decider{principal: string(a.caller.Principal), from: a.caller.From, via: a.caller.Via, link: link}
	if !(ans.Allow || (len(ans.Choices) == 1 && ans.Choices[0] == "approve")) {
		return record(proposalRefused, proposalReason{}, false, approved, state)
	}
	// Stored before the call: what the call does is this approval's,
	// whatever answer comes after a daemon that died before the outcome.
	var linkJSON any
	if link != nil {
		b, _ := json.Marshal(link)
		linkJSON = string(b)
	}
	err = a.c.Store.Update(ctx, func(tx *store.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE proposals SET state = 'approved', approved_by = ?, approved_from = ?, approved_link = ?, approved_via = ?
			WHERE handle = ? AND state = ?`, approved.principal, approved.from, linkJSON, approved.via, req, state)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return cmp.Or(err, ErrNotOpen)
		}
		return nil
	})
	if err != nil {
		return err
	}
	// As the one who proposed it, whose person must still be allowed in the
	// scope; marked as its input; never into a running turn, and to an
	// ordinary thread only.
	sender := a.c.As(control.Caller{From: from, Principal: control.Principal(principal), Scopes: []string{scope},
		May: control.OpStart | control.OpSend, RefuseBusy: true, NoAnswer: question == "", OrdinaryOnly: true, Mark: mark,
		Via: control.ViaProposal, Research: call.Research, AsksIn: thread}).(*api)
	approver := a.caller
	sender.approver = &approver
	switch action {
	case "send":
		err = sender.send(ctx, control.ThreadID(target.Int64), key, control.Input{Text: call.Text, Attachments: call.Attachments, Outside: outside}, control.Refuse,
			&sendGuard{proposal: true, question: question})
	case "start":
		if a.c.ApprovedStart != nil {
			if err = a.c.ApprovedStart(scope, call.Repo); err != nil {
				break
			}
		}
		var id control.ThreadID
		id, err = sender.start(ctx, control.StartRequest{Machine: call.Machine, Key: key, Scope: scope, Repo: call.Repo, Agent: call.Agent,
			Model: call.Model, Effort: call.Effort, Input: control.Input{Text: call.Text, Attachments: call.Attachments, Outside: outside}, Research: call.Research}, control.KindOrdinary, nil)
		if id != 0 {
			// The thread is made; a launch that failed is the thread's own
			// failure, which its events show.
			target, err = sql.NullInt64{Int64: int64(id), Valid: true}, nil
		}
	default:
		return fmt.Errorf("core: proposal %d: unknown action %q", number, action)
	}
	outcome, reason := proposalOutcome(err)
	if outcome == "" {
		return err
	}
	if outcome == proposalFailed {
		a.c.Log.Warn("approved proposal not run", "request", string(req), "number", number, "action", action, "err", err)
	}
	return record(outcome, reason, true, approved, "approved")
}

// ProposalKeyPrefix starts the key of the call an approved proposal makes:
// the rest is the proposal's request. The core keeps the keys that start
// with it for those calls, and refuses them from any other caller.
const ProposalKeyPrefix = "proposal:"

// proposalKey refuses key, a Start's or a Send's, when it is kept for the
// calls of approved proposals and the caller is not making one.
func (a *api) proposalKey(name, scope, key string) error {
	if strings.HasPrefix(key, DeferredKeyPrefix) && (a.deferredID == 0 || key != fmt.Sprintf("%s%d", DeferredKeyPrefix, a.deferredID)) {
		return a.refused(name, scope, "the key is kept for deferred instructions")
	}
	if strings.HasPrefix(key, ProposalKeyPrefix) && a.caller.Via != control.ViaProposal {
		return a.refused(name, scope, "the key is kept for approved proposals")
	}
	return nil
}

// proposalRan reports whether the call of a proposal of action in scope,
// under key, ran: a send's key was taken for target, or a start's made a
// thread, which it returns.
func (c *Core) proposalRan(ctx context.Context, action, scope, key string, target control.ThreadID) (bool, control.ThreadID, error) {
	if action == "start" {
		id, ok, err := c.started(ctx, "start:"+scope+"\x00"+key)
		return ok, id, err
	}
	var data []byte
	err := c.Store.DB.QueryRowContext(ctx, `SELECT data FROM inbox WHERE key = ?`, "send:"+scope+"\x00"+key).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, fmt.Errorf("core: inbox: %w", err)
	}
	var took struct {
		Thread control.ThreadID `json:"thread"`
	}
	json.Unmarshal(data, &took) // written by send
	return took.Thread == target, target, nil
}

// proposalOutcome is the outcome of an approved proposal whose call
// returned err, and for failed the reason; outcome "" when err may pass if
// the call is made again, so the proposal stays open.
func proposalOutcome(err error) (outcome string, reason proposalReason) {
	var stopped *control.Stopped
	switch {
	case err == nil:
		return proposalRun, proposalReason{}
	case errors.Is(err, ErrBusy):
		return proposalBusy, proposalReason{}
	case errors.Is(err, errGuardEnded):
		return proposalEnded, proposalReason{}
	case errors.Is(err, ErrClosed):
		return proposalClosed, proposalReason{}
	case errors.As(err, &stopped) && !stopped.Failed:
		// The same input would be stopped again.
		return proposalFailed, proposalReason{"plugin_stopped", map[string]string{"plugin": stopped.Plugin, "point": stopped.Point},
			fmt.Sprintf("the plugin %s stopped it at %s", stopped.Plugin, stopped.Point)}
	case errors.Is(err, ErrForbidden):
		return proposalFailed, proposalReason{"not_allowed", nil, "not allowed"}
	case errors.Is(err, ErrDisabled):
		return proposalFailed, proposalReason{"channel_disabled", nil, "the channel is not enabled"}
	case errors.Is(err, ErrNotFound):
		return proposalFailed, proposalReason{"no_thread", nil, "no such thread"}
	case errors.Is(err, control.ErrUnknownAgent):
		return proposalFailed, proposalReason{"unknown_agent", nil, "unknown agent"}
	case errors.Is(err, control.ErrUnknownEffort):
		return proposalFailed, proposalReason{"unknown_effort", nil, "unknown effort"}
	case errors.Is(err, errInputCopies):
		return proposalFailed, proposalReason{"input_copies", nil, errInputCopies.Error()}
	case errors.Is(err, errScopeMachineForbidden):
		return proposalFailed, proposalReason{"scope_machine_forbidden", nil, "the scope does not permit the local machine"}
	case errors.Is(err, errMachineNotConfigured):
		return proposalFailed, proposalReason{"machine_not_configured", nil, "the requested machine is not configured"}
	case errors.Is(err, errMachineRefused):
		return proposalFailed, proposalReason{"machine_refused", nil, "the requested machine refused the start"}
	case errors.Is(err, errSupervisorThreadOpen):
		return proposalFailed, proposalReason{"supervisor_thread_open", nil, "another supervisor's own thread of the scope is open"}
	case errors.Is(err, session.ErrRefused):
		// The thread's session takes no input in its state, as one that
		// failed or is not started yet.
		return proposalFailed, proposalReason{"no_input", nil, "the thread takes no input in its state"}
	}
	return "", proposalReason{}
}

// openProposals appends to reqs the open proposals shown in thread id, as
// approvals with the choices Approve and Refuse, oldest first, and those
// approved whose outcome is not stored yet, which the next answer runs
// again; their text is left out for a caller that may not read text.
func (c *Core) openProposals(ctx context.Context, id control.ThreadID, reqs []control.Request, noText bool) ([]control.Request, error) {
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT id, handle, action, target, call FROM proposals WHERE asks_in = ? AND state IN ('open', 'approved') ORDER BY id`, id)
	if err != nil {
		return reqs, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			number       int64
			r            control.Request
			action, call string
			target       sql.NullInt64
		)
		if err := rows.Scan(&number, &r.ID, &action, &target, &call); err != nil {
			return reqs, err
		}
		r.Kind = control.Approval
		if !noText {
			var p proposalCall
			json.Unmarshal([]byte(call), &p) // written by propose
			if action == "start" {
				var with []string
				if p.Model != "" {
					with = append(with, "model "+p.Model)
				}
				if p.Effort != "" {
					with = append(with, "effort "+p.Effort)
				}
				repo := p.Repo
				if len(with) > 0 {
					repo += " (" + strings.Join(with, ", ") + ")"
				}
				what := "a thread"
				if p.Research {
					what = "a read-only research thread, without the repository's settings,"
				}
				r.Text = fmt.Sprintf("Proposal %d: start %s in %s? %s", number, what, repo, p.Text)
			} else if p.Deferred != 0 {
				r.Text = fmt.Sprintf("Proposal %d: queue deferred instruction %d for the same worker of thread %d? %s", number, p.Deferred, target.Int64, p.Text)
			} else {
				r.Text = fmt.Sprintf("Proposal %d: send to thread %d? %s", number, target.Int64, p.Text)
			}
		}
		r.Choices = []control.Choice{{Label: "Approve", Token: "approve"}, {Label: "Refuse", Token: "refuse"}}
		reqs = append(reqs, r)
	}
	return reqs, rows.Err()
}

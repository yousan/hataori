// Package relay logs an agent in again for the instance's owner, who is
// usually not at the host (design, section 4.7). It runs the agent's own
// login command as a child of the daemon, on pipes, hands the sign-in link
// to the owner and the owner's code to the command, and reports the result.
//
// The link and the code exist only in memory and in what the owner's
// client is given. Nothing here writes either to the database, the event
// log, a log line or a file; the log says only that a code arrived and how
// long it was. The relay is offered to in-process clients only, and only
// to the owner: it is not part of the control API.
package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// Errors of the relay's operations.
var (
	ErrForbidden  = errors.New("relay: only the owner may log the agent in")
	ErrNoLogin    = errors.New("relay: the agent cannot be logged in from here")
	ErrNotWaiting = errors.New("relay: not waiting for a code")
	ErrBack       = errors.New("relay: that login is back")
	ErrNotACode   = errors.New("relay: a code is one word without spaces")
)

// Outcome is how a login flow ended.
type Outcome string

// The outcomes.
const (
	LoggedIn Outcome = "logged in"  // the command ended cleanly and the agent's status says logged in
	Failed   Outcome = "failed"     // it did not; Detail says how
	Expired  Outcome = "expired"    // no code came in time; the command was stopped
	Restored Outcome = "login back" // the outage closed some other way, such as a login at the host
	Stopped  Outcome = "stopped"    // a new flow replaced it, or the relay ended
)

// Update is what the owner's client is told about a flow. Each flow sends
// one Update with Link (unless the command prints none), another with the
// same Link and ShowCode if the code arrives later, any number with Refused,
// and one last with Done.
type Update struct {
	Agent    string
	Outage   int64     // the outage the flow is for; 0 when it was started for none
	Link     string    // the sign-in link
	NoCode   bool      // the login takes no code back
	ShowCode string    // a code to show beside it, if the agent gives one
	Expires  time.Time // with Link: until when a code is taken
	Refused  string    // the command's own line refusing a code
	Done     Outcome   // set on the last Update of a flow
	Detail   string    // with Failed: why
}

// Relay runs login flows for the agents of one instance.
type Relay struct {
	Store    *store.Store
	Adapters map[string]agent.Adapter // by registered name
	// People finds the owner: only the owner's id may start a flow or give
	// a code (design, section 4.7).
	People *people.Directory
	// Notify receives updates in enqueue order, outside the relay's locks.
	// A callback may call Start or Code, but must not wait for another callback.
	// Set it before using the relay. Without one, outages start no flow.
	Notify func(Update)
	// Pending updates exist only in memory; consumed entries are cleared.
	notifyMu  sync.Mutex
	pending   []Update
	notifying bool

	Timeout time.Duration // for the owner's code; 10 minutes when zero
	Off     bool          // the config switched the relay off: outages do not start flows
	Log     *slog.Logger
	// Guard is the argv prefix that runs the login command under GuardMain
	// outside Linux, so it ends when the daemon dies. When empty, nothing
	// ends it there when the daemon dies.
	Guard []string

	startMu sync.Mutex // one start at a time, so that no flow is left untracked
	mu      sync.Mutex
	flows   map[session.Login]*flow
}

func (r *Relay) timeout() time.Duration {
	if r.Timeout > 0 {
		return r.Timeout
	}
	return 10 * time.Minute
}

// flow is one run of an agent's login command.
type flow struct {
	account session.Login // what it logs in
	outage  int64         // the outage it is for; 0 for none
	login   agent.LoginFlow
	adapter agent.Adapter
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	expires time.Time     // until when a code is taken; the command is stopped then
	since   uint64        // the last event position when it started: older events are not about it
	read    chan struct{} // closed when all its output is decoded

	mu       sync.Mutex
	noCode   bool   // the command takes no code back
	sentCode bool   // a code has been handed to the command
	link     string // the link printed by the command
	showCode string // the code to enter on the link's page
	refusal  string // the no-code command's error line, for a failed end
	waiting  bool   // the command asked for a code and has not had one since
	done     bool
	end      Outcome // why the relay ended it, if it did
	exited   chan struct{}
}

// update is an Update about the flow that says nothing yet.
func (f *flow) update() Update { return Update{Agent: f.account.Agent, Outage: f.outage} }

// shown is the Update with the flow's link. f.mu is held.
func (f *flow) shown() Update {
	u := f.update()
	u.Link, u.ShowCode, u.Expires, u.NoCode = f.link, f.showCode, f.expires, f.noCode
	return u
}

// Run starts a flow when a login outage opens, and ends a waiting flow
// when the outage closes some other way, until ctx ends. Outages that
// opened before Run are left alone: the owner starts a flow for them.
func (r *Relay) Run(ctx context.Context) error {
	var head uint64
	if err := r.Store.DB.QueryRowContext(ctx, `SELECT coalesce(max(pos), 0) FROM events`).Scan(&head); err != nil {
		return err
	}
	evs := make(chan control.Event)
	errc := make(chan error, 1)
	go func() {
		errc <- r.Store.Follow(ctx, control.Filter{}, head, evs)
		close(evs)
	}()
	defer r.stopAll()
	for e := range evs {
		var d struct {
			Agent  string `json:"agent"`
			Outage int64  `json:"outage"`
		}
		switch e.Kind {
		case session.KindLoginLost, session.KindLoginRestored:
		default:
			continue
		}
		json.Unmarshal(e.Data, &d)
		l, err := r.account(ctx, d.Agent, d.Outage)
		if err != nil {
			if ctx.Err() == nil {
				r.Log.Error("login relay", "agent", d.Agent, "err", err)
			}
			continue
		}
		switch e.Kind {
		case session.KindLoginLost:
			if !r.Off && r.Notify != nil {
				if err := r.start(ctx, l, d.Outage); err != nil && !errors.Is(err, ErrNoLogin) && !errors.Is(err, ErrBack) {
					r.Log.Error("login relay", "agent", d.Agent, "err", err)
				}
			}
		case session.KindLoginRestored:
			r.mu.Lock()
			f := r.flows[l]
			r.mu.Unlock()
			if f != nil && e.Pos > f.since { // not an outage that closed before this flow
				r.endFlow(f, Restored)
			}
		}
	}
	if err := <-errc; err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// isOwner reports whether from, a "<client>:<id>", is one of the owner's ids.
func (r *Relay) isOwner(from string) bool {
	name, ok := r.People.Resolve(from)
	return ok && name == r.People.Owner()
}

// account is the login whose outage it is, and the agent's own for no
// outage.
func (r *Relay) account(ctx context.Context, agentName string, outage int64) (session.Login, error) {
	if outage == 0 {
		return session.Login{Agent: agentName}, nil
	}
	l, ok, err := session.OutageLogin(ctx, r.Store.DB, outage)
	if err != nil {
		return session.Login{}, err
	}
	if !ok || l.Agent != agentName {
		return session.Login{}, fmt.Errorf("relay: %s has no login outage %d", agentName, outage)
	}
	return l, nil
}

// Start starts a new login flow for the login whose outage it is (the
// agent's own for 0), for from, the "<client>:<id>" of who asks, ending any
// flow of that login that runs. It is the owner's way to try again. ErrBack
// means that the outage has closed.
func (r *Relay) Start(ctx context.Context, from, agentName string, outage int64) error {
	if !r.isOwner(from) {
		r.Log.Warn("login relay refused", "op", "start", "from", from)
		return ErrForbidden
	}
	l, err := r.account(ctx, agentName, outage)
	if err != nil {
		return err
	}
	return r.start(ctx, l, outage)
}

// Code hands a code to the login command for the outage (the agent's own
// login for 0), from from, the "<client>:<id>" of who sent it. It is refused,
// and nothing is written, unless the command has asked for a code and the
// code is one word without spaces.
func (r *Relay) Code(ctx context.Context, from, agentName string, outage int64, code string) error {
	if !r.isOwner(from) {
		r.Log.Warn("login relay refused", "op", "code", "from", from)
		return ErrForbidden
	}
	l, err := r.account(ctx, agentName, outage)
	if err != nil {
		return err
	}
	r.mu.Lock()
	f := r.flows[l]
	r.mu.Unlock()
	if f == nil || f.noCode {
		return ErrNotWaiting
	}
	if code == "" || strings.IndexFunc(code, func(c rune) bool { return unicode.IsSpace(c) || !unicode.IsPrint(c) }) >= 0 {
		return ErrNotACode
	}
	b, err := f.login.LoginCode(code)
	if err != nil {
		return ErrNotACode
	}
	f.mu.Lock()
	if !f.waiting || f.done || f.end != "" {
		f.mu.Unlock()
		return ErrNotWaiting
	}
	f.waiting = false
	f.sentCode = true
	f.mu.Unlock()
	r.Log.Info("login code arrived", "agent", agentName, "length", len(code))
	// Written without the flow's lock: a command that stops reading can
	// still be stopped, which ends this write.
	if _, err := f.stdin.Write(b); err != nil {
		return fmt.Errorf("relay: hand the code to the login command: %w", err)
	}
	return nil
}

// start starts a flow for the login and its open outage, which must be outage
// unless that is 0.
func (r *Relay) start(ctx context.Context, account session.Login, outage int64) error {
	r.startMu.Lock()
	defer r.startMu.Unlock()
	ad := r.Adapters[account.Agent]
	lf, ok := ad.(agent.LoginFlow)
	if !ok {
		return ErrNoLogin
	}
	l, err := lf.LoginLaunch(agent.Spec{ConfigDir: account.Dir})
	if err != nil {
		return fmt.Errorf("relay: %w", err)
	}
	if len(l.Argv) == 0 || l.Terminal {
		return fmt.Errorf("relay: %s: the login command must run on pipes", account.Agent)
	}
	var since uint64
	if err := r.Store.DB.QueryRowContext(ctx, `SELECT coalesce(max(pos), 0) FROM events`).Scan(&since); err != nil {
		return err
	}
	open, err := session.OpenOutage(ctx, r.Store.DB, account)
	if err != nil {
		return err
	}
	if outage != 0 && outage != open {
		// It closed: nothing shows a link for it or ends its flow, and the
		// flow of a later outage of the login is not replaced.
		return ErrBack
	}
	r.end(account, Stopped)

	argv := l.Argv
	var guardRead, guardWrite *os.File
	if useGuard() && len(r.Guard) > 0 {
		guardRead, guardWrite, err = os.Pipe()
		if err != nil {
			return err
		}
		defer guardRead.Close()
		argv = append(append([]string{}, r.Guard...), l.Argv...)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	if guardRead != nil {
		cmd.ExtraFiles = []*os.File{guardRead}
	}
	cmd.Env = l.Env
	cmd.SysProcAttr = procAttr() // its own group, so that all of it can be stopped
	stdin, err := cmd.StdinPipe()
	if err != nil {
		if guardWrite != nil {
			guardWrite.Close()
		}
		return err
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw // the refusal may come on either
	_, codeErr := lf.LoginCode("")
	f := &flow{noCode: errors.Is(codeErr, agent.ErrNoCodeBack), account: account, login: lf, adapter: ad, cmd: cmd, stdin: stdin, exited: make(chan struct{}),
		read: make(chan struct{}), expires: time.Now().Add(r.timeout()), outage: open, since: since}
	// The command is started and waited for by one goroutine that keeps its
	// OS thread: the kernel sends the parent-death signal when the thread
	// that started the command ends, so it must live as long as the command.
	r.mu.Lock()
	if r.flows == nil {
		r.flows = map[session.Login]*flow{}
	}
	r.flows[account] = f // before it starts, so that its end finds it
	r.mu.Unlock()
	started := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := cmd.Start(); err != nil {
			if guardWrite != nil {
				guardWrite.Close()
			}
			pw.Close()
			started <- err
			return
		}
		if guardRead != nil {
			guardRead.Close()
		}
		started <- nil
		err := cmd.Wait()
		if guardWrite != nil {
			guardWrite.Close()
		}
		pw.Close()
		<-f.read // every line it printed is decoded before the end is decided
		r.finish(f, err)
	}()
	if err := <-started; err != nil {
		r.mu.Lock()
		delete(r.flows, account)
		r.mu.Unlock()
		return fmt.Errorf("relay: start the login command: %w", err)
	}
	r.Log.Info("login relay started", "agent", account.Agent, "outage", f.outage)

	go r.read(f, pr)
	go func() {
		select {
		case <-time.After(time.Until(f.expires)):
			r.endFlow(f, Expired)
		case <-f.exited:
		case <-ctx.Done():
			r.endFlow(f, Stopped)
		}
	}()
	return nil
}

// read decodes what the command prints. A line the command has not ended
// yet, such as a prompt, is decoded as well.
func (r *Relay) read(f *flow, out io.Reader) {
	defer close(f.read)
	var pending []byte
	buf := make([]byte, 4096)
	for {
		n, err := out.Read(buf)
		pending = append(pending, buf[:n]...)
		for {
			i := bytes.IndexByte(pending, '\n')
			if i < 0 {
				break
			}
			r.line(f, pending[:i])
			pending = pending[i+1:]
		}
		if len(pending) > 0 {
			if st := f.login.LoginDecode(pending); st.WantsCode {
				r.line(f, pending)
				pending = nil
			}
		}
		if err != nil {
			return
		}
	}
}

func (r *Relay) line(f *flow, l []byte) {
	st := f.login.LoginDecode(l)
	f.mu.Lock()
	if f.done {
		f.mu.Unlock()
		return
	}
	if st.WantsCode && !f.noCode {
		f.waiting = true
	}
	var u Update
	if st.Link != "" {
		f.link, f.showCode = st.Link, st.ShowCode
		u = f.shown()
	} else if st.ShowCode != "" && f.link != "" && f.showCode == "" && !f.sentCode {
		f.showCode = st.ShowCode
		u = f.shown()
	} else if st.Refused != "" {
		if f.noCode {
			f.refusal = st.Refused
		} else {
			u = f.update()
			u.Refused = st.Refused
		}
	}
	f.mu.Unlock()
	if u.Link != "" || u.Refused != "" {
		r.notify(u)
	}
}

// finish decides a flow whose command ended. The flow stays the account's
// current one until its terminal update is queued. Replacement output can
// then only be queued after that update, even if its callback is still busy.
func (r *Relay) finish(f *flow, waitErr error) {
	f.mu.Lock()
	end := f.end
	f.done = true
	f.mu.Unlock()
	u := f.update()
	u.Done = end
	if end == "" {
		u = r.decide(f, waitErr)
	}
	r.Log.Info("login relay ended", "agent", f.account.Agent, "outage", f.outage, "outcome", string(u.Done))
	r.mu.Lock()
	// Enqueue before releasing the account, while keeping callbacks' state
	// queries behind the removal below. notify never waits for a callback.
	r.notify(u)
	if r.flows[f.account] == f {
		delete(r.flows, f.account)
	}
	r.mu.Unlock()
	close(f.exited)
}

// decide says how a command that ended by itself went, and closes the
// outage when the agent is logged in.
func (r *Relay) decide(f *flow, waitErr error) Update {
	u := f.update()
	u.Done = Failed
	if waitErr != nil {
		u.Detail = "the login command failed: " + waitErr.Error()
		if f.noCode && f.refusal != "" {
			u.Detail = f.refusal
		}
		return u
	}
	h, err := f.adapter.Probe(context.Background(), agent.Spec{ConfigDir: f.account.Dir})
	switch {
	case err != nil:
		u.Detail = "the status check failed: " + err.Error()
	case !h.LoggedIn:
		u.Detail = "the login command ended, but the agent is not logged in"
	default:
		if err := r.Store.Update(context.Background(), func(tx *store.Tx) error {
			_, err := session.CloseLoginOutage(context.Background(), tx, f.account)
			return err
		}); err != nil {
			r.Log.Error("login relay: closing the outage", "agent", f.account.Agent, "err", err)
			u.Detail = "logged in, but the outage could not be closed: " + err.Error()
			return u
		}
		u.Done = LoggedIn
	}
	return u
}

// end stops the account's running flow, if any, as outcome.
func (r *Relay) end(account session.Login, outcome Outcome) {
	r.mu.Lock()
	f := r.flows[account]
	r.mu.Unlock()
	if f != nil {
		r.endFlow(f, outcome)
	}
}

// endFlow stops the command's whole process group and waits for its terminal
// update to be queued, not for client callback completion. A callback can
// therefore restart a flow without waiting for its own return.
func (r *Relay) endFlow(f *flow, outcome Outcome) {
	f.mu.Lock()
	if f.done || f.end != "" {
		f.mu.Unlock()
		<-f.exited
		return
	}
	f.end = outcome
	f.mu.Unlock()
	syscall.Kill(-f.cmd.Process.Pid, syscall.SIGKILL)
	<-f.exited
}

func (r *Relay) stopAll() {
	r.mu.Lock()
	var fs []*flow
	for _, f := range r.flows {
		fs = append(fs, f)
	}
	r.mu.Unlock()
	for _, f := range fs {
		r.endFlow(f, Stopped)
	}
}

func (r *Relay) notify(u Update) {
	if r.Notify == nil {
		return
	}
	r.notifyMu.Lock()
	r.pending = append(r.pending, u)
	if !r.notifying {
		r.notifying = true
		go r.deliver()
	}
	r.notifyMu.Unlock()
}

func (r *Relay) deliver() {
	for {
		r.notifyMu.Lock()
		if len(r.pending) == 0 {
			r.pending = nil
			r.notifying = false
			r.notifyMu.Unlock()
			return
		}
		u := r.pending[0]
		r.pending[0] = Update{}
		r.pending = r.pending[1:]
		r.notifyMu.Unlock()
		r.Notify(u)
	}
}

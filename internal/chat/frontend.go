package chat

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// Scope is the chat front end's config of one scope, a channel. Who may
// act in it is not the front end's to decide: the core checks every input
// against the people config (design, section 5.1).
type Scope struct {
	// Setting is the config key that names the channel, such as
	// "scopes[0].key", for a line that says what to change; empty when the
	// config does not name it.
	Setting string
	Enabled bool
	Calls   string
	Repo    string
	// Conversations allows new conversations; existing ones keep accepting input.
	Conversations bool
	Unlisted      bool // no orders or ordinary starts; conversations may still run
	// Language is the scope's chat language, "en" or "ja"; empty inherits
	// the front end's Language.
	Language string
}

// FrontEnd shows threads in one chat service. It is the surface.Sink of its
// driver and the control.ScopeOwner of its scopes.
type FrontEnd struct {
	// ReportDraft is nil when automatic offers are disabled. It reads only the
	// private report metadata, never conversation contents.
	ReportDraft func(context.Context, int64, uint64) (report.Draft, uint64, error)
	// ReportSummary runs only for an authenticated owner choice on its offer.
	ReportSummary     func(context.Context, int64, uint64) (report.Draft, error)
	ReportTracker     *report.Tracker
	ReportPrivacyNote string
	Name              string // the client's name, as scopes name their owner
	Driver            surface.Driver
	Outbox            *Outbox
	API               func(control.Caller) control.API // the core, as one caller
	Trigger           string                           // the word that starts a thread
	Language          string                           // instance chat language; empty inherits en

	// AnswerPolicies is keyed by source scope, also for cross-client show_in.
	AnswerPolicies map[string]AnswerPolicy
	// People is the instance's people config. The front end uses it only
	// to find the owner: whether a direct message is the owner's, the
	// owner's id on this service to send the login alert to, and whose
	// message in a closed thread is held with a Reopen button, and a known
	// recipient's chat language. It checks no input against it.
	People *people.Directory
	Scopes map[string]Scope // by channel
	// ShowIn lists, by channel of this client, the scopes of other channels
	// whose show_in names it: their threads may be attached there.
	ShowIn map[string][]string
	// ArchiveWhenAsleep holds the scopes, of any client, whose threads'
	// chat threads are archived when the thread goes asleep or is closed,
	// and un-archived when it is woken (archiveRows): those that the client
	// opened, also a chat thread of this client that shows another client's
	// scope.
	ArchiveWhenAsleep map[string]bool
	// Supervisors is what the front end does with the posts of each
	// scope's supervisor, by scope, of any client: a link here may show
	// another client's scope (#657).
	Supervisors map[string]Posts
	// Languages is the configured language of each scope, of any client,
	// by scope: a link here may show another client's scope, whose
	// messages are in its language (ScopeLanguage).
	Languages map[string]string
	// CheckCall authorizes before the front end asks the service or stores a call.
	CheckCall func(scope, from string) error
	// Converse starts or retries a conversation as the message's author.
	Converse func(ctx context.Context, scope, thread, key, from, text string, at time.Time) (control.ThreadID, error)
	// Retry keeps the resolved thread and scope, including through a show_in link.
	Retry func(ctx context.Context, scope string, id control.ThreadID, key, from string, in control.Input) error
	// Supervisor returns a scope's supervisor's own thread, 0 when it has
	// none: what a message in an earlier one that is closed names
	// (core.Core.SupervisorThread). Nil: no thread is named.
	Supervisor func(ctx context.Context, scope string) (control.ThreadID, control.State, error)
	Log        *slog.Logger

	// Tick checks status cards; one second when zero.
	Tick time.Duration
	// DashboardURL is the configured dashboard address, without credentials.
	DashboardURL string
	// FileRoots returns the directories a session's files may be handed
	// over from: the thread's workspace and the session's state
	// directory, or for a confined thread only its own directory. A file
	// elsewhere, also through a symbolic link, is refused; without
	// FileRoots every file is.
	FileRoots func(ctx context.Context, thread control.ThreadID, session int64) ([]string, error)
	// ConfinedFiles reports whether thread was started confined, so that
	// its files come only from the roots FileRoots gives it. A copy kept
	// from an earlier read of one of its file_out events is then posted
	// again only when it was taken under that policy; any other copy is
	// left where it is and the file is checked again. An error posts none
	// of the event's files. A confined thread's roots are spelled without
	// links, and a root that no longer resolves to itself, replaced by a
	// link after it was given, holds no file. Nil: no thread is confined.
	ConfinedFiles func(ctx context.Context, thread control.ThreadID) (bool, error)
	// FileDir is where the front end keeps the copies of the files it
	// posts, taken when it checks them. Without it no file is posted.
	FileDir string
	// ProgressLogs overrides detailed activity publication by source scope.
	// A missing scope is enabled. It does not change ordinary replies.
	ProgressLogs map[string]bool
	// ProgressLogModes overrides legacy booleans by source scope. Read at startup.
	ProgressLogModes map[string]activity.Mode

	// Drivers returns the driver of a client, this front end's or another's,
	// for reading the text of a message given there; nil for one there is
	// not. Without it only this front end's own messages are read.
	Drivers func(client string) surface.Driver

	// Instance names the instance in the owner's login message. Relay is
	// the login relay; nil when the config switched it off, and the
	// message then has no link and no button.
	Instance string
	Relay    LoginRelay
	// SignInWay is the dashboard listener a sign-in link asked for in chat
	// is for: control.WayWeb when the instance has a web listener, since a
	// loopback link is of no use on a phone; empty otherwise.
	SignInWay control.Way
	// SignInHost is the actual host running this instance, for private
	// loopback-link guidance. Empty means unknown; never infer it from a URL.
	SignInHost string

	loginOnce sync.Once
	login     *logins

	inboundOnce sync.Once
	in          *inbound
	opening     sync.Mutex       // held while a trigger's thread is looked up or opened
	pressing    sync.Map         // the Stop and Reopen buttons whose press is being handled
	reopening   sync.Map         // by thread: the mutex of its Reopen presses
	renames     renames          // the names of conversations still to record
	layout      layoutState      // the chat's layout being recorded (layout.go)
	Now         func() time.Time // the clock; time.Now when nil

	// RetryFirst is how long the front end waits before it runs its
	// driver again after the driver's Run failed, doubling at each failure
	// in a row up to RetryMax; 1s and 1 min when zero. While it keeps
	// failing, it logs at most one line per LogEvery (1 min when zero).
	RetryFirst, RetryMax, LogEvery time.Duration

	conn    conn    // whether the driver is connected (State)
	serving serving // what logServing said last

	// AgentStatusChoices reads eligible alternatives for the owner's /agent
	// status reply. Nil means unavailable; a successful empty list means none.
	AgentStatusChoices func(context.Context, control.Caller, control.ThreadID) ([]string, error)

	ctx context.Context
	// bg counts the goroutines the driver's calls start (Connected's
	// catch-up and its retry); Run returns only once they have ended.
	bg sync.WaitGroup
}

var (
	_ surface.Sink         = (*FrontEnd)(nil)
	_ surface.Reconnected  = (*FrontEnd)(nil)
	_ surface.Disconnected = (*FrontEnd)(nil)
	_ control.ScopeOwner   = (*FrontEnd)(nil)
	_ control.Connection   = (*FrontEnd)(nil)
)

// Run connects the driver, shows the events of its scopes and sends the
// outbox until ctx ends. A driver whose Run fails, at the start or later,
// is run again after a delay (runDriver), for as long as ctx lasts. Only a
// driver whose credential is for another identity than the configured one
// ends Run, with that error; nothing is started before that is checked, so
// that nothing is posted as another identity and the pending rows of the
// outbox stay as they are.
func (f *FrontEnd) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	f.ctx = ctx
	f.conn.down(f.now()) // not connected until the driver says so
	f.inboundState().started()
	if err := f.checkIdentity(ctx); err != nil || ctx.Err() != nil {
		return err
	}
	f.Outbox.init() // its defaults, before the goroutines below read them
	for ctx.Err() == nil {
		err := f.settleLinks(ctx)
		if err == nil {
			break
		}
		if ctx.Err() == nil {
			f.Log.Error("chat: nothing is posted before this succeeds", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	var wg sync.WaitGroup
	wg.Add(5)
	go func() { defer wg.Done(); f.runCatchUp(ctx) }()
	go func() { defer wg.Done(); f.Outbox.Run(ctx) }()
	go func() { defer wg.Done(); f.runLogins(ctx) }()
	go func() { defer wg.Done(); f.runReportOffers(ctx) }()
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			if err := f.show(ctx); err != nil && ctx.Err() == nil {
				f.Log.Error("chat: reading events", "err", err)
			}
			select { // and start again from the stored cursor
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}()
	err := f.runDriver(ctx)
	cancel() // ctx ended, or the driver may not go on: stop the rest too
	wg.Wait()
	f.bg.Wait()
	return err
}

func (f *FrontEnd) context() context.Context {
	if f.ctx == nil {
		return context.Background()
	}
	return f.ctx
}

// NewThread opens a chat thread in the channel scope and returns it as the
// thread's first link. The core calls it once a Start is allowed. For a
// trigger's Start, whose key is the trigger message's id, the thread is
// opened from the trigger message (threadOf); for one another client
// makes, in the channel.
func (f *FrontEnd) NewThread(ctx context.Context, scope, key, title string) (control.LinkRef, bool, error) {
	var n int
	err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_triggers WHERE client = ? AND channel = ? AND message = ?`,
		f.Name, scope, key).Scan(&n)
	if err != nil {
		return control.LinkRef{}, false, err
	}
	thread := ""
	var opened bool
	if n > 0 {
		thread, opened, err = f.threadOf(ctx, surface.MessageRef{Conv: surface.Conversation{Channel: scope}, ID: key}, title)
	} else {
		var conv surface.Conversation
		conv, opened, err = f.Driver.OpenThread(ctx, surface.Conversation{Channel: scope}, title)
		thread = conv.Thread
	}
	if err != nil {
		return control.LinkRef{}, false, err
	}
	return control.LinkRef{Client: f.Name, Channel: scope, Thread: thread}, opened, nil
}

// from is the id the core resolves an author's input by.
func (f *FrontEnd) from(a surface.Author) string { return people.Join(f.Name, a.ID) }

// owner reports whether author is the owner, by the people config.
func (f *FrontEnd) owner(a surface.Author) bool {
	name, ok := f.People.Resolve(f.from(a))
	return ok && name == f.People.Owner()
}

// ownerPrincipal is the principal of the front end's own reads.
func (f *FrontEnd) ownerPrincipal() control.Principal { return control.Principal(f.People.Owner()) }

// Message handles an inbound message. In a channel, a trigger starts a
// thread; in a thread, a message is a follow-up; a direct message may be
// a login code; everything else is ignored.
func (f *FrontEnd) Message(in surface.Inbound) {
	if in.Direct {
		if !in.Service {
			f.direct(in)
		}
		return
	}
	f.receive(in)
}

// handle handles a message in a channel or a thread. An error means it was
// not handled and may be tried again: the cursor stays before it.
func (f *FrontEnd) handle(in surface.Inbound) error {
	if in.Service {
		return nil
	}
	if f.Scopes[in.Ref.Conv.Channel].Unlisted && in.Author.Kind != surface.Person {
		return nil
	}
	if in.Ref.Conv.Thread != "" {
		if done, err := f.textCommandOnce(f.context(), in); done || err != nil {
			return err
		}
		return f.followUp(in)
	}
	ctx := f.context()
	channel := in.Ref.Conv.Channel
	// A message delivered again (after an outage, or edited since) starts
	// what it started the first time.
	text, seen, err := f.stored(ctx, in.Ref)
	if err != nil {
		f.Log.Error("trigger: reading stored messages", "scope", channel, "message", in.Ref.ID, "err", err)
		return err
	}
	if !seen {
		if done, err := f.textCommandOnce(ctx, in); done || err != nil {
			return err
		}
		text = in.Text
		if in.Call {
			text = stripOwnMentions(in)
		}
		text = f.workerCallOrder(in, text)
	}
	o, ok := parseTrigger(f.Trigger, text)
	if !ok {
		return f.call(in)
	}
	o = f.newWords(o)
	if arg, ok := attachArg(o); ok && !f.Driver.Limits().Commands {
		// On a surface without commands only; a refusal shows nothing. A
		// bot account's post is no one's request.
		if in.Author.Kind == surface.Bot {
			return nil
		}
		return f.attach(ctx, in.Ref.Conv, in.Author, arg, in.Ref.ID, nil)
	}
	refuse := func(reason string) {
		f.Log.Warn("trigger ignored", "reason", reason, "scope", channel,
			"author", in.Author.ID, "message", in.Ref.ID)
	}
	// Whether the author may start a thread is the core's to decide, in
	// Start; a refused trigger opens nothing.
	sc, known := f.Scopes[channel]
	switch {
	case in.Author.Kind == surface.Bot:
		refuse("the author is a bot account")
		return nil
	case !known || !sc.Enabled || sc.Unlisted:
		refuse("the scope is not enabled")
		return nil
	case o.Repo == "":
		refuse("no repo:<url> on the trigger line")
		return f.incompleteOrder(ctx, in, o)
	case o.Prompt == "":
		refuse("no prompt")
		return f.incompleteOrder(ctx, in, o)
	}
	var n int64
	if text, n, err = f.remember(ctx, in.Ref, text); err != nil {
		f.Log.Error("trigger: storing the message", "scope", channel, "message", in.Ref.ID, "err", err)
		return err
	}
	if o, ok = parseTrigger(f.Trigger, text); !ok {
		return nil // stored by a concurrent delivery of another text
	}
	ref := in.Ref
	_, err = f.start(ctx, request{author: in.Author, conv: in.Ref.Conv, key: in.Ref.ID, at: in.Time, reply: &ref, files: attachmentsOf(in)}, f.newWords(o), n)
	return err
}

// incompleteOrder tells the owner, once, what their order lacks: o has no
// repository or no prompt, and started nothing. Anyone else's order stays
// unanswered, as every refusal of theirs does.
func (f *FrontEnd) incompleteOrder(ctx context.Context, in surface.Inbound, o order) error {
	if in.Author.Kind != surface.Person || !f.owner(in.Author) {
		return nil
	}
	channel := in.Ref.Conv.Channel
	if o.Repo == "" {
		repo := cmp.Or(f.Scopes[channel].Repo, "<url>")
		return f.refusedNotice(ctx, in, f.commandLine(channel, "command.new.no_repository", map[string]string{"trigger": f.Trigger, "repo": repo},
			"Nothing was started: the order names no repository. Write it as `"+f.Trigger+" repo:"+repo+" what to do`."))
	}
	return f.refusedNotice(ctx, in, f.commandLine(channel, "command.new.no_prompt", map[string]string{"trigger": f.Trigger},
		"Nothing was started: the order does not say what to do. Write it as `"+f.Trigger+" repo:<url> what to do`."))
}

// request is what asked for a Start: a trigger message, or a /new command.
type request struct {
	author surface.Author
	conv   surface.Conversation // where it was asked; its channel is the scope
	thread string               // an unlinked chat thread an order-call reuses; otherwise open one
	key    string               // the Start's key, under which chat_triggers keeps it
	at     time.Time            // the trigger message's service time; zero for a command
	reply  *surface.MessageRef  // what an answer replies to
	files  []control.IncomingFile
}

// refuseEffort answers a trigger whose effort the core does not know. It
// is not about an event: the row is keyed by event 0 and the trigger's
// number n, so a second delivery writes it once.
func (f *FrontEnd) refuseEffort(ctx context.Context, r request, o order, n int64) error {
	f.Log.Warn("trigger ignored", "reason", "unknown effort "+strconv.Quote(o.Effort), "scope", r.conv.Channel,
		"author", r.author.ID, "message", r.key)
	err := f.Outbox.Write(ctx, Row{Event: 0, Part: int(n), Conv: r.conv, Message: surface.Message{
		Text: f.commandLine(r.conv.Channel, "command.new.invalid_effort", map[string]string{
			"effort": strconv.Quote(o.Effort), "efforts": strings.Join(Efforts, ", "),
		}, "Nothing was started: effort "+strconv.Quote(o.Effort)+" is not one of "+strings.Join(Efforts, ", ")+"."),
		ReplyTo: r.reply}})
	if err != nil {
		f.Log.Error("trigger: writing the refusal", "message", r.key, "err", err)
	}
	return err
}

// refuseStopped answers a trigger whose Start a plugin stopped, naming the
// plugin and why; the core logged it. Nothing was started, so the reply
// is to the trigger, keyed by the trigger's number as an effort refusal
// is.
func (f *FrontEnd) refuseStopped(ctx context.Context, r request, n int64, err error) error {
	err = f.Outbox.Write(ctx, Row{Event: 0, Part: int(n), Conv: r.conv, Message: surface.Message{
		Text: f.stoppedNotice(r.conv.Channel, stoppedStart, err), ReplyTo: r.reply}})
	if err != nil {
		f.Log.Error("trigger: writing the refusal", "message", r.key, "err", err)
	}
	return err
}

// stored returns the text of a trigger message as it was first received.
func (f *FrontEnd) stored(ctx context.Context, ref surface.MessageRef) (string, bool, error) {
	var text string
	err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT text FROM chat_triggers WHERE client = ? AND channel = ? AND message = ?`,
		f.Name, ref.Conv.Channel, ref.ID).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return text, err == nil, err
}

// remember stores the text of a trigger message the first time it is
// received, and returns the text stored and the trigger's number.
func (f *FrontEnd) remember(ctx context.Context, ref surface.MessageRef, text string) (string, int64, error) {
	var n int64
	err := f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO chat_triggers (client, channel, message, text, received_at)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`, f.Name, ref.Conv.Channel, ref.ID, text, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT rowid, text FROM chat_triggers WHERE client = ? AND channel = ? AND message = ?`,
			f.Name, ref.Conv.Channel, ref.ID).Scan(&n, &text)
	})
	return text, n, err
}

// start starts the thread r asks for, and returns it; 0 when nothing was
// started.
func (f *FrontEnd) start(ctx context.Context, r request, o order, n int64) (control.ThreadID, error) {
	channel := r.conv.Channel
	api := f.API(control.Caller{Webhook: r.author.Kind == surface.Webhook, From: f.from(r.author), Scopes: []string{channel},
		May: control.OpRead | control.OpStart})
	// The trigger message gets the turn's lamp; a command has none, and
	// its prompt stands for it.
	s := sender{lamp: "message", msg: surface.MessageRef{Conv: surface.Conversation{Channel: channel}, ID: r.key}, ping: pingOf(r.author)}
	if strings.HasPrefix(r.key, commandKey) {
		s = sender{lamp: "prompt", ping: s.ping}
	}
	if err := f.rememberSender(ctx, r.key, s); err != nil {
		return 0, err
	}
	// In the channel, the core asks this front end to open a chat thread
	// on the trigger. An existing unlinked chat thread is linked in place.
	id, startErr := api.Start(ctx, control.StartRequest{Machine: o.Machine, Key: r.key, Scope: channel, Thread: r.thread, Repo: o.Repo,
		Agent: o.Agent, Model: o.Model, Effort: o.Effort, Input: control.Input{Text: o.Prompt, Attachments: r.files}, Since: r.at})
	// The owner is told of an agent hataori does not have; nobody else is.
	told := r.author.Kind == surface.Person && f.owner(r.author)
	switch {
	// An agent local's machines[].agents forbids is refused too, and is
	// answered below.
	case errors.Is(startErr, control.ErrForbidden), errors.Is(startErr, control.ErrUnknownAgent) && !errors.Is(startErr, session.ErrRefused) && !told:
		return 0, nil // the core logged it; nothing is shown to the author
	case errors.Is(startErr, control.ErrUnknownEffort):
		return 0, f.refuseEffort(ctx, r, o, n)
	case errors.Is(startErr, control.ErrStopped):
		return 0, f.refuseStopped(ctx, r, n, startErr)
	}
	// A refusal is answered once, keyed by the trigger's number, and the
	// trigger is handled: delivered again it is not retried, and the
	// channel's later messages are not held behind it. The core refuses a
	// start without a machine too: an agent local's machines[].agents
	// forbids, or a scope whose machines exclude local (#2546). So does the
	// chat service, as when the driver's account may not open a thread
	// (#3053); that is logged too, as the answer may be refused as well.
	if id == 0 && (errors.Is(startErr, session.ErrRefused) || errors.Is(startErr, surface.ErrRefused) || errors.Is(startErr, control.ErrUnknownAgent)) {
		if errors.Is(startErr, surface.ErrRefused) {
			f.Log.Error("trigger: the chat service refused the start", "scope", channel, "message", r.key, "err", startErr)
		}
		err := f.Outbox.Write(ctx, Row{Event: 0, Part: int(n), Conv: r.conv, Message: surface.Message{Text: f.commandLine(channel, "command.new.refused", map[string]string{"reason": startErr.Error()}, "Nothing was started: "+startErr.Error()), ReplyTo: r.reply}})
		return 0, err
	}
	if id == 0 {
		f.Log.Error("trigger: start failed", "scope", channel, "message", r.key, "err", startErr)
		return 0, startErr
	}
	// The thread's rows are keyed by its first event, and what they show
	// is read from the thread's events, so a trigger delivered again
	// writes the same rows, which the outbox keeps once.
	out, err := startOutcome(ctx, api, id)
	if err != nil {
		f.Log.Error("trigger: reading the new thread", "thread", id, "err", err)
		return 0, err
	}
	conv, ok, err := f.convOf(ctx, id)
	if err == nil && !ok {
		err = fmt.Errorf("chat: thread %d has no link here", id)
	}
	if err != nil {
		f.Log.Error("trigger: reading the new thread", "thread", id, "err", err)
		return 0, err
	}
	rows := []Row{{Event: out.first, Part: 0, Conv: conv, Message: surface.Message{Text: o.Prompt, Quiet: true}}}
	switch {
	case out.failed != nil:
		// The event reader writes the same row when it reads the event.
		rows = append(rows, f.failedRow(*out.failed, conv, out.first, o.Repo))
	case startErr != nil:
		// Not recorded as the session's end: no event shows it. Its header
		// is in the language of the scope's threads.
		rows = append(rows, Row{Event: out.first, Part: 1, Conv: conv,
			Message: surface.Message{Text: f.threadText(channel, "thread.start.failed",
				map[string]string{"reason": f.verbatim(startErr.Error())})}})
	}
	if err := f.Outbox.Write(ctx, rows...); err != nil {
		f.Log.Error("trigger: writing the prompt", "thread", id, "err", err)
		return 0, err
	}
	return id, nil
}

// threadOf returns the chat thread of the trigger message ref: the one
// opened for it before, or one opened now from the message and stored
// with it, so that the trigger delivered again opens no second thread. A
// /new command is no message: its thread is opened in the channel alone.
// Its title is the prompt's first line; the driver cuts it to what the
// service takes.
func (f *FrontEnd) threadOf(ctx context.Context, ref surface.MessageRef, prompt string) (string, bool, error) {
	f.opening.Lock()
	defer f.opening.Unlock()
	db := f.Outbox.Store.DB
	var thread string
	var opened bool
	if err := db.QueryRowContext(ctx, `SELECT thread, opened FROM chat_triggers WHERE client = ? AND channel = ? AND message = ?`,
		f.Name, ref.Conv.Channel, ref.ID).Scan(&thread, &opened); err != nil {
		return "", false, err
	}
	if thread != "" {
		return thread, opened, nil
	}
	title, _, _ := strings.Cut(strings.TrimSpace(prompt), "\n")
	from := ref.ID
	if strings.HasPrefix(from, commandKey) {
		from = ""
	}
	conv, opened, err := f.Driver.OpenThread(ctx, surface.Conversation{Channel: ref.Conv.Channel, Thread: from}, strings.TrimSpace(title))
	if err != nil {
		return "", false, err
	}
	if _, err := db.ExecContext(ctx, `UPDATE chat_triggers SET thread = ?, opened = ? WHERE client = ? AND channel = ? AND message = ?`,
		conv.Thread, opened, f.Name, ref.Conv.Channel, ref.ID); err != nil {
		return "", false, err
	}
	return conv.Thread, opened, nil
}

var errNoEvent = errors.New("the thread has no events")

// startResult is what startOutcome reads of a thread's stored events.
type startResult struct {
	first   uint64       // the position of its first event
	session int64        // its first session
	failed  *startFailed // its first session's start failure, if it failed before it started
}

// startOutcome reads a new thread's stored events: the position of its
// first, and how its first session failed before it started, if it did.
func startOutcome(ctx context.Context, api control.API, id control.ThreadID) (startResult, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var out startResult
	evs, err := api.Events(ctx, control.Filter{Thread: id}, 0)
	if err != nil {
		return out, err
	}
	defer stopEvents(cancel, evs)
	for e := range evs {
		if e.Kind == control.CaughtUp {
			break
		}
		if out.first == 0 {
			out.first = e.Pos
			out.session = sessionOf(e)
		}
		if out.failed == nil {
			if sf, ok := startFailure(e); ok && sf.session == out.session {
				out.failed = &sf
			}
		} else if out.failed.replacedBy(e) {
			out.failed = nil
		}
	}
	if out.first == 0 {
		return out, fmt.Errorf("chat: thread %d: %w", id, errNoEvent)
	}
	return out, nil
}

// sessionOf is the session an event names, 0 for none.
func sessionOf(e control.Event) int64 {
	var d struct{ Session int64 }
	json.Unmarshal(e.Data, &d)
	return d.Session
}

// couldNotStart begins the message of a thread whose session could not
// start.
const couldNotStart = "This thread could not start: "

// startFailed is a session's change from creating to failed: it ended
// before it started.
type startFailed struct {
	pos     uint64 // the state event's position
	thread  control.ThreadID
	scope   string // the thread's
	session int64
	reason  string // as recorded, without the "start: " the core puts before its own
	detail  string // the event's detail, for a person
	// trust is the files a start-up dialog named, when they blocked the
	// start: the owner may trust them (trustbutton.go).
	trust []string
}

// startFailure reads e as a session's change from creating to failed.
func startFailure(e control.Event) (startFailed, bool) {
	if e.Kind != "state" {
		return startFailed{}, false
	}
	var d struct {
		Session                  int64
		From, To, Reason, Detail string
		Trust                    []string
	}
	if json.Unmarshal(e.Data, &d) != nil || d.From != string(control.Creating) || d.To != string(control.Failed) {
		return startFailed{}, false
	}
	return startFailed{pos: e.Pos, thread: e.Thread, scope: e.Scope, session: d.Session, reason: strings.TrimPrefix(d.Reason, "start: "),
		detail: d.Detail, trust: d.Trust}, true
}

// replacedBy reports whether e says that a new session took the place of the
// one that failed, for the reason it failed with: the agent no longer had its
// conversation. The thread did start then, and its session_replaced line says
// what happened (replacedLine), so the failure is not shown. A session that a
// choice replaced (trustbutton.go) has that choice as the reason, and its
// failure's message stays.
func (sf startFailed) replacedBy(e control.Event) bool {
	if e.Kind != "session_replaced" || e.Pos <= sf.pos {
		return false
	}
	var d struct {
		Session int64
		Reason  string
	}
	return json.Unmarshal(e.Data, &d) == nil && d.Session == sf.session && d.Reason == sf.reason
}

// failedRow is the one message the failure gets, keyed by its event, so
// that the trigger's start and the event reader write it once between
// them, and again after a restart write nothing. The failure of the
// thread's first session replies to the thread's prompt, at first, and so
// is posted after it. A start blocked by files the owner may trust carries
// the button that trusts them (trustbutton.go); repo is the thread's.
func (f *FrontEnd) failedRow(sf startFailed, conv surface.Conversation, first uint64, repo string) Row {
	r := Row{Event: sf.pos, Part: 0, Conv: conv, Message: f.failedMessage(sf, repo, true)}
	if first != 0 {
		r.ReplyToRow = &RowKey{Event: first, Part: 0}
	}
	return r
}

// failedText says why the session could not start: its reason, and the
// event's detail when that is text for a person, after the reason on its
// line, or below it when it has several lines. A detail of no dialog with
// control characters other than line breaks is terminal output, such as the
// screen of a start that timed out: the dashboard shows it, not the chat. A
// detail that is too long is shown up to a bound, and the message says so.
//
// A reason may hold remote git output or an agent's refusal (#788), so it
// is shown verbatim on its own lines.
// What the agent showed may hold text of the repository (#754), so it is
// shown verbatim: the lines that the detail of a dialog quotes ("> "), and
// any other detail whole, which is the agent's output.
func (f *FrontEnd) failedText(sf startFailed) string {
	t := couldNotStart + "\n" + f.verbatim(sf.reason)
	d, cut := readableDetail(sf.detail, len(sf.trust) > 0)
	if d == "" {
		return t
	}
	note := ""
	if cut {
		note = "\n" + detailCut
	}
	if len(sf.trust) == 0 {
		return t + "\n" + f.verbatim(d) + note
	}
	if !cut && !strings.Contains(d, "\n") && !strings.HasPrefix(d, quoteMark) {
		return t + "\n" + d
	}
	var out, quoted []string
	end := func() {
		if len(quoted) > 0 {
			out = append(out, f.verbatim(strings.Join(quoted, "\n")))
			quoted = nil
		}
	}
	for _, l := range strings.Split(d, "\n") {
		if q, ok := strings.CutPrefix(l, quoteMark); ok {
			quoted = append(quoted, q)
			continue
		}
		if l == strings.TrimSpace(quoteMark) { // cut behind the mark, or quotes nothing
			continue
		}
		end()
		out = append(out, l)
	}
	end()
	return t + "\n" + strings.Join(out, "\n") + note
}

// quoteMark begins a line of a detail that quotes what the agent showed.
const quoteMark = "> "

// verbatim is the text that shows s as its characters on the surface.
func (f *FrontEnd) verbatim(s string) string {
	if v, ok := f.Driver.(surface.Verbatimer); ok {
		return v.Verbatim(s)
	}
	return s
}

// maxDetail bounds the detail a failure message carries, in characters.
const maxDetail = 2000

// detailCut is the line below a detail that is longer.
const detailCut = "(The rest is cut: it is too long.)"

// readableDetail returns a state event's detail when it is text for a
// person: lines with no control character, such as an escape code or a
// carriage return; "" otherwise. The detail of a dialog that names files
// (dialog) is the adapter's words, then what the agent showed: a control
// character in that becomes U+FFFD, so that nothing in a repository takes
// the words away. A text over maxDetail is cut there, and cut is set.
func readableDetail(detail string, dialog bool) (text string, cut bool) {
	d := strings.TrimSpace(strings.ToValidUTF8(detail, "\uFFFD"))
	control := func(r rune) bool { return r != '\n' && unicode.IsControl(r) }
	if strings.ContainsFunc(d, control) {
		if !dialog {
			return "", false
		}
		d = strings.Map(func(r rune) rune {
			if control(r) {
				return unicode.ReplacementChar
			}
			return r
		}, d)
	}
	if rs := []rune(d); len(rs) > maxDetail {
		return strings.TrimSpace(string(rs[:maxDetail])), true
	}
	return d, false
}

// followUp sends a message in a thread to the thread's session. A thread
// hataori does not know gets nothing.
func (f *FrontEnd) followUp(in surface.Inbound) error {
	if in.Author.Kind == surface.Bot {
		if in.Call || in.RejectedCall {
			return f.refuseCall(in, "the author is a bot account")
		}
		return nil // the front end's own posts come back this way
	}
	ctx := f.context()
	conv := in.Ref.Conv
	scopes := f.scopesIn(conv.Channel)
	if len(scopes) == 0 {
		return nil
	}
	caller := control.Caller{Webhook: in.Author.Kind == surface.Webhook, From: f.from(in.Author), Scopes: scopes, May: control.OpRead | control.OpSend | control.OpAnswer}
	api := f.API(caller)
	t, ok, err := f.threadIn(ctx, api, conv)
	if err != nil {
		return err // not known yet whether it is one of ours: try again
	}
	if !ok {
		return f.call(in)
	}
	// A link can appear after receive's first lookup, while a trigger in
	// the parent channel is caught up. Check the boundary of the link we
	// actually resolved before accepting this message as its input.
	since, err := f.linkSince(ctx, conv)
	if err != nil {
		return err
	}
	if since > 0 && in.Time.UnixMilli() < since {
		return nil
	}
	// Inputs already accepted under a start, retry, or send key are not
	// repeated. In particular, redelivery must not reopen an age-closed
	// thread. The start keys also guard the link boundary (#1414).
	var first int
	if err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM inbox WHERE key = ? OR key = ? OR key = ?`,
		"start:"+t.Scope+"\x00"+in.Ref.ID, "retry:"+t.Scope+"\x00"+in.Ref.ID, "send:"+t.Scope+"\x00"+in.Ref.ID).Scan(&first); err != nil {
		return err
	}
	if first > 0 {
		return nil
	}
	var replied questionReply
	var historicalInput bool
	if t.Kind == control.KindConversation {
		if in.Author.Kind != surface.Person {
			return f.refuseCall(in, "the author is not a person")
		}
		opened := f.openedHere(t, conv)
		if !opened && !in.Call && (t.State == control.Failed || t.State == control.Closed || t.State == control.Removed) {
			return nil
		}
		reply, err := f.repliedQuestion(ctx, in, t.ID)
		if err != nil {
			return err
		}
		replied = reply
		historicalInput = reply.request != "" && !reply.open && !reply.bound && f.answerPolicy(t.Scope).accepts(in, false, opened, false)
		if !f.answerPolicy(t.Scope).accepts(in, false, opened, reply.request != "") {
			return nil
		}
		if f.CheckCall != nil {
			if err := f.CheckCall(t.Scope, f.from(in.Author)); err != nil {
				return nil
			}
		}
		if err := f.CheckScopedLink(ctx, control.LinkRef{Client: f.Name, Channel: conv.Channel, Thread: conv.Thread}, t.Kind, t.Scope); err != nil {
			if errors.Is(err, control.ErrForbidden) {
				return f.privateCall(in, t.Scope)
			}
			return err
		}
		if in.Call && (replied.request == "" || historicalInput) && t.State == control.Failed {
			return f.retryCall(in, t)
		}
		in.Text = stripOwnMentions(in)
	}

	if t.Kind == control.KindSupervisor {
		reply, err := f.repliedQuestion(ctx, in, t.ID)
		if err != nil {
			return err
		}
		replied = reply
		historicalInput = reply.request != "" && !reply.open && !reply.bound && f.answerPolicy(t.Scope).accepts(in, true, true, false)
		if !f.answerPolicy(t.Scope).accepts(in, true, true, reply.request != "") {
			return nil
		}
	}

	id := t.ID
	if done, err := f.failedAnswered(ctx, in); done || err != nil {
		return err // it was said not to be sent, so it is not, also when a choice started the thread again since
	}
	// The key makes a second delivery one input; a running turn gets it
	// delivered, an open question gets it as the answer. Whether the author
	// may give input at all, the core decides too, and it refuses input to a
	// closed thread, which a message does not wake, and to a failed one.
	// A reply names one question, including adapter-synthesized calls. Never
	// reinterpret it as input to a replacement question or turn after a
	// concurrent answer/withdrawal.
	if replied.request != "" && !historicalInput {
		answerer, ok := api.(control.QuestionInputAnswerer)
		if !ok {
			return fmt.Errorf("chat: question input gate unavailable: %w", control.ErrForbidden)
		}
		if _, err := f.once(ctx, conv.Channel, questionInputKey(in), true); err != nil {
			return err
		}
		err := f.answerQuestionInput(ctx, answerer, t.ID, replied, in)
		if errors.Is(err, control.ErrStopped) {
			return f.refusedNotice(ctx, in, f.stoppedNotice(t.Scope, stoppedNotSent, err))
		}
		if errors.Is(err, control.ErrNotOpen) {
			return f.refusedNotice(ctx, in, "That question was already answered or withdrawn: nothing was sent.")
		}
		if errors.Is(err, control.ErrForbidden) || errors.Is(err, session.ErrRefused) {
			return nil
		}
		return err
	}
	if historicalInput {
		// Independent follow-up eligibility restores the default routing, but
		// cannot authorize answering a different question. NoQuestion is
		// checked atomically at Send admission and retained through held
		// replay. Unlike NoAnswer it does not make the caller a waker, so a
		// running wake's conversation still retries the message and a usage
		// limit's stop still holds it for the next wake.
		caller.NoQuestion = true
		api = f.API(caller)
	}
	if err := f.rememberSender(ctx, in.Ref.ID, sender{lamp: "message", msg: in.Ref, ping: pingOf(in.Author)}); err != nil {
		return err
	}
	err = api.Send(ctx, id, in.Ref.ID, control.Input{Text: in.Text, Attachments: attachmentsOf(in),
		Link: &control.LinkRef{Client: f.Name, Channel: conv.Channel, Thread: conv.Thread}}, control.Deliver)
	if errors.Is(err, control.ErrClosed) {
		if reopener, ok := api.(interface {
			ReopenByAge(context.Context, control.ThreadID, control.LinkRef) (bool, error)
		}); ok {
			_, reopenErr := reopener.ReopenByAge(ctx, id, control.LinkRef{Client: f.Name, Channel: conv.Channel, Thread: conv.Thread})
			var refusal *control.ReopenRefused
			if reopenErr != nil {
				if !errors.As(reopenErr, &refusal) {
					return reopenErr
				}
				switch refusal.Code {
				case "not_a_directory", "occupied", "never_started", "personal_gone", "no_repository", "no_remake", "lookup", "taken_in_removed", "other_supervisor", "worker_unsupported":
					// A definite refusal gets the ordinary closed reply.
				default:
					// Transport, restore and filesystem checks may recover.
					// Keep the input cursor until they can be tried again.
					return reopenErr
				}
			}
			if reopenErr == nil {
				// Another caller may have reopened while the first Send was
				// returning Closed. Retry once under the same input key.
				err = api.Send(ctx, id, in.Ref.ID, control.Input{Text: in.Text, Attachments: attachmentsOf(in),
					Link: &control.LinkRef{Client: f.Name, Channel: conv.Channel, Thread: conv.Thread}}, control.Deliver)
			}
		}
	}
	if historicalInput && errors.Is(err, control.ErrWaitingOnQuestion) {
		return f.refusedNotice(ctx, in, "A different question is waiting: nothing was sent.")
	}
	if errors.Is(err, control.ErrForbidden) {
		return nil // the core logged it
	}
	if errors.Is(err, control.ErrClosed) {
		f.Log.Warn("follow-up ignored", "reason", "the thread is closed", "scope", conv.Channel,
			"thread", conv.Thread, "message", in.Ref.ID)
		return f.closedReply(ctx, in, t)
	}
	if errors.Is(err, control.ErrStopped) {
		return f.refusedNotice(ctx, in, f.stoppedNotice(t.Scope, stoppedNotSent, err)) // the core logged it
	}
	if errors.Is(err, control.ErrWakeRunning) {
		// Keep the retry and cursor unchanged. The durable marker only
		// suppresses repeated logs, including after a daemon restart.
		first, logErr := f.once(ctx, conv.Channel, "wake-wait:"+conv.Thread+"\x00"+in.Ref.ID, true)
		if logErr != nil {
			f.Log.Error("follow-up: recording turn wait", "scope", conv.Channel, "thread", conv.Thread,
				"message", in.Ref.ID, "err", logErr)
			return logErr
		}
		if first {
			f.Log.Info("follow-up: waiting for the wake's turn to end", "scope", conv.Channel,
				"thread", conv.Thread, "message", in.Ref.ID)
		}
		return err
	}
	if errors.Is(err, session.ErrRefused) {
		now, ok, terr := f.threadIn(ctx, api, conv)
		if terr != nil {
			return terr
		}
		if ok && now.ID == id && now.State == control.Failed {
			f.Log.Warn("follow-up ignored", "reason", "the thread is failed", "scope", conv.Channel,
				"thread", conv.Thread, "message", in.Ref.ID)
			return f.failedReply(ctx, in, now)
		}
	}
	if err != nil {
		f.Log.Error("follow-up: send failed", "scope", conv.Channel, "thread", conv.Thread, "message", in.Ref.ID, "err", err)
		return err
	}
	return nil
}

// ClosedLine is what a message in a closed thread gets.
const ClosedLine = "This thread is closed: nothing was sent to the agent."

// refusedNotice answers a message that reached no agent with text, once
// (noticeOnce).
func (f *FrontEnd) refusedNotice(ctx context.Context, in surface.Inbound, text string) error {
	return f.noticeOnce(ctx, in, surface.Message{Text: text})
}

// noticeOnce posts m as a reply to the message in, once: the row is keyed
// in chat_notices by the message's place, or by key when one is given, so
// the message delivered again writes it once. Its event is 0 and its part
// negative, which no other row uses.
func (f *FrontEnd) noticeOnce(ctx context.Context, in surface.Inbound, m surface.Message, key ...string) error {
	k := in.Ref.ID
	if len(key) > 0 {
		k = key[0]
	}
	err := f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO chat_notices (client, channel, message, received_at)
			VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`, f.Name, in.Ref.Conv.Channel, k, time.Now().UnixMilli()); err != nil {
			return err
		}
		var n int64
		if err := tx.QueryRowContext(ctx, `SELECT rowid FROM chat_notices WHERE client = ? AND channel = ? AND message = ?`,
			f.Name, in.Ref.Conv.Channel, k).Scan(&n); err != nil {
			return err
		}
		ref := in.Ref
		m.ReplyTo = &ref
		return f.Outbox.WriteTx(ctx, tx, Row{Event: 0, Part: -int(n), Conv: in.Ref.Conv, Message: m})
	})
	if err != nil {
		f.Log.Error("follow-up: writing a notice", "scope", in.Ref.Conv.Channel, "thread", in.Ref.Conv.Thread,
			"message", in.Ref.ID, "err", err)
		return err
	}
	f.Outbox.Wake()
	return nil
}

// Automated posters never cause an attachment request, even when configured
// as a relayed principal. Core authorization still decides a person's input.
func attachmentsOf(in surface.Inbound) []control.IncomingFile {
	if in.Author.Kind != surface.Person {
		return nil
	}
	var files []control.IncomingFile
	for _, f := range in.Files {
		files = append(files, control.IncomingFile{Name: f.Name, URL: f.URL})
	}
	return files
}

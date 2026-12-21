package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// The commands (design, section 10): /new starts a thread, /stop stops the
// running turn of the thread it is used in, /status shows a thread or the
// threads of a channel's scope. On a surface without commands the same
// words follow the trigger: `<trigger> new repo:<url> <prompt>`,
// `<trigger> stop`, `<trigger> status`, and `/dashboard` (dashboard.go)
// with `<trigger> dashboard`. Whether the person may do any of
// it is the core's to decide: each call is made with From set to the
// author's id, and a refused call shows nothing.
const (
	newCommand    = "new"
	stopCommand   = "stop"
	statusCommand = "status"
)

// commandKey starts the Start key of a /new command, and the name its
// chat_triggers row is kept under: the command's id is no message, so its
// thread is opened in the channel alone.
const commandKey = "cmd:"

// notServed answers a command from a conversation outside the scopes.
const notServed = "This hataori instance does not serve this channel: nothing was done. Use the command of the bot that serves it."

// statusMax is how many threads a channel's status lists at most, the
// newest ones.
const statusMax = 20

// Commands returns the commands the front end handles; it makes it a
// surface.Commander.
func (f *FrontEnd) Commands() []surface.CommandSpec {
	return []surface.CommandSpec{{
		Name:        newCommand,
		Description: "Start a hataori thread",
		Args: []surface.ArgSpec{
			{Name: "repository", Description: "The repository to clone", Required: true},
			{Name: "prompt", Description: "What the agent should do", Required: true},
			{Name: "machine", Description: "The eligible machine; automatic when left out"},
			{Name: "model", Description: "The model; the channel's default when left out"},
			{Name: "effort", Description: "The effort: " + strings.Join(Efforts, ", ")},
		},
		Private: true,
	}, {
		Name:        stopCommand,
		Description: "Stop the running turn of this hataori thread",
		Private:     true,
	}, {
		Name:        statusCommand,
		Description: "Show this hataori thread, or the threads of this channel",
		Private:     true,
	}, {
		Name:        dashboardCommand,
		Description: "Get a dashboard sign-in link in a direct message",
		Args: []surface.ArgSpec{{Name: "action", Description: "Setup/member request or owner request-review/approve/deny/revoke; omit for a link"},
			{Name: "reference", Description: "Your private pending request or setup reference"},
			{Name: "version", Description: "The exact plan version for apply or cancel"},
			{Name: "listen", Description: "Explicit loopback address for a local plan"},
			{Name: "scope", Description: "Requested scope where you already have permission"},
			{Name: "route", Description: "Requested local or web route; grants no access"}},
		Private: true,
	}, {
		Name:        attachCommand,
		Description: "Show a hataori thread here too",
		Args:        []surface.ArgSpec{{Name: "number", Description: "The thread's number", Required: true}},
		Private:     true,
	}, {
		Name:        agentCommand,
		Description: "Show or switch the agent, model and effort of this hataori thread",
		Args: []surface.ArgSpec{
			{Name: agentArgAgent, Description: "The agent to switch to; omit to show the current one"},
			{Name: agentArgModel, Description: "The model; the agent's default when left out"},
			{Name: agentArgEffort, Description: "The effort: " + strings.Join(Efforts, ", ")},
		},
		Private: true,
	}, modelCommandSpec()}
}

var _ surface.Commander = (*FrontEnd)(nil)

// Command handles a command. One from a conversation outside the front
// end's scopes is answered with one line saying so, whatever the command:
// several instances can share one server, each with its own bot, and the
// person picked the bot of an instance that does not serve this channel.
func (f *FrontEnd) Command(c surface.Command) {
	ctx := f.context()
	if c.Author.Kind != surface.Bot && len(f.scopesIn(c.Conv.Channel)) == 0 {
		if err := f.unserved(ctx, c); err != nil {
			f.Log.Error("command failed", "command", c.Name, "channel", c.Conv.Channel, "id", c.ID, "err", err)
		}
		return
	}
	if err := f.command(ctx, c); err != nil {
		f.Log.Error("command failed", "command", c.Name, "channel", c.Conv.Channel, "id", c.ID, "err", err)
	}
}

// command handles a command, given as a command or in words after the
// trigger. A bot account's is no one's request.
func (f *FrontEnd) command(ctx context.Context, c surface.Command) error {
	if f.Scopes[c.Conv.Channel].Unlisted && c.Author.Kind != surface.Person {
		return nil
	}
	if c.Author.Kind == surface.Bot {
		return nil
	}
	switch c.Name {
	case newCommand:
		return f.newThread(ctx, c)
	case stopCommand:
		return f.stopTurn(ctx, c)
	case statusCommand:
		return f.status(ctx, c)
	case attachCommand:
		return f.attach(ctx, c.Conv, c.Author, argOf(c, "number"), c.ID, c.Reply)
	case dashboardCommand:
		return f.dashboardLink(ctx, c)
	case modelCommand:
		return f.modelPreferences(ctx, c)
	case agentCommand:
		return f.agentExecute(ctx, c)
	}
	return nil
}

// unserved answers command c, from a conversation outside the scopes,
// with notServed and writes one log line, once however often c is
// delivered: c is recorded in the same transaction that queues the answer.
// A command that waits for no answer is only logged.
func (f *FrontEnd) unserved(ctx context.Context, c surface.Command) error {
	const reason = "this instance does not serve the channel"
	if c.Reply == nil {
		f.ignored(c, reason)
		return nil
	}
	first := false
	err := f.Outbox.Store.Update(ctx, func(tx *store.Tx) error {
		key := "unserved:" + c.ID
		res, err := tx.ExecContext(ctx, `INSERT INTO chat_notices (client, channel, message, received_at)
			VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`, f.Name, c.Conv.Channel, key, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil // answered before
		}
		first = true
		var n int64
		if err := tx.QueryRowContext(ctx, `SELECT rowid FROM chat_notices WHERE client = ? AND channel = ? AND message = ?`,
			f.Name, c.Conv.Channel, key).Scan(&n); err != nil {
			return err
		}
		// The part of notice's rows, with the record's own row id.
		// Use the instance language: another client's scope may share the channel key.
		return f.Outbox.WriteTx(ctx, tx, Row{Event: 0, Part: -(1 << 30) - int(2*n), Conv: c.Conv,
			Message: surface.Message{Text: f.commandLine("", "command.not_served", nil, notServed), ReplyTo: c.Reply}})
	})
	if err != nil || !first {
		return err
	}
	f.ignored(c, reason)
	f.Outbox.Wake()
	return nil
}

func argOf(c surface.Command, name string) string {
	for _, a := range c.Args {
		if a.Name == name {
			return a.Value
		}
	}
	return ""
}

// textCommand returns the stop, status or dashboard command a message gives
// in words after the trigger, on a surface without commands.
func (f *FrontEnd) textCommand(in surface.Inbound) (surface.Command, bool) {
	if f.Driver.Limits().Commands {
		return surface.Command{}, false
	}
	o, ok := parseTrigger(f.Trigger, in.Text)
	var args []surface.Arg
	if parsed, yes := textDashboardArgs(o.Prompt); yes {
		o.Prompt = dashboardCommand
		args = parsed
	}
	if parsed, yes := textModelArgs(o.Prompt); yes {
		o.Prompt = modelCommand
		args = parsed
		if o.Machine != "" || o.Agent != "" || o.Repo != "" || o.Model != "" || o.Effort != "" {
			// A model command that carries start options is malformed. Keep it a
			// command, which refuses it, so it is never read as a Start order.
			args = []surface.Arg{{Name: "invalid"}}
			o.Machine, o.Agent, o.Repo, o.Model, o.Effort = "", "", "", "", ""
		}
	}
	if !ok || o.Machine != "" || o.Agent != "" || o.Repo != "" || o.Model != "" || o.Effort != "" || (o.Prompt != stopCommand && o.Prompt != statusCommand && o.Prompt != dashboardCommand && o.Prompt != modelCommand) {
		return surface.Command{}, false
	}
	ref := in.Ref
	return surface.Command{Conv: in.Ref.Conv, Author: in.Author, ID: in.Ref.ID, Name: o.Prompt, Args: args, Reply: &ref}, true
}

// textCommandOnce handles a message that gives a command in words after the
// trigger, and reports whether the message was one. A message keeps what it
// was the first time, also when it is delivered again after an edit: one
// handled as a command is nothing more after it, and one already given to
// the core as input is never read as a command.
func (f *FrontEnd) textCommandOnce(ctx context.Context, in surface.Inbound) (bool, error) {
	key := "text:" + in.Ref.ID
	var was int
	if err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_notices WHERE client = ? AND channel = ? AND message = ?`,
		f.Name, in.Ref.Conv.Channel, key).Scan(&was); err != nil {
		return false, err
	}
	if was > 0 {
		return true, nil
	}
	c, ok := f.textCommand(in)
	if !ok {
		return false, nil
	}
	if _, input, err := f.senderOf(ctx, in.Ref.ID); err != nil || input {
		return false, err
	}
	if _, err := f.once(ctx, in.Ref.Conv.Channel, key, true); err != nil {
		return false, err
	}
	return true, f.command(ctx, c)
}

// newWords reads `<trigger> new ...` on a surface without commands as the
// trigger without the word.
func (f *FrontEnd) newWords(o order) order {
	word, rest, _ := strings.Cut(o.Prompt, " ")
	if f.Driver.Limits().Commands || o.Machine != "" || o.Agent != "" || o.Repo != "" || o.Model != "" || o.Effort != "" || strings.TrimSpace(word) != newCommand {
		return o
	}
	n, _ := parseTrigger(f.Trigger, f.Trigger+" "+rest)
	return n
}

// answer answers command c in place, once however often c is delivered.
// A command with no Reply waits for no answer, and gets none: posted in
// the conversation, an answer meant for one person would be shown to all.
func (f *FrontEnd) answer(ctx context.Context, c surface.Command, text string) error {
	if c.Reply == nil {
		f.Log.Warn("command answer dropped", "reason", "the command waits for no answer", "command", c.Name,
			"channel", c.Conv.Channel, "id", c.ID)
		return nil
	}
	return f.notice(ctx, c.Conv, c.ID, 0, surface.Message{Text: text, ReplyTo: c.Reply})
}

// once records key in channel and reports whether it was new; with record
// false it forgets key again.
func (f *FrontEnd) once(ctx context.Context, channel, key string, record bool) (bool, error) {
	db := f.Outbox.Store.DB
	if !record {
		_, err := db.ExecContext(ctx, `DELETE FROM chat_notices WHERE client = ? AND channel = ? AND message = ?`, f.Name, channel, key)
		return false, err
	}
	res, err := db.ExecContext(ctx, `INSERT INTO chat_notices (client, channel, message, received_at) VALUES (?, ?, ?, ?)
		ON CONFLICT DO NOTHING`, f.Name, channel, key, time.Now().UnixMilli())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ignored logs one line for a command that does nothing.
func (f *FrontEnd) ignored(c surface.Command, reason string) {
	f.Log.Warn("command ignored", "command", c.Name, "reason", reason, "channel", c.Conv.Channel,
		"author", c.Author.ID, "id", c.ID)
}

// newThread starts a thread in the channel c is used in, as a trigger
// does: the core decides whether the author may, and only then is the chat
// thread opened, in the channel, and the full prompt posted in it.
func (f *FrontEnd) newThread(ctx context.Context, c surface.Command) error {
	channel := c.Conv.Channel
	o := order{Machine: strings.TrimSpace(argOf(c, "machine")), Repo: strings.TrimSpace(argOf(c, "repository")), Prompt: strings.TrimSpace(argOf(c, "prompt")),
		Model: strings.TrimSpace(argOf(c, "model")), Effort: strings.TrimSpace(argOf(c, "effort"))}
	sc, known := f.Scopes[channel]
	switch {
	case !known || !sc.Enabled || sc.Unlisted:
		f.ignored(c, "the scope is not enabled")
		return nil
	case o.Repo == "" || o.Prompt == "":
		f.ignored(c, "no repository or no prompt")
		return nil
	}
	ref := surface.MessageRef{Conv: surface.Conversation{Channel: channel}, ID: commandKey + c.ID}
	prompt, n, err := f.remember(ctx, ref, o.Prompt)
	if err != nil {
		return err
	}
	o.Prompt = prompt // as first received
	id, err := f.start(ctx, request{author: c.Author, conv: c.Conv, key: ref.ID, reply: c.Reply}, o, n)
	if err != nil || id == 0 {
		return err
	}
	return f.answer(ctx, c, f.commandLine(channel, "command.new.started", threadParam(id), fmt.Sprintf("Started thread #%d.", id)))
}

// threadHere returns the thread conv shows, found by the front end's own
// read: who asks is checked by the call made for them.
func (f *FrontEnd) threadHere(ctx context.Context, conv surface.Conversation) (control.ThreadInfo, bool, error) {
	scopes := f.scopesIn(conv.Channel)
	if conv.Thread == "" || len(scopes) == 0 {
		return control.ThreadInfo{}, false, nil
	}
	return f.threadIn(ctx, f.API(control.Caller{Principal: f.ownerPrincipal(), Scopes: scopes, May: control.OpRead}), conv)
}

// stopTurn stops the running turn of the thread c is used in.
func (f *FrontEnd) stopTurn(ctx context.Context, c surface.Command) error {
	t, ok, err := f.threadHere(ctx, c.Conv)
	if err != nil {
		return err
	}
	if !ok {
		return f.answer(ctx, c, f.commandLine(c.Conv.Channel, "command.stop.not_thread", map[string]string{}, "This is no hataori thread: nothing was stopped."))
	}
	// A stop delivered again must not stop a turn started since: each
	// command stops once.
	first, err := f.once(ctx, c.Conv.Channel, "stop:"+c.ID, true)
	if err != nil || !first {
		return err
	}
	api := f.API(control.Caller{Webhook: c.Author.Kind == surface.Webhook, From: f.from(c.Author), Scopes: f.scopesIn(c.Conv.Channel), May: control.OpRead | control.OpStop})
	err = api.Stop(ctx, t.ID, 0)
	switch {
	case errors.Is(err, control.ErrActionHeld):
		return f.answer(ctx, c, f.commandLine(c.Conv.Channel, "command.stop.pending", threadParam(t.ID),
			fmt.Sprintf("Stop for thread #%d is pending machine reconciliation. Nothing has been stopped yet.", t.ID)))
	case errors.Is(err, control.ErrForbidden):
		return nil // the core logged it; nothing is shown
	case errors.Is(err, control.ErrNotInterrupted):
		f.Log.Warn("stop: not interrupted", "thread", int64(t.ID), "err", err)
		return f.answer(ctx, c, f.commandLine(c.Conv.Channel, "command.stop.not_interrupted", threadParam(t.ID),
			fmt.Sprintf("Not stopped: the window of thread #%d's agent did not take the interrupt. The turn goes on.", t.ID)))
	case err != nil:
		f.once(ctx, c.Conv.Channel, "stop:"+c.ID, false) // to be tried again
		f.answer(ctx, c, f.commandLine(c.Conv.Channel, "command.stop.error", map[string]string{}, "Not stopped: an error, which is in the log."))
		return err
	case t.State == control.Running:
		return f.answer(ctx, c, f.commandLine(c.Conv.Channel, "command.stop.stopped", threadParam(t.ID),
			fmt.Sprintf("Stopped the running turn of thread #%d.", t.ID)))
	}
	params := threadParam(t.ID)
	params["state"] = f.commandState(c.Conv.Channel, t.State)
	return f.answer(ctx, c, f.commandLine(c.Conv.Channel, "command.stop.not_running", params,
		fmt.Sprintf("Thread #%d has no running turn: it is %s.", t.ID, t.State)))
}

// status answers with the thread c is used in, or, in a channel, with the
// threads of the channel's own scope; never with a thread of another
// scope there, even one shown in the channel.
func (f *FrontEnd) status(ctx context.Context, c surface.Command) error {
	api := f.API(control.Caller{Webhook: c.Author.Kind == surface.Webhook, From: f.from(c.Author), Scopes: f.scopesIn(c.Conv.Channel), May: control.OpRead,
		ReadAsPerson: true})
	if c.Conv.Thread != "" {
		t, ok, err := f.threadHere(ctx, c.Conv)
		if err != nil {
			return err
		}
		if !ok {
			return f.answer(ctx, c, f.statusReply(c.Conv.Channel, func(language string) (string, error) {
				return renderStatusLine(language, "command.status.not_thread")
			}, func() string { return "This is no hataori thread." }))
		}
		d, err := api.Thread(ctx, t.ID, 0, 0)
		if errors.Is(err, control.ErrForbidden) {
			return nil // the core logged it
		}
		if err != nil {
			return err
		}
		return f.answer(ctx, c, f.statusReply(c.Conv.Channel, func(language string) (string, error) {
			return renderThreadStatus(language, d.ThreadInfo)
		}, func() string { return threadStatus(d.ThreadInfo) }))
	}
	if _, own := f.Scopes[c.Conv.Channel]; !own {
		return f.answer(ctx, c, f.statusReply(c.Conv.Channel, func(language string) (string, error) {
			return renderStatusLine(language, "command.status.no_scope_threads")
		}, func() string { return "This channel has no hataori threads of its own." }))
	}
	ts, err := api.Threads(ctx, control.Filter{Scope: c.Conv.Channel})
	if errors.Is(err, control.ErrForbidden) {
		return nil // the core logged it
	}
	if err != nil {
		return err
	}
	return f.answer(ctx, c, f.statusReply(c.Conv.Channel, func(language string) (string, error) {
		return renderChannelStatus(language, ts)
	}, func() string { return channelStatus(ts) }))
}

// statusReply is a reply of the status command rendered by render in the
// language of channel, the one it is used in (ScopeLanguage). When the
// language or the render fails, the reply is english and the failure is
// logged once.
func (f *FrontEnd) statusReply(channel string, render func(language string) (string, error), english func() string) string {
	language, err := f.ScopeLanguage(channel)
	if err == nil {
		var text string
		if text, err = render(language); err == nil {
			return text
		}
	}
	f.Log.Warn("status: replied in English", "channel", channel, "err", err)
	return english()
}

// threadStatus shows one thread: its state, model and last output. It is
// the English reply when renderThreadStatus cannot be used.
func threadStatus(t control.ThreadInfo) string {
	var b strings.Builder
	if a := t.Availability; a != nil && a.State != "ready" {
		fmt.Fprintf(&b, "Thread #%d: %s since %s; last known %s", t.ID, a.State, a.At.UTC().Format(time.RFC3339), t.State)
		if a.LastKnownAt != nil {
			fmt.Fprintf(&b, " at %s", a.LastKnownAt.UTC().Format(time.RFC3339))
		}
	} else {
		fmt.Fprintf(&b, "Thread #%d: %s", t.ID, t.State)
	}
	if t.PlacementPending {
		fmt.Fprintf(&b, "\nWaiting for machine placement: %s", t.PlacementReason)
	} else if t.Machine != "" {
		fmt.Fprintf(&b, "\nMachine: %s", t.Machine)
	}
	if t.Availability != nil && t.Availability.State != "ready" {
		fmt.Fprintf(&b, "\nMachine unavailable: %s", t.Availability.Reason)
	}
	if t.Model != "" {
		fmt.Fprintf(&b, "\nModel: %s", t.Model)
		if t.Effort != "" {
			fmt.Fprintf(&b, ", effort %s", t.Effort)
		}
	}
	if t.Last != "" {
		fmt.Fprintf(&b, "\nLast: %s", t.Last)
	}
	return b.String()
}

// channelStatus lists the open threads of a scope, newest last, with their
// states, and counts the closed ones. It is the English reply when
// renderChannelStatus cannot be used.
func channelStatus(ts []control.ThreadInfo) string {
	var open []control.ThreadInfo
	closed := 0
	for _, t := range ts {
		if t.State == control.Closed || t.State == control.Removed {
			closed++
			continue
		}
		open = append(open, t)
	}
	var b strings.Builder
	if len(open) == 0 {
		b.WriteString("No open threads here.")
	} else {
		b.WriteString("Threads here:")
	}
	if len(open) > statusMax {
		fmt.Fprintf(&b, "\n(%d older ones not shown)", len(open)-statusMax)
		open = open[len(open)-statusMax:]
	}
	for _, t := range open {
		if a := t.Availability; a != nil && a.State != "ready" {
			fmt.Fprintf(&b, "\n#%d %s since %s (last known %s)", t.ID, a.State, a.At.UTC().Format(time.RFC3339), t.State)
		} else {
			fmt.Fprintf(&b, "\n#%d %s", t.ID, t.State)
		}
		if t.PlacementPending {
			b.WriteString(" (waiting for placement)")
		} else if t.Machine != "" {
			fmt.Fprintf(&b, " on %s", t.Machine)
		}
		if t.Availability != nil && t.Availability.State != "ready" {
			b.WriteString(" (machine unavailable)")
		}
		if title, _, _ := strings.Cut(t.Title, "\n"); title != "" {
			fmt.Fprintf(&b, ": %s", title)
		}
	}
	if closed > 0 {
		fmt.Fprintf(&b, "\nAnd %d closed.", closed)
	}
	return b.String()
}

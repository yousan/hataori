package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

// The routes the page reads. Each passes on what the control API returns to
// the server's Caller, in the protocol's JSON (docs/protocol.md), and adds
// nothing: the core decides which threads, events and text fields the
// caller may see.
//
//	GET /api/threads                          [ThreadInfo]
//	GET /api/layout                           [ChatLayout]
//	GET /api/thread?thread=N[&recent=N][&events=N]   ThreadDetail
//	GET /api/events[?after=N]                 a stream of Event (Server-Sent Events)
//	GET /api/terminal?thread=N                a stream of TerminalChunk (Server-Sent Events)
//	GET /api/hostscreen?pane=P                a stream of a tmux pane's screen (Server-Sent Events)
//	GET /api/limits                           [AgentLimits]
//	GET /api/clients                          [ClientState]
//	GET /api/workspace?thread=N               WorkspaceState
//	GET /api/hostterminals                    [HostTerminal]
//	GET /api/me                               Me
//
// The event stream sends each event as one message whose id is the event's
// position, and the caught_up mark as a message of type caught_up. A page
// that reconnects sends the last id it saw as Last-Event-ID, as a browser's
// EventSource does, and gets every later event once. The terminal and
// pane streams are described in terminal.go.
const (
	ThreadsPath = "/api/threads"
	// ScopesPath answers with the scopes the caller may see and their
	// names: the control API's Scopes.
	ScopesPath = "/api/scopes"
	// LayoutPath answers with each chat client's layout as the caller may
	// see it: the control API's Layout. The page reads it again after each
	// layout event.
	LayoutPath = "/api/layout"
	ThreadPath = "/api/thread"
	// ThreadEventsPath answers with a thread's events before ?before=P (its
	// last ones without it), at most ?limit=N, newest last: the control
	// API's ThreadEvents.
	ThreadEventsPath = "/api/threadevents"
	EventsPath       = "/api/events"
	LimitsPath       = "/api/limits"
	// ClientsPath answers with whether each chat client of the caller's
	// scopes is connected: the control API's Clients.
	ClientsPath = "/api/clients"
	// TrustsPath answers with the files the owner trusted from a blocked
	// start (control.API.Trusts), in the caller's scopes. Since 3.28.
	TrustsPath = "/api/trusts"
	// WorkspacePath answers with the thread's WorkspaceState. A thread
	// outside the caller's scopes answers as one that does not exist, and a
	// workspace that cannot be read is an error, never zeros.
	WorkspacePath = "/api/workspace"
	// HostTerminalsPath answers with the terminals on the host that hataori
	// does not own. When host terminals are off, or the caller is not the
	// owner, it answers one fixed 403 and nothing more.
	HostTerminalsPath = "/api/hostterminals"
	// MePath answers with who the page's session is and how they signed
	// in (Me), for the tree's bottom bar (#635).
	MePath = "/api/me"
)

// Me is the person of the page's session and how they signed in: on which
// listener (control.WayLocal or control.WayWeb), and whether with a
// passkey rather than a sign-in link.
type Me struct {
	Person  string      `json:"person"`
	Way     control.Way `json:"way"`
	Passkey bool        `json:"passkey"`
}

// Defaults and caps of /api/thread.
const (
	defaultRecent = 4096
	maxRecent     = 64 << 10
	defaultEvents = 20
)

// Defaults of the stream timings (Server.keepAlive, writeTimeout).
const (
	// defaultKeepAlive is how often an idle stream sends a comment, so that
	// a proxy or a browser does not close it.
	defaultKeepAlive = 15 * time.Second
	// defaultWriteTimeout is how long one write to a stream may take. A
	// page that stops reading loses its stream, and the follower behind it
	// ends.
	defaultWriteTimeout = 30 * time.Second
)

// writeBy is the deadline of one write to a stream: writeTimeout from now,
// and never after the session expires.
func (s *Server) writeBy(exp time.Time) time.Time {
	d := time.Now().Add(s.writeTimeout)
	if exp.Before(d) {
		return exp
	}
	return d
}

// errNotFound is the core's error for no such thread or session.
var errNotFound = core.ErrNotFound

func (s *Server) routes() {
	s.mux.HandleFunc("GET "+WorkerEffortPath, s.workerEffort)
	s.mux.HandleFunc("POST "+WorkerEffortPath, s.workerEffort)
	s.mux.HandleFunc("GET "+ChannelNamePath, s.channelName)
	s.mux.HandleFunc("POST "+ChannelNamePath, s.channelName)
	s.mux.HandleFunc("GET "+ThreadsPath, s.threads)
	s.mux.HandleFunc("GET "+ConversationLimitPath, s.conversationLimit)
	s.mux.HandleFunc("POST "+ConversationLimitPath, s.conversationLimit)
	s.mux.HandleFunc("GET "+TrustWithdrawalPath, s.trustWithdrawal)
	s.mux.HandleFunc("POST "+TrustWithdrawalPath, s.trustWithdrawal)
	s.mux.HandleFunc("GET "+ScopesPath, s.scopes)
	s.mux.HandleFunc("GET "+LayoutPath, s.layout)
	s.mux.HandleFunc("GET "+ThreadPath, s.thread)
	s.mux.HandleFunc("GET "+ThreadEventsPath, s.threadEvents)
	s.mux.HandleFunc("GET "+EventsPath, s.events)
	s.mux.HandleFunc("GET "+TerminalPath, s.terminal)
	s.mux.HandleFunc("GET "+HostScreenPath, s.hostScreen)
	s.mux.HandleFunc("GET "+LimitsPath, s.limits)
	s.mux.HandleFunc("GET "+ClientsPath, s.clients)
	s.mux.HandleFunc("GET "+TrustsPath, s.trusts)
	s.mux.HandleFunc("GET "+WorkspacePath, s.workspace)
	s.mux.HandleFunc("GET "+HostTerminalsPath, s.hostTerminals)
	s.mux.HandleFunc("GET "+MePath, s.me)
	s.mux.HandleFunc("GET "+ModelDefaultsPath, s.modelDefaults)
	s.pluginViewRoutes()
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	ss := sessionOf(r)
	writeJSON(w, Me{Person: ss.person, Way: listenerOfRequest(r).way, Passkey: !ss.checked.IsZero()})
}

func (s *Server) limits(w http.ResponseWriter, r *http.Request) {
	ls, err := api(r).Limits(r.Context())
	if err != nil {
		s.apiError(w, err)
		return
	}
	if ls == nil {
		ls = []control.AgentLimits{}
	}
	writeJSON(w, ls)
}

func (s *Server) clients(w http.ResponseWriter, r *http.Request) {
	cs, err := api(r).Clients(r.Context())
	if err != nil {
		s.apiError(w, err)
		return
	}
	if cs == nil {
		cs = []control.ClientState{}
	}
	writeJSON(w, cs)
}

func (s *Server) trusts(w http.ResponseWriter, r *http.Request) {
	ts, err := api(r).Trusts(r.Context())
	if err != nil {
		s.apiError(w, err)
		return
	}
	if ts == nil {
		ts = []control.TrustedFile{}
	}
	writeJSON(w, ts)
}

// workspaceTimeout bounds how long the route waits for git in a workspace:
// a stalled command answers as a workspace that cannot be read.
const workspaceTimeout = 10 * time.Second

func (s *Server) workspace(w http.ResponseWriter, r *http.Request) {
	id, err := threadParam(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), workspaceTimeout)
	defer cancel()
	st, err := api(r).Workspace(ctx, id)
	switch {
	case errors.Is(err, control.ErrForbidden) || errors.Is(err, errNotFound):
		// The same answer for both, so a thread outside the caller's
		// scopes cannot be told from no thread.
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
	case err != nil:
		s.Log.Warn("dashboard workspace", "thread", int64(id), "err", err)
		http.Error(w, "the workspace cannot be read", http.StatusInternalServerError)
	default:
		writeJSON(w, st)
	}
}

// hostTerminalsTimeout bounds how long the route waits for tmux and the
// process table.
const hostTerminalsTimeout = 10 * time.Second

func (s *Server) hostTerminals(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), hostTerminalsTimeout)
	defer cancel()
	ts, err := api(r).HostTerminals(ctx)
	switch {
	case errors.Is(err, control.ErrForbidden):
		// Off, or not the owner: the same answer, which says no more.
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	case err != nil:
		s.Log.Warn("dashboard host terminals", "err", err)
		http.Error(w, "the host's terminals cannot be read", http.StatusInternalServerError)
	default:
		if ts == nil {
			ts = []control.HostTerminal{}
		}
		writeJSON(w, ts)
	}
}

// apiError answers err with its status: 403 for a call the caller may not
// make, 404 for no such thread.
func (s *Server) apiError(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, control.ErrForbidden):
		code = http.StatusForbidden
	case errors.Is(err, errNotFound):
		code = http.StatusNotFound
	default:
		s.Log.Warn("dashboard call failed", "err", err)
	}
	http.Error(w, http.StatusText(code), code)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (s *Server) threads(w http.ResponseWriter, r *http.Request) {
	ts, err := api(r).Threads(r.Context(), control.Filter{})
	if err != nil {
		s.apiError(w, err)
		return
	}
	if ts == nil {
		ts = []control.ThreadInfo{}
	}
	writeJSON(w, ts)
}

// count reads a non-negative integer query parameter.
func count(r *http.Request, name string, def, max int) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s: not a count", name)
	}
	if max > 0 && n > max {
		n = max
	}
	return n, nil
}

// threadParam is the thread a route names: ?thread=N, its number.
func threadParam(r *http.Request) (control.ThreadID, error) {
	n, err := strconv.ParseInt(r.URL.Query().Get("thread"), 10, 64)
	if err != nil || n <= 0 {
		return 0, errors.New("thread is required: the thread's number")
	}
	return control.ThreadID(n), nil
}

func (s *Server) thread(w http.ResponseWriter, r *http.Request) {
	id, err := threadParam(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	recent, err := count(r, "recent", defaultRecent, maxRecent)
	if err == nil {
		var events int
		if events, err = count(r, "events", defaultEvents, control.MaxEvents); err == nil {
			var d control.ThreadDetail
			if d, err = api(r).Thread(r.Context(), id, recent, events); err != nil {
				s.apiError(w, err)
				return
			}
			writeJSON(w, d)
			return
		}
	}
	http.Error(w, err.Error(), http.StatusBadRequest)
}

func (s *Server) scopes(w http.ResponseWriter, r *http.Request) {
	ss, err := api(r).Scopes(r.Context())
	if err != nil {
		s.apiError(w, err)
		return
	}
	if ss == nil {
		ss = []control.ScopeInfo{}
	}
	// The optional owner dashboard label never changes wire Scopes semantics.
	if names, ok := api(r).(control.ChannelNameProjection); ok {
		// One budget for the whole projection: an optional store lock must not
		// multiply the wait by the number of otherwise visible channels.
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		warned := false
		for i := range ss {
			if ctx.Err() != nil {
				break
			}
			name, err := names.ChannelDisplayName(ctx, ss[i].Key)
			if errors.Is(err, control.ErrForbidden) {
				continue
			}
			if err != nil {
				// An optional label must never hide the existing channel list.
				// Keep the configured/chat fallback without storage details.
				if !warned && s.Log != nil {
					s.Log.Warn("dashboard channel label unavailable")
					warned = true
				}
				continue
			}
			if name != "" {
				ss[i].Name = name
			}
		}
	}
	writeJSON(w, ss)
}

func (s *Server) layout(w http.ResponseWriter, r *http.Request) {
	ls, err := api(r).Layout(r.Context())
	if err != nil {
		s.apiError(w, err)
		return
	}
	if ls == nil {
		ls = []control.ChatLayout{}
	}
	writeJSON(w, ls)
}

func (s *Server) threadEvents(w http.ResponseWriter, r *http.Request) {
	id, err := threadParam(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var before uint64
	if v := r.URL.Query().Get("before"); v != "" {
		if before, err = strconv.ParseUint(v, 10, 64); err != nil {
			http.Error(w, "before: not a position", http.StatusBadRequest)
			return
		}
	}
	limit, err := count(r, "limit", control.MaxEvents, control.MaxEvents)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	evs, err := api(r).ThreadEvents(r.Context(), id, before, limit)
	if err != nil {
		s.apiError(w, err)
		return
	}
	if evs == nil {
		evs = []control.Event{}
	}
	writeJSON(w, evs)
}

// position is where a stream starts: after the Last-Event-ID a reconnecting
// page sends, else after the "after" parameter, else from the start.
func position(r *http.Request) (uint64, error) {
	v := r.Header.Get("Last-Event-ID")
	if v == "" {
		v = r.URL.Query().Get("after")
	}
	if v == "" {
		return 0, nil
	}
	return strconv.ParseUint(v, 10, 64)
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	after, err := position(r)
	if err != nil {
		http.Error(w, "not a position", http.StatusBadRequest)
		return
	}
	stream(s, w, r, func(ctx context.Context) (<-chan control.Event, error) {
		return api(r).Events(ctx, control.Filter{}, after)
	}, s.apiError, func(e control.Event) message {
		m := message{id: strconv.FormatUint(e.Pos, 10), data: e}
		if e.Kind == control.CaughtUp {
			m.event = "caught_up"
		}
		return m
	})
}

// message is one Server-Sent Events message.
type message struct {
	id, event string
	data      any // sent as JSON
}

// stream answers r with a Server-Sent Events stream of what open delivers,
// one message each, until the page goes, the channel closes or the
// session expires: the page must then sign in again. A write that takes
// longer than writeTimeout ends the stream, so that a page that stops
// reading lets go of the follower behind it. When open fails, fail answers.
func stream[T any](s *Server, w http.ResponseWriter, r *http.Request, open func(context.Context) (<-chan T, error),
	fail func(http.ResponseWriter, error), msg func(T) message) {
	exp := sessionExpiry(r)
	ctx, cancel := context.WithDeadline(r.Context(), exp)
	defer cancel()
	ch, err := open(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	if listenerOfRequest(r).native != nil {
		// Native shutdown joins this handler before closing its API/store.
		// Cancellation alone does not join the producer behind a stream:
		// it may still be finishing a store read or a host-screen request.
		defer func() {
			cancel()
			for range ch {
			}
		}()
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no") // a proxy must pass each message on at once
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	rc := http.NewResponseController(w)
	rc.SetWriteDeadline(s.writeBy(exp))
	fmt.Fprint(w, "retry: 1000\n\n")
	rc.Flush()
	tick := time.NewTicker(s.keepAlive)
	defer tick.Stop()
	for {
		rc.SetWriteDeadline(time.Time{})
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			rc.SetWriteDeadline(s.writeBy(exp))
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
		case v, ok := <-ch:
			if !ok {
				return
			}
			m := msg(v)
			b, err := json.Marshal(m.data)
			if err != nil {
				s.Log.Warn("dashboard stream", "id", m.id, "err", err)
				return
			}
			rc.SetWriteDeadline(s.writeBy(exp))
			if m.event != "" {
				fmt.Fprintf(w, "event: %s\n", m.event)
			}
			if _, err := fmt.Fprintf(w, "id: %s\ndata: %s\n\n", m.id, b); err != nil {
				return
			}
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

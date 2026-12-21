package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These tests bind the person run's recorded conversations.open exchange to
// the same run's recorded direct-message event, through the merged request
// encoder, response decoder, message address decoder and direct opener.
// Every recorded fact comes from the one recording directory below: scrubbed
// IDs are placeholders per directory and are never compared across runs.
// Mutated payloads and the callback facts derived from them are synthetic and
// labelled so; they are not recordings. The callback here is test scaffolding,
// not an authority policy or a live lookup, and proves nothing about how
// another app's bot behaves.
const (
	directOpenCaptureRunDir = "testdata/captures/person-2026-11-28/"
	// Recorded values, repeated so the decoders cannot agree with themselves.
	directOpenCaptureWorkspace = "T0000000022"
	directOpenCapturePerson    = "U0000000023"
	directOpenCaptureChannel   = "D0000000007"
	// Synthetic placeholders that the run never recorded.
	directOpenCaptureOtherWorkspace = "T0000000999"
	directOpenCaptureOtherPerson    = "U0000000999"
	directOpenCaptureOtherChannel   = "D0000000999"
)

var errDirectOpenCaptureUnrecorded = errors.New("test: the run recorded no open for this workspace and person")

// directOpenCaptureEvidence is what one run recorded: the configured
// workspace (its auth.test team_id), the conversations.open request form and
// response, and the direct-message event with its envelope's team_id. A nil
// dm means no DM evidence.
type directOpenCaptureEvidence struct {
	workspace string
	openForm  url.Values
	open      directOpenHTTPResult
	dm        *directOpenCaptureDM
}

type directOpenCaptureDM struct {
	team  string
	event []byte
}

func directOpenCaptureRead(t *testing.T, name string, into any) {
	t.Helper()
	data, err := os.ReadFile(directOpenCaptureRunDir + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func loadDirectOpenCaptureEvidence(t *testing.T) directOpenCaptureEvidence {
	t.Helper()
	var auth struct {
		Request struct {
			Method string `json:"method"`
		} `json:"request"`
		Body struct {
			OK     bool   `json:"ok"`
			TeamID string `json:"team_id"`
		} `json:"body"`
	}
	directOpenCaptureRead(t, "00002-auth.json", &auth)
	if auth.Request.Method != "auth.test" || !auth.Body.OK || auth.Body.TeamID == "" {
		t.Fatal("00002-auth.json is not the run's successful auth.test")
	}
	var open struct {
		Request struct {
			Method string            `json:"method"`
			Body   map[string]string `json:"body"`
		} `json:"request"`
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	directOpenCaptureRead(t, "00003-open-dm.json", &open)
	if open.Request.Method != directOpenWireMethod || len(open.Body) == 0 {
		t.Fatal("00003-open-dm.json is not the run's conversations.open")
	}
	form := url.Values{}
	for k, v := range open.Request.Body {
		form.Set(k, v)
	}
	var envelope struct {
		Body struct {
			Payload struct {
				TeamID string          `json:"team_id"`
				Event  json.RawMessage `json:"event"`
			} `json:"payload"`
		} `json:"body"`
	}
	directOpenCaptureRead(t, "00028-envelope.json", &envelope)
	if len(envelope.Body.Payload.Event) == 0 {
		t.Fatal("00028-envelope.json is not an event envelope")
	}
	e := directOpenCaptureEvidence{
		workspace: auth.Body.TeamID,
		openForm:  form,
		open:      directOpenHTTPResult{Status: open.Status, Body: open.Body},
		dm:        &directOpenCaptureDM{team: envelope.Body.Payload.TeamID, event: envelope.Body.Payload.Event},
	}
	if e.workspace != directOpenCaptureWorkspace || e.dm.team != directOpenCaptureWorkspace ||
		!reflect.DeepEqual(e.openForm, url.Values{"users": {directOpenCapturePerson}}) {
		t.Fatalf("recorded run changed: workspace %q, DM team %q, open form %v", e.workspace, e.dm.team, e.openForm)
	}
	return e
}

// directOpenCaptureAuthor reads the DM event's user field: in a direct
// message the person's own post names that person.
func directOpenCaptureAuthor(event []byte) string {
	var ev struct {
		User string `json:"user"`
	}
	if json.Unmarshal(event, &ev) != nil {
		return ""
	}
	return ev.User
}

// callback correlates the evidence for one requested identity and reports
// each normalized fact from its own source, so that each opener guard alone
// decides its case:
//   - the open is the recorded one only for the configured workspace and a
//     request the encoder builds identically to the recorded form;
//   - Identity comes from the DM: its envelope's team and its author;
//   - Direct is only the DM's observed channel_type=im;
//   - Conv is the DM's address, including any thread root;
//   - Confirmed is only that the DM's channel is the channel the open returned.
//
// Without DM evidence the wire result alone yields an unconfirmed, non-direct
// result with no identity, whatever its channel ID or flags say.
func (e directOpenCaptureEvidence) callback(ctx context.Context, id directOpenIdentity) (directOpenResult, error) {
	if err := ctx.Err(); err != nil {
		return directOpenResult{}, err
	}
	if id.Workspace != e.workspace {
		return directOpenResult{}, errDirectOpenCaptureUnrecorded
	}
	req, err := encodeDirectOpenRequest(id.Person)
	if err != nil {
		return directOpenResult{}, err
	}
	if !reflect.DeepEqual(req.form(), e.openForm) {
		return directOpenResult{}, errDirectOpenCaptureUnrecorded
	}
	wire, err := decodeDirectOpenResponse(req, e.open)
	if err != nil {
		return directOpenResult{}, err
	}
	if e.dm == nil {
		return directOpenResult{Conv: surface.Conversation{Channel: wire.Channel}}, nil
	}
	facts, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: e.dm.team}, e.dm.event)
	if err != nil {
		return directOpenResult{}, err
	}
	result := directOpenResult{
		Identity:  directOpenIdentity{Workspace: facts.Workspace, Person: directOpenCaptureAuthor(e.dm.event)},
		Conv:      surface.Conversation{Channel: facts.Channel},
		Direct:    facts.Direct,
		Confirmed: facts.Channel == wire.Channel,
	}
	if facts.Root != nil {
		result.Conv.Thread = facts.Root.ID
	}
	return result, nil
}

// directOpenCaptureSource lets one opener see different evidence per call and
// counts the calls.
type directOpenCaptureSource struct {
	mu    sync.Mutex
	calls int
	next  directOpenCaptureEvidence
	wrap  func(context.Context, directOpenResult, error) (directOpenResult, error)
}

func (s *directOpenCaptureSource) set(e directOpenCaptureEvidence, wrap func(context.Context, directOpenResult, error) (directOpenResult, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next, s.wrap = e, wrap
}

func (s *directOpenCaptureSource) callback(ctx context.Context, id directOpenIdentity) (directOpenResult, error) {
	s.mu.Lock()
	s.calls++
	e, wrap := s.next, s.wrap
	s.mu.Unlock()
	r, err := e.callback(ctx, id)
	if wrap != nil {
		return wrap(ctx, r, err)
	}
	return r, err
}

func (s *directOpenCaptureSource) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func newDirectOpenCaptureOpener(t *testing.T, workspace string, e directOpenCaptureEvidence) (*directOpener, *directOpenCaptureSource) {
	t.Helper()
	src := &directOpenCaptureSource{next: e}
	o, err := newDirectOpener(workspace, src.callback)
	if err != nil {
		t.Fatal(err)
	}
	return o, src
}

// directOpenCaptureMutate applies one labelled synthetic change to a copy of
// a captured JSON object. Numbers stay json.Number.
func directOpenCaptureMutate(t *testing.T, data []byte, change func(map[string]any)) []byte {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		t.Fatal(err)
	}
	change(obj)
	out, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// withEvent returns a copy whose DM event carries one synthetic change.
func (e directOpenCaptureEvidence) withEvent(t *testing.T, change func(map[string]any)) directOpenCaptureEvidence {
	t.Helper()
	dm := *e.dm
	dm.event = directOpenCaptureMutate(t, dm.event, change)
	e.dm = &dm
	return e
}

// withOpenBody returns a copy whose open response body carries one synthetic change.
func (e directOpenCaptureEvidence) withOpenBody(t *testing.T, change func(map[string]any)) directOpenCaptureEvidence {
	t.Helper()
	e.open.Body = directOpenCaptureMutate(t, e.open.Body, change)
	return e
}

// forPerson returns synthetic evidence in which the run's open and DM name
// another person, keeping every other recorded fact.
func (e directOpenCaptureEvidence) forPerson(t *testing.T, person string) directOpenCaptureEvidence {
	t.Helper()
	e.openForm = url.Values{"users": {person}}
	return e.withEvent(t, func(ev map[string]any) { ev["user"] = person })
}

// onChannel returns synthetic evidence in which both the open response and
// the DM name another channel, so they still agree.
func (e directOpenCaptureEvidence) onChannel(t *testing.T, channel string) directOpenCaptureEvidence {
	t.Helper()
	e = e.withOpenBody(t, func(top map[string]any) { top["channel"].(map[string]any)["id"] = channel })
	return e.withEvent(t, func(ev map[string]any) { ev["channel"] = channel })
}

func requireDirectOpenCaptureRefused(t *testing.T, label string, o *directOpener, ctx context.Context, person string) error {
	t.Helper()
	got, err := o.open(ctx, person)
	if err == nil || got != (surface.Conversation{}) {
		t.Fatalf("%s: open = %+v, %v; want refusal", label, got, err)
	}
	return err
}

func requireDirectOpenCaptureBound(t *testing.T, label string, o *directOpener, person, channel string) {
	t.Helper()
	got, err := o.open(context.Background(), person)
	if err != nil || got != (surface.Conversation{Channel: channel}) {
		t.Fatalf("%s: open = %+v, %v; want channel %q", label, got, err, channel)
	}
}

func TestDirectOpenCaptureBindsSameRunDM(t *testing.T) {
	e := loadDirectOpenCaptureEvidence(t)
	id := directOpenIdentity{Workspace: e.workspace, Person: directOpenCapturePerson}
	got, err := e.callback(context.Background(), id)
	want := directOpenResult{Identity: id, Conv: surface.Conversation{Channel: directOpenCaptureChannel}, Direct: true, Confirmed: true}
	if err != nil || got != want {
		t.Fatalf("correlated facts = %+v, %v; want %+v", got, err, want)
	}
	o, src := newDirectOpenCaptureOpener(t, e.workspace, e)
	for range 3 {
		requireDirectOpenCaptureBound(t, "recorded run", o, directOpenCapturePerson, directOpenCaptureChannel)
	}
	if src.count() != 1 {
		t.Fatalf("confirmed binding reopened: %d callbacks", src.count())
	}
}

func TestDirectOpenCaptureWireResultAloneIsNoEvidence(t *testing.T) {
	recorded := loadDirectOpenCaptureEvidence(t)
	noDM := recorded
	noDM.dm = nil
	for _, tc := range []struct {
		label string
		e     directOpenCaptureEvidence
	}{
		{"recorded response without DM", noDM},
		{"synthetic: no_op false", noDM.withOpenBody(t, func(top map[string]any) { top["no_op"] = false })},
		{"synthetic: already_open false", noDM.withOpenBody(t, func(top map[string]any) { top["already_open"] = false })},
		{"synthetic: no flags", noDM.withOpenBody(t, func(top map[string]any) { delete(top, "no_op"); delete(top, "already_open") })},
	} {
		t.Run(tc.label, func(t *testing.T) {
			id := directOpenIdentity{Workspace: recorded.workspace, Person: directOpenCapturePerson}
			got, err := tc.e.callback(context.Background(), id)
			// The D-prefixed ID is there and the response succeeded, yet
			// it supplies no identity, direct or confirmed fact.
			if err != nil || !strings.HasPrefix(got.Conv.Channel, "D") ||
				got != (directOpenResult{Conv: surface.Conversation{Channel: got.Conv.Channel}}) {
				t.Fatalf("wire result alone = %+v, %v", got, err)
			}
			o, src := newDirectOpenCaptureOpener(t, recorded.workspace, tc.e)
			requireDirectOpenCaptureRefused(t, tc.label, o, context.Background(), directOpenCapturePerson)
			src.set(recorded, nil)
			requireDirectOpenCaptureBound(t, "with DM evidence", o, directOpenCapturePerson, directOpenCaptureChannel)
			if src.count() != 2 {
				t.Fatalf("callbacks = %d, want 2", src.count())
			}
		})
	}
}

func TestDirectOpenCaptureRefusesUnknownIdentity(t *testing.T) {
	e := loadDirectOpenCaptureEvidence(t)
	for _, tc := range []struct {
		label, workspace, person string
	}{
		{"synthetic: unknown workspace", directOpenCaptureOtherWorkspace, directOpenCapturePerson},
		{"synthetic: unknown person", e.workspace, directOpenCaptureOtherPerson},
	} {
		t.Run(tc.label, func(t *testing.T) {
			o, src := newDirectOpenCaptureOpener(t, tc.workspace, e)
			err := requireDirectOpenCaptureRefused(t, tc.label, o, context.Background(), tc.person)
			if !errors.Is(err, errDirectOpenCaptureUnrecorded) {
				t.Fatalf("%s: err = %v", tc.label, err)
			}
			requireDirectOpenCaptureRefused(t, tc.label+" again", o, context.Background(), tc.person)
			if src.count() != 2 {
				t.Fatalf("refused identity cached: %d callbacks", src.count())
			}
		})
	}
}

// Each case is refused by exactly one opener guard: removing that guard
// makes the case bind.
func TestDirectOpenCaptureRefusesMismatchedEvidence(t *testing.T) {
	e := loadDirectOpenCaptureEvidence(t)
	for _, tc := range []struct {
		label string
		guard string
		e     directOpenCaptureEvidence
	}{
		{"synthetic: DM from another user", "identity",
			e.withEvent(t, func(ev map[string]any) { ev["user"] = directOpenCaptureOtherPerson })},
		{"synthetic: DM in another workspace", "identity",
			func() directOpenCaptureEvidence {
				c := e
				c.dm = &directOpenCaptureDM{team: directOpenCaptureOtherWorkspace, event: e.dm.event}
				return c
			}()},
		{"synthetic: DM in another channel", "confirmed",
			e.withEvent(t, func(ev map[string]any) { ev["channel"] = directOpenCaptureOtherChannel })},
		{"synthetic: open returned another channel", "confirmed",
			e.withOpenBody(t, func(top map[string]any) { top["channel"].(map[string]any)["id"] = directOpenCaptureOtherChannel })},
		{"synthetic: channel_type channel", "direct",
			e.withEvent(t, func(ev map[string]any) { ev["channel_type"] = "channel" })},
		{"synthetic: channel_type mpim", "direct",
			e.withEvent(t, func(ev map[string]any) { ev["channel_type"] = "mpim" })},
		{"synthetic: no channel_type", "direct",
			e.withEvent(t, func(ev map[string]any) { delete(ev, "channel_type") })},
		{"synthetic: threaded DM reply", "thread",
			e.withEvent(t, func(ev map[string]any) { ev["thread_ts"] = "1000000200.000001" })},
	} {
		t.Run(tc.label, func(t *testing.T) {
			o, src := newDirectOpenCaptureOpener(t, e.workspace, tc.e)
			requireDirectOpenCaptureRefused(t, tc.label+" ("+tc.guard+" guard)", o, context.Background(), directOpenCapturePerson)
			// The refusal is not retained either way: the next call must
			// again obtain evidence, and only valid evidence binds.
			requireDirectOpenCaptureRefused(t, tc.label+" again", o, context.Background(), directOpenCapturePerson)
			src.set(e, nil)
			requireDirectOpenCaptureBound(t, "recorded evidence", o, directOpenCapturePerson, directOpenCaptureChannel)
			if src.count() != 3 {
				t.Fatalf("callbacks = %d, want 3", src.count())
			}
		})
	}
}

func TestDirectOpenCaptureFailuresCreateNoBinding(t *testing.T) {
	e := loadDirectOpenCaptureEvidence(t)
	transport, status, rejected := e, e, e.withOpenBody(t, func(top map[string]any) {
		top["ok"] = false
		top["error"] = "synthetic_error"
	})
	transport.open = directOpenHTTPResult{Err: errors.New("synthetic transport failure")}
	status.open.Status = http.StatusInternalServerError
	for _, tc := range []struct {
		label string
		e     directOpenCaptureEvidence
		wrap  func(context.Context, directOpenResult, error) (directOpenResult, error)
		// cancelBefore cancels the caller's context before the open;
		// cancelDuring cancels it while the callback runs, after it has
		// obtained valid evidence.
		cancelBefore, cancelDuring bool
	}{
		{label: "synthetic: transport failure", e: transport},
		{label: "synthetic: HTTP 500", e: status},
		{label: "synthetic: ok=false", e: rejected},
		{label: "synthetic: confirmed facts returned with an error", e: e,
			wrap: func(_ context.Context, r directOpenResult, err error) (directOpenResult, error) {
				if err != nil || !r.Confirmed {
					return r, errors.New("test: recorded evidence did not confirm")
				}
				return r, surface.ErrGone
			}},
		{label: "cancelled during the callback", e: e, cancelDuring: true},
		{label: "cancelled before the callback", e: e, cancelBefore: true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancelBefore {
				cancel()
			}
			wrap := tc.wrap
			if tc.cancelDuring {
				wrap = func(_ context.Context, r directOpenResult, err error) (directOpenResult, error) {
					if err != nil || !r.Confirmed {
						return r, errors.New("test: recorded evidence did not confirm")
					}
					cancel()
					return r, nil
				}
			}
			o, src := newDirectOpenCaptureOpener(t, e.workspace, tc.e)
			src.set(tc.e, wrap)
			requireDirectOpenCaptureRefused(t, tc.label, o, ctx, directOpenCapturePerson)
			// Nothing reusable remains: a later call without DM evidence is
			// still refused, and only valid evidence binds.
			noDM := e
			noDM.dm = nil
			src.set(noDM, nil)
			requireDirectOpenCaptureRefused(t, "later call without DM evidence", o, context.Background(), directOpenCapturePerson)
			src.set(e, nil)
			requireDirectOpenCaptureBound(t, "later call with recorded evidence", o, directOpenCapturePerson, directOpenCaptureChannel)
			wantCalls := 3
			if tc.cancelBefore {
				wantCalls = 2
			}
			if src.count() != wantCalls {
				t.Fatalf("callbacks = %d, want %d", src.count(), wantCalls)
			}
		})
	}
}

func TestDirectOpenCaptureRefusesConflictingBindings(t *testing.T) {
	e := loadDirectOpenCaptureEvidence(t)

	t.Run("synthetic: another person confirmed on the bound channel", func(t *testing.T) {
		o, src := newDirectOpenCaptureOpener(t, e.workspace, e)
		requireDirectOpenCaptureBound(t, "recorded person", o, directOpenCapturePerson, directOpenCaptureChannel)
		other := e.forPerson(t, directOpenCaptureOtherPerson)
		got, err := other.callback(context.Background(), directOpenIdentity{Workspace: e.workspace, Person: directOpenCaptureOtherPerson})
		if err != nil || !got.Confirmed || !got.Direct || got.Conv.Channel != directOpenCaptureChannel {
			t.Fatalf("synthetic evidence does not confirm: %+v, %v", got, err)
		}
		src.set(other, nil)
		requireDirectOpenCaptureRefused(t, "rebinding the channel", o, context.Background(), directOpenCaptureOtherPerson)
		requireDirectOpenCaptureBound(t, "recorded person kept", o, directOpenCapturePerson, directOpenCaptureChannel)
		if src.count() != 2 {
			t.Fatalf("callbacks = %d, want 2", src.count())
		}
	})

	t.Run("synthetic: concurrent confirmation of another channel", func(t *testing.T) {
		moved := e.onChannel(t, directOpenCaptureOtherChannel)
		entered := make(chan struct{}, 2)
		first, second := make(chan struct{}), make(chan struct{})
		var mu sync.Mutex
		calls := 0
		o, err := newDirectOpener(e.workspace, func(ctx context.Context, id directOpenIdentity) (directOpenResult, error) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			entered <- struct{}{}
			if n == 1 {
				<-first
				return e.callback(ctx, id)
			}
			<-second
			return moved.callback(ctx, id)
		})
		if err != nil {
			t.Fatal(err)
		}
		type outcome struct {
			conv surface.Conversation
			err  error
		}
		results := make(chan outcome, 2)
		for range 2 {
			go func() {
				c, err := o.open(context.Background(), directOpenCapturePerson)
				results <- outcome{c, err}
			}()
			<-entered
		}
		close(first)
		if r := <-results; r.err != nil || r.conv != (surface.Conversation{Channel: directOpenCaptureChannel}) {
			t.Fatalf("recorded evidence = %+v", r)
		}
		close(second)
		if r := <-results; r.err == nil || r.conv != (surface.Conversation{}) {
			t.Fatalf("conflicting confirmation accepted: %+v", r)
		}
		requireDirectOpenCaptureBound(t, "binding kept", o, directOpenCapturePerson, directOpenCaptureChannel)
		mu.Lock()
		defer mu.Unlock()
		if calls != 2 {
			t.Fatalf("callbacks = %d, want 2", calls)
		}
	})
}

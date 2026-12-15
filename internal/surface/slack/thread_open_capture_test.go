package slack

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These tests join the merged thread-open executor with the merged readers of
// recorded Slack payloads. Addresses and acknowledgements come from unchanged
// captures. The only invented inputs are the labelled synthetic
// reconciliation facts below, the operation keys, a foreign channel and a
// lost transport result; none of them is service evidence.

const (
	// Captured values, repeated so that drift in a reader or a recording
	// fails here instead of agreeing with itself.
	threadOpenCaptureBotWorkspace = "T0000000058"
	threadOpenCaptureBotChannel   = "C0000000004"
	threadOpenCaptureParentTS     = "1000000002.464549"
	threadOpenCaptureParentAck    = "bot-2026-11-28/00006-post-text.json"
	threadOpenCaptureReplyAck     = "bot-2026-11-28/00015-post-thread-0.json"
	threadOpenCaptureOperation    = "capture/control-start"
)

// threadOpenCaptureSyntheticHistory is SYNTHETIC normalized reconciliation
// evidence. No capture records an authoritative metadata search, so this fact
// only lets the executor reach its post step. It is not evidence that Slack
// metadata can recover a lost post, nor of exactly-once posting across a
// daemon restart; complete=false stands for an unresolved read.
func threadOpenCaptureSyntheticHistory(conv surface.Conversation, key string, complete bool) deliveryHistory {
	return deliveryHistory{Conv: conv, Key: key, Complete: complete}
}

// threadOpenCaptureBotTeam reads the bot run's authenticated team, which
// stands in for the caller's trusted workspace of the acknowledgements.
func threadOpenCaptureBotTeam(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(messageAddressBotRun + "00002-auth.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Request struct {
			Method string `json:"method"`
		} `json:"request"`
		Body struct {
			OK     bool   `json:"ok"`
			TeamID string `json:"team_id"`
		} `json:"body"`
	}
	if err := json.Unmarshal(data, &rec); err != nil || rec.Request.Method != "auth.test" || !rec.Body.OK {
		t.Fatalf("not the recorded auth.test: %v", err)
	}
	if rec.Body.TeamID != threadOpenCaptureBotWorkspace {
		t.Fatalf("captured team = %q", rec.Body.TeamID)
	}
	return rec.Body.TeamID
}

// threadOpenCaptureRequest turns decoded trigger facts and the root that the
// caller established for them into a request. It copies fields only and
// decides nothing: the executor's planner checks the binding.
func threadOpenCaptureRequest(trigger messageAddressFacts, rootID string) threadOpenRequest {
	conv := surface.Conversation{Channel: trigger.Channel}
	if trigger.Root != nil {
		conv.Thread = trigger.Root.ID
	}
	ref := threadOpenReference{trigger.Workspace, surface.MessageRef{Conv: conv, ID: trigger.ID}}
	root := threadOpenReference{trigger.Workspace, surface.MessageRef{Conv: surface.Conversation{Channel: trigger.Channel}, ID: rootID}}
	return threadOpenRequest{
		Workspace: trigger.Workspace, Channel: trigger.Channel, Operation: "capture/" + trigger.ID,
		Trigger: &ref, Binding: &threadOpenRootBinding{Trigger: ref, Root: root},
	}
}

// establishedRoot is the root a decoded message already belongs to: its
// thread's root, or the message itself when it is a channel post.
func establishedRoot(t *testing.T, f messageAddressFacts) string {
	t.Helper()
	if f.Root == nil {
		return f.ID
	}
	if f.Root.Workspace != f.Workspace || f.Root.Channel != f.Channel {
		t.Fatalf("decoded root leaves its conversation: %+v", f.Root)
	}
	return f.Root.ID
}

type threadOpenCaptureTrigger struct {
	name     string
	facts    messageAddressFacts
	wantRoot string
}

// threadOpenCaptureTriggers decodes the recorded person channel post, reply
// and broadcast events and the bot run's recorded thread parent and reply.
func threadOpenCaptureTriggers(t *testing.T) []threadOpenCaptureTrigger {
	t.Helper()
	var out []threadOpenCaptureTrigger
	for _, c := range []struct {
		file string
		kind inboundMessageKind
		root string
	}{
		{"00009-envelope.json", inboundChannelPost, "1000000070.324339"},
		{"00012-envelope.json", inboundReply, messageAddressRootTS},
		{"00023-envelope.json", inboundReplyBroadcast, messageAddressRootTS},
	} {
		workspace, event := messageAddressEnvelope(t, c.file)
		f, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: workspace}, event)
		if err != nil || f.Kind != c.kind || f.Workspace != messageAddressWorkspace || f.Channel != messageAddressCapturedChannel {
			t.Fatalf("%s: decoded %+v, %v", c.file, f, err)
		}
		out = append(out, threadOpenCaptureTrigger{"person " + c.file, f, c.root})
	}
	channel, parentTS, team, messages := messageAddressReplies(t)
	for i, kind := range []inboundMessageKind{inboundChannelPost, inboundReply} {
		f, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: team, Channel: channel}, messages[i])
		if err != nil || f.Kind != kind {
			t.Fatalf("replies record %d: decoded %+v, %v", i, f, err)
		}
		out = append(out, threadOpenCaptureTrigger{"bot replies record " + []string{"parent", "reply"}[i], f, parentTS})
	}
	return out
}

func newThreadOpenCaptureExecutor(t *testing.T) *threadOpenExecutor {
	t.Helper()
	q := newDeliveryQueue(4)
	t.Cleanup(q.cancel)
	// A real delivery executor is present, so reuse cannot be explained by a
	// missing delivery path.
	return &threadOpenExecutor{delivery: &deliveryExecutor{queue: q}}
}

// TestThreadOpenCaptureReusesEstablishedRoots is the named control for root
// reuse: an established root is reused as is, without history or post.
func TestThreadOpenCaptureReusesEstablishedRoots(t *testing.T) {
	for _, tr := range threadOpenCaptureTriggers(t) {
		t.Run(tr.name, func(t *testing.T) {
			root := establishedRoot(t, tr.facts)
			if root != tr.wantRoot {
				t.Fatalf("established root = %q; want captured %q", root, tr.wantRoot)
			}
			e := newThreadOpenCaptureExecutor(t)
			request := threadOpenCaptureRequest(tr.facts, root)
			want := surface.Conversation{Channel: tr.facts.Channel, Thread: tr.wantRoot}
			for range 2 {
				got, err := e.open(context.Background(), request, noThreadOpenCallbacks(t))
				if err != nil || got != want {
					t.Fatalf("open = %+v, %v; want %+v", got, err, want)
				}
			}
		})
	}
}

// TestThreadOpenCaptureRefusesContradictoryRoot is the named control for the
// root binding: a recorded trigger bound to a root it does not belong to is
// refused before any callback.
func TestThreadOpenCaptureRefusesContradictoryRoot(t *testing.T) {
	triggers := threadOpenCaptureTriggers(t)
	byName := map[string]messageAddressFacts{}
	for _, tr := range triggers {
		byName[tr.name] = tr.facts
	}
	post, reply, broadcast := byName["person 00009-envelope.json"], byName["person 00012-envelope.json"], byName["person 00023-envelope.json"]
	for _, c := range []struct {
		name  string
		facts messageAddressFacts
		root  string
	}{
		{"reply bound to itself", reply, reply.ID},
		{"reply bound to a sibling broadcast", reply, broadcast.ID},
		{"broadcast bound to itself", broadcast, broadcast.ID},
		{"channel post bound to another thread's root", post, messageAddressRootTS},
		{"reply bound to an unrelated channel post", reply, post.ID},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newThreadOpenCaptureExecutor(t)
			got, err := e.open(context.Background(), threadOpenCaptureRequest(c.facts, c.root), noThreadOpenCallbacks(t))
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, errThreadOpenRefused) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	// A root in another conversation is not this trigger's root either.
	t.Run("root in another channel", func(t *testing.T) {
		request := threadOpenCaptureRequest(reply, messageAddressRootTS)
		request.Binding.Root.Ref.Conv.Channel = "D0000000007"
		got, err := newThreadOpenCaptureExecutor(t).open(context.Background(), request, noThreadOpenCallbacks(t))
		requireThreadOpenFailure(t, got, err)
	})
}

type threadOpenCaptureCalls struct {
	reads, posts int
	postErrs     []error
}

// threadOpenCaptureCallbacks answers reconciliation with the labelled synthetic
// fact and decodes result as the acknowledgement of the executor's own pending
// conversation, binding the decoded reference to the supplied operation key.
func threadOpenCaptureCallbacks(t *testing.T, calls *threadOpenCaptureCalls, complete bool, result postHTTPResult) deliveryCallbacks {
	t.Helper()
	return deliveryCallbacks{
		history: func(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
			calls.reads++
			return threadOpenCaptureSyntheticHistory(conv, key, complete), nil
		},
		post: func(_ context.Context, conv surface.Conversation, key string) (deliveryResult, error) {
			calls.posts++
			if conv.Thread != "" || key == "" {
				t.Errorf("post target = %+v, %q", conv, key)
			}
			ref, err := decodePostAcknowledgement(conv, result)
			calls.postErrs = append(calls.postErrs, err)
			if err != nil {
				return deliveryResult{}, err
			}
			return deliveryResult{Accepted: true, Key: key, Ref: ref}, nil
		},
	}
}

func threadOpenCaptureControl(t *testing.T, channel string) threadOpenRequest {
	return threadOpenRequest{Workspace: threadOpenCaptureBotTeam(t), Channel: channel, Operation: threadOpenCaptureOperation}
}

// TestThreadOpenCaptureControlStartBindsCapturedParent: a control start posts
// once, the captured channel-parent acknowledgement becomes the parent of
// exactly the supplied operation, and repeating it reuses that parent.
func TestThreadOpenCaptureControlStartBindsCapturedParent(t *testing.T) {
	capture := loadPostAckCapture(t, threadOpenCaptureParentAck)
	if capture.pending != (surface.Conversation{Channel: threadOpenCaptureBotChannel}) {
		t.Fatalf("captured parent target = %+v", capture.pending)
	}
	e := newThreadOpenCaptureExecutor(t)
	request := threadOpenCaptureControl(t, threadOpenCaptureBotChannel)
	var calls threadOpenCaptureCalls
	callbacks := threadOpenCaptureCallbacks(t, &calls, true, capture.result)
	var keys []string
	post := callbacks.post
	callbacks.post = func(ctx context.Context, conv surface.Conversation, key string) (deliveryResult, error) {
		keys = append(keys, key)
		return post(ctx, conv, key)
	}
	want := surface.Conversation{Channel: threadOpenCaptureBotChannel, Thread: threadOpenCaptureParentTS}
	for range 3 {
		got, err := e.open(context.Background(), request, callbacks)
		if err != nil || got != want {
			t.Fatalf("open = %+v, %v; want %+v", got, err, want)
		}
	}
	if calls.reads != 1 || calls.posts != 1 || len(keys) != 1 || keys[0] != threadOpenCaptureOperation {
		t.Fatalf("reads=%d posts=%d keys=%q; want one read and one post for the operation", calls.reads, calls.posts, keys)
	}
	// The parent belongs to this operation only: another operation or target
	// on the same executor cannot take it over.
	for name, change := range map[string]func(*threadOpenRequest){
		"operation": func(r *threadOpenRequest) { r.Operation = "capture/other" },
		"channel":   func(r *threadOpenRequest) { r.Channel = "C0000000999" },
		"workspace": func(r *threadOpenRequest) { r.Workspace = messageAddressWorkspace },
	} {
		changed := request
		change(&changed)
		got, err := e.open(context.Background(), changed, noThreadOpenCallbacks(t))
		requireThreadOpenFailure(t, got, err)
		if !errors.Is(err, errThreadOpenRefused) {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
	if calls.posts != 1 {
		t.Fatalf("posts = %d", calls.posts)
	}
}

// TestThreadOpenCaptureRefusesUnconfirmedParents is the named control for exact
// parent-target binding: a reply acknowledgement, an acknowledgement from a
// foreign channel and a lost response never become a parent, and the next
// open must reconcile again rather than reuse or repost.
func TestThreadOpenCaptureRefusesUnconfirmedParents(t *testing.T) {
	parentAck := loadPostAckCapture(t, threadOpenCaptureParentAck)
	replyAck := loadPostAckCapture(t, threadOpenCaptureReplyAck)
	if replyAck.pending != (surface.Conversation{Channel: threadOpenCaptureBotChannel, Thread: threadOpenCaptureParentTS}) {
		t.Fatalf("captured reply target = %+v", replyAck.pending)
	}
	for _, c := range []struct {
		name    string
		channel string
		result  postHTTPResult
		want    error
	}{
		{"reply acknowledgement", threadOpenCaptureBotChannel, replyAck.result, errPostAckMismatch},
		{"foreign channel", "C0000000999", parentAck.result, errPostAckMismatch},
		{"lost response", threadOpenCaptureBotChannel, postHTTPResult{Err: errors.New("synthetic: response lost")}, errPostAckTransport},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newThreadOpenCaptureExecutor(t)
			request := threadOpenCaptureControl(t, c.channel)
			var calls threadOpenCaptureCalls
			got, err := e.open(context.Background(), request, threadOpenCaptureCallbacks(t, &calls, true, c.result))
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, c.want) || calls.reads != 1 || calls.posts != 1 {
				t.Fatalf("err=%v reads=%d posts=%d; want %v after one read and one post", err, calls.reads, calls.posts, c.want)
			}
			// With only an unresolved (synthetic) read, the next open neither
			// reuses a parent nor posts again.
			got, err = e.open(context.Background(), request, threadOpenCaptureCallbacks(t, &calls, false, parentAck.result))
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, errDeliveryHistory) || calls.reads != 2 || calls.posts != 1 {
				t.Fatalf("after refusal: err=%v reads=%d posts=%d", err, calls.reads, calls.posts)
			}
		})
	}
}

// Even a callback that skips the decoder and reports the captured reply's own
// reference as accepted cannot confirm a reply as the new parent.
func TestThreadOpenCaptureRefusesReplyReferenceAsParent(t *testing.T) {
	replyAck := loadPostAckCapture(t, threadOpenCaptureReplyAck)
	reply, err := decodePostAcknowledgement(replyAck.pending, replyAck.result)
	if err != nil || reply.Conv.Thread != threadOpenCaptureParentTS {
		t.Fatalf("captured reply = %+v, %v", reply, err)
	}
	e := newThreadOpenCaptureExecutor(t)
	request := threadOpenCaptureControl(t, threadOpenCaptureBotChannel)
	posts := 0
	got, err := e.open(context.Background(), request, deliveryCallbacks{
		history: func(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
			return threadOpenCaptureSyntheticHistory(conv, key, true), nil
		},
		post: func(_ context.Context, _ surface.Conversation, key string) (deliveryResult, error) {
			posts++
			return deliveryResult{Accepted: true, Key: key, Ref: reply}, nil
		},
	})
	requireThreadOpenFailure(t, got, err)
	if posts != 1 {
		t.Fatalf("posts = %d", posts)
	}
}

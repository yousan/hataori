package slack

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

const (
	messageAddressPersonRun = "testdata/captures/person-2026-11-28/"
	messageAddressBotRun    = "testdata/captures/bot-2026-11-28/"
	// Captured values, repeated here so a decoder that drifts from the
	// recordings fails instead of agreeing with itself.
	messageAddressWorkspace       = "T0000000022"
	messageAddressCapturedChannel = "C0000000005"
	messageAddressRootTS          = "1000000000.527729"
	messageAddressReplyTS         = "1000000109.100059"
)

// messageAddressEnvelope returns a captured Events API event object and the
// payload's team_id, which stands in for the caller's trusted workspace.
func messageAddressEnvelope(t *testing.T, name string) (workspace string, event []byte) {
	t.Helper()
	data, err := os.ReadFile(messageAddressPersonRun + name)
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Body struct {
			Payload struct {
				TeamID string          `json:"team_id"`
				Event  json.RawMessage `json:"event"`
			} `json:"payload"`
		} `json:"body"`
	}
	if err := json.Unmarshal(data, &rec); err != nil || len(rec.Body.Payload.Event) == 0 {
		t.Fatalf("%s: not an event envelope: %v", name, err)
	}
	return rec.Body.Payload.TeamID, rec.Body.Payload.Event
}

// messageAddressReplies returns the recorded replies request's channel and
// root, and its message records, which carry no channel of their own.
func messageAddressReplies(t *testing.T) (channel, ts string, team string, messages []json.RawMessage) {
	t.Helper()
	data, err := os.ReadFile(messageAddressBotRun + "00030-replies-1.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Request struct {
			Method string `json:"method"`
			Body   struct {
				Channel string `json:"channel"`
				TS      string `json:"ts"`
			} `json:"body"`
		} `json:"request"`
		Body struct {
			Messages []json.RawMessage `json:"messages"`
		} `json:"body"`
	}
	if err := json.Unmarshal(data, &rec); err != nil || rec.Request.Method != "conversations.replies" || len(rec.Body.Messages) < 2 {
		t.Fatalf("not the recorded replies page: %v", err)
	}
	var first struct {
		Team string `json:"team"`
	}
	if err := json.Unmarshal(rec.Body.Messages[0], &first); err != nil || first.Team == "" {
		t.Fatalf("replies parent has no team: %v", err)
	}
	return rec.Request.Body.Channel, rec.Request.Body.TS, first.Team, rec.Body.Messages
}

func messageAddressCapturedRoot(workspace, channel string) *inboundThreadRoot {
	return &inboundThreadRoot{Workspace: workspace, Channel: channel, ID: messageAddressRootTS}
}

func TestMessageAddressWireCapturedEvents(t *testing.T) {
	root := messageAddressCapturedRoot(messageAddressWorkspace, messageAddressCapturedChannel)
	for _, tc := range []struct {
		file string
		want messageAddressFacts
	}{
		{"00009-envelope.json", messageAddressFacts{ID: "1000000070.324339", Kind: inboundChannelPost}},
		{"00012-envelope.json", messageAddressFacts{ID: messageAddressReplyTS, Root: root, Kind: inboundReply}},
		// The edit and the delete name the reply they change, not their own event times.
		{"00015-envelope.json", messageAddressFacts{ID: messageAddressReplyTS, Root: root, Kind: inboundEdit}},
		{"00018-envelope.json", messageAddressFacts{ID: messageAddressReplyTS, Root: root, Kind: inboundDelete}},
		{"00023-envelope.json", messageAddressFacts{ID: "1000000180.267269", Root: root, Kind: inboundReplyBroadcast}},
		{"00028-envelope.json", messageAddressFacts{Channel: "D0000000007", ID: "1000000206.369789", Kind: inboundChannelPost, ChannelType: "im", Direct: true}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			workspace, event := messageAddressEnvelope(t, tc.file)
			if workspace != messageAddressWorkspace {
				t.Fatalf("capture workspace = %q", workspace)
			}
			want := tc.want
			want.Workspace = workspace
			if want.Channel == "" {
				want.Channel = messageAddressCapturedChannel
			}
			if want.ChannelType == "" {
				want.ChannelType = "group"
			}
			got, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: workspace}, event)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("decode = %+v (root %+v), %v; want %+v (root %+v)", got, got.Root, err, want, want.Root)
			}
			// A matching trusted channel is accepted; the decoder does not
			// prefer one source over the other.
			again, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: workspace, Channel: want.Channel}, event)
			if err != nil || !reflect.DeepEqual(again, want) {
				t.Fatalf("decode with matching channel = %+v, %v", again, err)
			}
		})
	}
}

// The recorded parent has thread_ts equal to its own ts: it is a channel
// parent, not a reply inside its own thread.
func TestMessageAddressWireCapturedParent(t *testing.T) {
	channel, parentTS, team, messages := messageAddressReplies(t)
	in := messageAddressWireInput{Workspace: team, Channel: channel}
	parent, err := decodeMessageAddressWire(in, messages[0])
	want := messageAddressFacts{Workspace: team, Channel: channel, ID: parentTS, Kind: inboundChannelPost}
	if err != nil || !reflect.DeepEqual(parent, want) {
		t.Fatalf("parent = %+v, %v; want %+v", parent, err, want)
	}
	reply, err := decodeMessageAddressWire(in, messages[1])
	wantRoot := &inboundThreadRoot{Workspace: team, Channel: channel, ID: parentTS}
	if err != nil || reply.Kind != inboundReply || !reflect.DeepEqual(reply.Root, wantRoot) || reply.ID == parentTS {
		t.Fatalf("reply = %+v (root %+v), %v", reply, reply.Root, err)
	}
	// Without a trusted channel a history record has no channel identity.
	if got, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: team}, messages[0]); err == nil || got != (messageAddressFacts{}) {
		t.Fatalf("channel-less record = %+v, %v", got, err)
	}

	// The broadcast's embedded root object is the same kind of parent.
	workspace, event := messageAddressEnvelope(t, "00023-envelope.json")
	var broadcast struct {
		Root json.RawMessage `json:"root"`
	}
	if err := json.Unmarshal(event, &broadcast); err != nil || len(broadcast.Root) == 0 {
		t.Fatalf("broadcast has no root object: %v", err)
	}
	got, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: workspace, Channel: messageAddressCapturedChannel}, broadcast.Root)
	want = messageAddressFacts{Workspace: workspace, Channel: messageAddressCapturedChannel, ID: messageAddressRootTS, Kind: inboundChannelPost}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("root object = %+v, %v; want %+v", got, err, want)
	}
}

// Test-only composition: the decoded facts plus an explicitly normalized
// author reach the merged projector. The author here is not classified.
func TestMessageAddressWireComposesWithProjector(t *testing.T) {
	author := surface.Author{Kind: surface.Person, ID: "normalized-author"}
	project := func(f messageAddressFacts) (surface.Inbound, bool, error) {
		return projectInboundAddress(inboundAddressMessage{
			Workspace: f.Workspace, Channel: f.Channel, ID: f.ID, Root: f.Root,
			Kind: f.Kind, Author: author, Direct: f.Direct,
		})
	}
	decode := func(file string) messageAddressFacts {
		workspace, event := messageAddressEnvelope(t, file)
		f, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: workspace}, event)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		return f
	}

	for _, file := range []string{"00012-envelope.json", "00023-envelope.json"} {
		got, deliver, err := project(decode(file))
		want := surface.MessageRef{Conv: surface.Conversation{Channel: messageAddressCapturedChannel, Thread: messageAddressRootTS}}
		if err != nil || !deliver || got.Ref.Conv != want.Conv || got.Ref.ID == messageAddressRootTS {
			t.Fatalf("%s: %+v, %t, %v", file, got, deliver, err)
		}
	}
	// One broadcast is exactly one threaded input, never also a channel post.
	if got, _, _ := project(decode("00023-envelope.json")); got.Ref.ID != "1000000180.267269" {
		t.Fatalf("broadcast identity = %q", got.Ref.ID)
	}
	dm, deliver, err := project(decode("00028-envelope.json"))
	if err != nil || !deliver || !dm.Direct || dm.Ref.Conv.Thread != "" {
		t.Fatalf("dm = %+v, %t, %v", dm, deliver, err)
	}
	for _, file := range []string{"00015-envelope.json", "00018-envelope.json"} {
		got, deliver, err := project(decode(file))
		if err != nil || deliver || !reflect.DeepEqual(got, surface.Inbound{}) {
			t.Fatalf("%s mutation became input: %+v, %t, %v", file, got, deliver, err)
		}
	}

	channel, _, team, messages := messageAddressReplies(t)
	parent, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: team, Channel: channel}, messages[0])
	if err != nil {
		t.Fatal(err)
	}
	got, deliver, err := project(parent)
	if err != nil || !deliver || got.Ref.Conv != (surface.Conversation{Channel: channel}) {
		t.Fatalf("parent = %+v, %t, %v", got, deliver, err)
	}
}

// Timestamps are kept as exact strings: spellings that a float or a
// canonicalizer would change survive unchanged.
func TestMessageAddressWireKeepsExactTimestamps(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00012-envelope.json")
	const id, thread = "1000000109.1000590000001", "01000000000.5277290"
	data := messageAddressMutate(t, event, func(ev map[string]any) {
		ev["ts"], ev["thread_ts"] = id, thread
	})
	got, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: workspace}, data)
	if err != nil || got.ID != id || got.Root == nil || got.Root.ID != thread {
		t.Fatalf("decode = %+v (root %+v), %v", got, got.Root, err)
	}
}

func messageAddressMutate(t *testing.T, event []byte, change func(ev map[string]any)) []byte {
	t.Helper()
	var ev map[string]any
	if err := json.Unmarshal(event, &ev); err != nil {
		t.Fatal(err)
	}
	change(ev)
	data, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func messageAddressObject(ev map[string]any, key string) map[string]any {
	return ev[key].(map[string]any)
}

func TestMessageAddressWireRefusesWithoutFacts(t *testing.T) {
	type change func(ev map[string]any)
	cases := []struct {
		name    string
		file    string
		in      *messageAddressWireInput
		change  change
		raw     string
		wantErr error
	}{
		{name: "no trusted workspace", file: "00009-envelope.json", in: &messageAddressWireInput{}, wantErr: errMessageAddressInput},
		{name: "conflicting trusted channel", file: "00009-envelope.json", in: &messageAddressWireInput{Workspace: messageAddressWorkspace, Channel: "C0000000999"}, wantErr: errMessageAddressInput},
		{name: "no channel", file: "00009-envelope.json", change: func(ev map[string]any) { delete(ev, "channel") }, wantErr: errMessageAddressInput},
		{name: "empty channel", file: "00009-envelope.json", change: func(ev map[string]any) { ev["channel"] = "" }, wantErr: errMessageAddressMalformed},
		{name: "malformed json", raw: `{"type":"message","ts":`, wantErr: errMessageAddressMalformed},
		{name: "trailing data", file: "00009-envelope.json", raw: "suffix", wantErr: errMessageAddressMalformed},
		{name: "array", raw: `[]`, wantErr: errMessageAddressMalformed},
		{name: "null object", raw: `null`, wantErr: errMessageAddressUnsupported},
		{name: "not a message", file: "00009-envelope.json", change: func(ev map[string]any) { ev["type"] = "reaction_added" }, wantErr: errMessageAddressUnsupported},
		{name: "no type", file: "00009-envelope.json", change: func(ev map[string]any) { delete(ev, "type") }, wantErr: errMessageAddressUnsupported},
		{name: "unsupported subtype", file: "00009-envelope.json", change: func(ev map[string]any) { ev["subtype"] = "channel_join" }, wantErr: errMessageAddressUnsupported},
		{name: "bot message subtype", file: "00009-envelope.json", change: func(ev map[string]any) { ev["subtype"] = "bot_message" }, wantErr: errMessageAddressUnsupported},
		{name: "empty channel type", file: "00028-envelope.json", change: func(ev map[string]any) { ev["channel_type"] = "" }, wantErr: errMessageAddressMalformed},
		{name: "numeric channel type", file: "00028-envelope.json", change: func(ev map[string]any) { ev["channel_type"] = 1 }, wantErr: errMessageAddressMalformed},
		{name: "no ts", file: "00009-envelope.json", change: func(ev map[string]any) { delete(ev, "ts") }, wantErr: errMessageAddressIdentity},
		{name: "null ts", file: "00009-envelope.json", change: func(ev map[string]any) { ev["ts"] = nil }, wantErr: errMessageAddressMalformed},
		{name: "float ts", file: "00009-envelope.json", change: func(ev map[string]any) { ev["ts"] = 1000000070.324339 }, wantErr: errMessageAddressMalformed},
		{name: "ts without fraction", file: "00009-envelope.json", change: func(ev map[string]any) { ev["ts"] = "1000000070" }, wantErr: errMessageAddressMalformed},
		{name: "signed ts", file: "00009-envelope.json", change: func(ev map[string]any) { ev["ts"] = "-1000000070.324339" }, wantErr: errMessageAddressMalformed},
		{name: "zero ts", file: "00009-envelope.json", change: func(ev map[string]any) { ev["ts"] = "0000000000.000000" }, wantErr: errMessageAddressMalformed},
		{name: "malformed thread ts", file: "00012-envelope.json", change: func(ev map[string]any) { ev["thread_ts"] = "root" }, wantErr: errMessageAddressMalformed},
		{name: "null thread ts", file: "00012-envelope.json", change: func(ev map[string]any) { ev["thread_ts"] = nil }, wantErr: errMessageAddressMalformed},
		{name: "ambiguous parent spelling", file: "00012-envelope.json", change: func(ev map[string]any) { ev["thread_ts"] = messageAddressReplyTS + "0" }, wantErr: errMessageAddressIdentity},
		{name: "plain message with deleted ts", file: "00012-envelope.json", change: func(ev map[string]any) { ev["deleted_ts"] = messageAddressReplyTS }, wantErr: errMessageAddressUnsupported},
		{name: "plain message with previous message", file: "00012-envelope.json", change: func(ev map[string]any) { ev["previous_message"] = map[string]any{"ts": messageAddressReplyTS} }, wantErr: errMessageAddressUnsupported},
		{name: "broadcast without thread", file: "00023-envelope.json", change: func(ev map[string]any) { delete(ev, "thread_ts"); delete(ev, "root") }, wantErr: errMessageAddressIdentity},
		{name: "broadcast as its own root", file: "00023-envelope.json", change: func(ev map[string]any) {
			ev["thread_ts"] = ev["ts"]
			delete(ev, "root")
		}, wantErr: errMessageAddressIdentity},
		{name: "broadcast root object names another root", file: "00023-envelope.json", change: func(ev map[string]any) {
			messageAddressObject(ev, "root")["ts"] = "1000000001.000000"
		}, wantErr: errMessageAddressIdentity},
		{name: "broadcast root object is itself a reply", file: "00023-envelope.json", change: func(ev map[string]any) {
			messageAddressObject(ev, "root")["thread_ts"] = "1000000001.000000"
		}, wantErr: errMessageAddressIdentity},
		{name: "broadcast root object without ts", file: "00023-envelope.json", change: func(ev map[string]any) {
			delete(messageAddressObject(ev, "root"), "ts")
		}, wantErr: errMessageAddressIdentity},
		{name: "null root object", file: "00023-envelope.json", change: func(ev map[string]any) { ev["root"] = nil }, wantErr: errMessageAddressMalformed},
		{name: "edit without message", file: "00015-envelope.json", change: func(ev map[string]any) { delete(ev, "message") }, wantErr: errMessageAddressIdentity},
		{name: "edit with null message", file: "00015-envelope.json", change: func(ev map[string]any) { ev["message"] = nil }, wantErr: errMessageAddressMalformed},
		{name: "edit without message ts", file: "00015-envelope.json", change: func(ev map[string]any) {
			delete(messageAddressObject(ev, "message"), "ts")
		}, wantErr: errMessageAddressIdentity},
		{name: "edit of another message", file: "00015-envelope.json", change: func(ev map[string]any) {
			messageAddressObject(ev, "previous_message")["ts"] = "1000000108.000000"
		}, wantErr: errMessageAddressIdentity},
		{name: "edit moved between threads", file: "00015-envelope.json", change: func(ev map[string]any) {
			delete(messageAddressObject(ev, "previous_message"), "thread_ts")
		}, wantErr: errMessageAddressIdentity},
		{name: "edit in another channel", file: "00015-envelope.json", change: func(ev map[string]any) {
			messageAddressObject(ev, "message")["channel"] = "C0000000999"
		}, wantErr: errMessageAddressIdentity},
		{name: "edit with deleted ts", file: "00015-envelope.json", change: func(ev map[string]any) { ev["deleted_ts"] = messageAddressReplyTS }, wantErr: errMessageAddressIdentity},
		{name: "edit with malformed event time", file: "00015-envelope.json", change: func(ev map[string]any) { ev["ts"] = "later" }, wantErr: errMessageAddressMalformed},
		{name: "edit of unsupported inner subtype", file: "00015-envelope.json", change: func(ev map[string]any) {
			messageAddressObject(ev, "message")["subtype"] = "bot_message"
		}, wantErr: errMessageAddressUnsupported},
		{name: "delete without deleted ts", file: "00018-envelope.json", change: func(ev map[string]any) { delete(ev, "deleted_ts") }, wantErr: errMessageAddressIdentity},
		{name: "delete of another message", file: "00018-envelope.json", change: func(ev map[string]any) { ev["deleted_ts"] = "1000000108.000000" }, wantErr: errMessageAddressIdentity},
		{name: "delete with message", file: "00018-envelope.json", change: func(ev map[string]any) {
			ev["message"] = messageAddressObject(ev, "previous_message")
		}, wantErr: errMessageAddressUnsupported},
		{name: "delete with malformed previous thread", file: "00018-envelope.json", change: func(ev map[string]any) {
			messageAddressObject(ev, "previous_message")["thread_ts"] = 1000000000.527729
		}, wantErr: errMessageAddressMalformed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := messageAddressWireInput{Workspace: messageAddressWorkspace}
			if tc.in != nil {
				in = *tc.in
			}
			var data []byte
			if tc.file != "" {
				_, data = messageAddressEnvelope(t, tc.file)
				// Every refusal starts from a capture that decodes.
				if _, err := decodeMessageAddressWire(messageAddressWireInput{Workspace: messageAddressWorkspace}, data); err != nil {
					t.Fatalf("unchanged capture refused: %v", err)
				}
				if tc.change != nil {
					data = messageAddressMutate(t, data, tc.change)
				}
			}
			data = append(data, tc.raw...)
			got, err := decodeMessageAddressWire(in, data)
			if !errors.Is(err, tc.wantErr) || got != (messageAddressFacts{}) {
				t.Fatalf("decode = %+v, %v; want zero facts and %v", got, err, tc.wantErr)
			}
			// Diagnostics are fixed strings without payload content.
			for _, private := range []string{"hataori test", "1000000", "T0000000", "C0000000", "D0000000", "U0000000", "B0000000", "example.invalid"} {
				if strings.Contains(err.Error(), private) {
					t.Fatalf("diagnostic %q leaks %q", err, private)
				}
			}
		})
	}
}

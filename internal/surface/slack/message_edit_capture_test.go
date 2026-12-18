package slack

import (
	"encoding/json"
	"os"
	"testing"
)

// The recorded broadcast and own-bot edits, with their captured values
// repeated here so a decoder that drifts from the recordings fails instead of
// agreeing with itself.
const (
	// person 00026: a person's thread_broadcast whose nested message embeds
	// its root, written by the own bot.
	messageEditBroadcastCapture = "00026-envelope.json"
	messageEditBroadcastTS      = "1000000180.267269"
	messageEditBroadcastText    = "[hataori test] broadcast"
	messageEditBroadcastEventTS = "1000000180.005500"
	messageEditBroadcastRootTxt = "[hataori test] operator scenario root; use its thread"

	// person 00021: the own bot's root edited. The previous message's
	// thread_ts names itself; the current message has none.
	messageEditRootCapture = "00021-envelope.json"
	messageEditRootText    = "[hataori test] operator scenario root; use its thread"
	messageEditRootEventTS = "1000000167.005300"

	// bot 00026: the own bot's root edited in the bot run's workspace, where
	// the text really changed.
	messageEditBotCapture      = "00026-envelope.json"
	messageEditBotWorkspace    = "T0000000058"
	messageEditBotChannel      = "C0000000004"
	messageEditBotTS           = "1000000002.464549"
	messageEditBotText         = "[hataori test] edited root"
	messageEditBotPreviousText = "[hataori test] channel plain text"
	messageEditBotEventTS      = "1000000009.000800"
	messageEditBotUser         = "U0000000060"
)

// messageEditRunEnvelope returns a captured Events API event object from the
// given run and the payload's team_id.
func messageEditRunEnvelope(t *testing.T, run, name string) (workspace string, event []byte) {
	t.Helper()
	data, err := os.ReadFile(run + name)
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
		t.Fatalf("%s%s: not an event envelope: %v", run, name, err)
	}
	return rec.Body.Payload.TeamID, rec.Body.Payload.Event
}

type messageEditCaptureCase struct {
	name, run, file    string
	workspace, channel string
	want               messageEditObservation
}

// messageEditCaptureCases are the unchanged recordings; none is mutated.
func messageEditCaptureCases() []messageEditCaptureCase {
	return []messageEditCaptureCase{
		{
			name: "person 00026 broadcast edit", run: messageAddressPersonRun, file: messageEditBroadcastCapture,
			workspace: messageAddressWorkspace, channel: messageAddressCapturedChannel,
			want: messageEditObservation{
				Current: messageContentFacts{
					Address: messageAddressFacts{Workspace: messageAddressWorkspace, Channel: messageAddressCapturedChannel,
						ID: messageEditBroadcastTS, Root: messageAddressCapturedRoot(messageAddressWorkspace, messageAddressCapturedChannel),
						Kind: inboundEdit, ChannelType: "group"},
					Text: messageEditBroadcastText,
				},
				Author: messageAuthorFields{Subtype: authorPresent("thread_broadcast"), User: authorPresent(authorFieldsPerson)},
			},
		},
		{
			name: "person 00021 own-bot root edit", run: messageAddressPersonRun, file: messageEditRootCapture,
			workspace: messageAddressWorkspace, channel: messageAddressCapturedChannel,
			want: messageEditObservation{
				Current: messageContentFacts{
					Address: messageAddressFacts{Workspace: messageAddressWorkspace, Channel: messageAddressCapturedChannel,
						ID: messageAddressRootTS, Kind: inboundEdit, ChannelType: "group"},
					Text: messageEditRootText,
				},
				Author: messageObservationOwnBotAuthor(),
			},
		},
		{
			name: "bot 00026 own-bot root edit", run: messageAddressBotRun, file: messageEditBotCapture,
			workspace: messageEditBotWorkspace, channel: messageEditBotChannel,
			want: messageEditObservation{
				Current: messageContentFacts{
					Address: messageAddressFacts{Workspace: messageEditBotWorkspace, Channel: messageEditBotChannel,
						ID: messageEditBotTS, Kind: inboundEdit, ChannelType: "group"},
					Text: messageEditBotText,
				},
				Author: messageAuthorFields{
					User:            authorPresent(messageEditBotUser),
					BotID:           authorPresent(authorFieldsBotID),
					AppID:           authorPresent(authorFieldsAppID),
					BotProfile:      true,
					BotProfileID:    authorPresent(authorFieldsBotID),
					BotProfileAppID: authorPresent(authorFieldsAppID),
				},
			},
		},
	}
}

// messageEditCaptureEvent loads a case's event and checks that the
// recording's team_id is the workspace the case decodes with.
func messageEditCaptureEvent(t *testing.T, tc messageEditCaptureCase) []byte {
	t.Helper()
	workspace, event := messageEditRunEnvelope(t, tc.run, tc.file)
	if workspace != tc.workspace {
		t.Fatalf("capture workspace = %q; want %q", workspace, tc.workspace)
	}
	return event
}

func TestMessageEditWireCapturedEdits(t *testing.T) {
	for _, tc := range messageEditCaptureCases() {
		t.Run(tc.name, func(t *testing.T) {
			event := messageEditCaptureEvent(t, tc)
			for _, channel := range []string{"", tc.channel} {
				in := messageAddressWireInput{Workspace: tc.workspace, Channel: channel}
				if err := messageEditExpect(decodeMessageEditWire, in, event, tc.want); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// The recordings themselves tell the edited message apart from the event's
// own time, the embedded root and the previous message. Without that the
// negative controls below would prove nothing.
func TestMessageEditWireCapturedEditsDistinguishSources(t *testing.T) {
	type object struct {
		TS       *string `json:"ts"`
		ThreadTS *string `json:"thread_ts"`
		Text     string  `json:"text"`
		User     string  `json:"user"`
		BotID    *string `json:"bot_id"`
		Subtype  string  `json:"subtype"`
		Root     *object `json:"root"`
	}
	type event struct {
		TS       string `json:"ts"`
		Message  object `json:"message"`
		Previous object `json:"previous_message"`
	}
	load := func(t *testing.T, run, file string) event {
		t.Helper()
		_, data := messageEditRunEnvelope(t, run, file)
		var ev event
		if err := json.Unmarshal(data, &ev); err != nil {
			t.Fatal(err)
		}
		return ev
	}
	str := func(p *string) string {
		if p == nil {
			return "<absent>"
		}
		return *p
	}

	t.Run("person 00026", func(t *testing.T) {
		ev := load(t, messageAddressPersonRun, messageEditBroadcastCapture)
		m, r := ev.Message, ev.Message.Root
		if ev.TS != messageEditBroadcastEventTS || str(m.TS) != messageEditBroadcastTS || m.Subtype != "thread_broadcast" ||
			m.User != authorFieldsPerson || m.BotID != nil || m.Text != messageEditBroadcastText {
			t.Fatalf("broadcast changed: %+v", ev)
		}
		if r == nil || str(r.TS) != messageAddressRootTS || r.User != authorFieldsBotUser || str(r.BotID) != authorFieldsBotID ||
			r.Text != messageEditBroadcastRootTxt {
			t.Fatalf("embedded root changed: %+v", r)
		}
	})
	t.Run("person 00021", func(t *testing.T) {
		ev := load(t, messageAddressPersonRun, messageEditRootCapture)
		m, p := ev.Message, ev.Previous
		if ev.TS != messageEditRootEventTS || str(m.TS) != messageAddressRootTS || m.User != authorFieldsBotUser ||
			str(m.BotID) != authorFieldsBotID || m.Text != messageEditRootText {
			t.Fatalf("root edit changed: %+v", ev)
		}
		// The two thread_ts differ as raw fields although both name no thread.
		if m.ThreadTS != nil || str(p.ThreadTS) != messageAddressRootTS || str(p.TS) != messageAddressRootTS {
			t.Fatalf("thread_ts shapes changed: current %s, previous %s", str(m.ThreadTS), str(p.ThreadTS))
		}
	})
	t.Run("bot 00026", func(t *testing.T) {
		ev := load(t, messageAddressBotRun, messageEditBotCapture)
		m, p := ev.Message, ev.Previous
		if ev.TS != messageEditBotEventTS || str(m.TS) != messageEditBotTS || str(p.TS) != messageEditBotTS ||
			m.User != messageEditBotUser || str(m.BotID) != authorFieldsBotID {
			t.Fatalf("bot edit changed: %+v", ev)
		}
		if m.Text != messageEditBotText || p.Text != messageEditBotPreviousText {
			t.Fatalf("texts changed: current %q, previous %q", m.Text, p.Text)
		}
	})
}

// The captured-edit checks must reject decoders that take the author from the
// embedded root, compare previous and current thread_ts as raw strings, use
// the event's own time, or take text from the previous message or the root.
// Each broken decoder wraps the production one and must fail every named case.
func TestMessageEditWireCapturedEditsNegativeControls(t *testing.T) {
	type nestedObjects struct {
		TS      string `json:"ts"`
		Message struct {
			ThreadTS *string         `json:"thread_ts"`
			Root     json.RawMessage `json:"root"`
		} `json:"message"`
		Previous struct {
			ThreadTS *string `json:"thread_ts"`
			Text     string  `json:"text"`
		} `json:"previous_message"`
	}
	parse := func(data []byte) (nestedObjects, bool) {
		var ev nestedObjects
		return ev, json.Unmarshal(data, &ev) == nil
	}
	type control struct {
		mustFail []string
		dec      messageEditDecoder
	}
	controls := map[string]control{
		"author from embedded root": {[]string{"person 00026 broadcast edit"}, func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			if ev, ok := parse(data); err == nil && ok && len(ev.Message.Root) > 0 {
				if author, aerr := decodeMessageAuthorFields(ev.Message.Root); aerr == nil {
					got.Author = author
				}
			}
			return got, err
		}},
		"previous and current thread_ts equal raw strings": {[]string{"person 00021 own-bot root edit"}, func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			ev, ok := parse(data)
			if !ok {
				return messageEditObservation{}, errMessageEditMalformed
			}
			cur, prev := ev.Message.ThreadTS, ev.Previous.ThreadTS
			if (cur == nil) != (prev == nil) || (cur != nil && *cur != *prev) {
				return messageEditObservation{}, errMessageAddressIdentity
			}
			return decodeMessageEditWire(in, data)
		}},
		"identity from event ts": {[]string{"person 00026 broadcast edit", "person 00021 own-bot root edit", "bot 00026 own-bot root edit"}, func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			if ev, ok := parse(data); err == nil && ok {
				got.Current.Address.ID = ev.TS
			}
			return got, err
		}},
		"text from previous_message": {[]string{"bot 00026 own-bot root edit"}, func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			if ev, ok := parse(data); err == nil && ok {
				got.Current.Text = decodeInboundText(ev.Previous.Text)
			}
			return got, err
		}},
		"text from embedded root": {[]string{"person 00026 broadcast edit"}, func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			var root struct {
				Text string `json:"text"`
			}
			if ev, ok := parse(data); err == nil && ok && len(ev.Message.Root) > 0 && json.Unmarshal(ev.Message.Root, &root) == nil {
				got.Current.Text = decodeInboundText(root.Text)
			}
			return got, err
		}},
	}
	cases := map[string]messageEditCaptureCase{}
	for _, tc := range messageEditCaptureCases() {
		cases[tc.name] = tc
	}
	for name, c := range controls {
		t.Run(name, func(t *testing.T) {
			for _, caseName := range c.mustFail {
				tc, found := cases[caseName]
				if !found {
					t.Fatalf("no check named %q", caseName)
				}
				event := messageEditCaptureEvent(t, tc)
				in := messageAddressWireInput{Workspace: tc.workspace}
				if messageEditExpect(decodeMessageEditWire, in, event, tc.want) != nil {
					t.Fatalf("control: production decoder fails %q", caseName)
				}
				if messageEditExpect(c.dec, in, event, tc.want) == nil {
					t.Fatalf("check %q accepts this broken decoder", caseName)
				}
			}
		})
	}
}

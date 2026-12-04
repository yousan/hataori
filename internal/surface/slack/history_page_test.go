package slack

import (
	"reflect"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// These are already-normalized domain messages, not fabricated API captures.
func historyInput(conv surface.Conversation, stamp string) surface.Inbound {
	return surface.Inbound{
		Ref: surface.MessageRef{Conv: conv, ID: stamp}, Cursor: stamp,
		Author: surface.Author{Kind: surface.Webhook, ID: "author", Name: "Name"},
		Text:   "<literal> & text", Files: []surface.File{{Name: "file", URL: "untrusted"}},
		ReplyTo: &surface.MessageRef{Conv: conv, ID: "parent"},
		Direct:  true, Service: true, Call: true, RejectedCall: true, OthersOnly: true,
		OwnMentions: []surface.Span{{Start: 0, End: 3}}, Time: time.Unix(123, 456),
	}
}

func TestReduceHistoryPages(t *testing.T) {
	conv := surface.Conversation{Channel: "channel", Thread: "thread"}
	a := historyInput(conv, "99999999999999999999.000001")
	b := historyInput(conv, "99999999999999999999.000002")
	c := historyInput(conv, "99999999999999999999.000002000000000000000001")
	d := historyInput(conv, "100000000000000000000.0")
	pages := [][]surface.Inbound{{d, c, b}, nil, {b, a}, {d, a, c}}
	original := [][]surface.Inbound{{d, c, b}, nil, {b, a}, {d, a, c}}
	for _, tc := range []struct {
		name, cursor string
		want         []surface.Inbound
	}{
		{"all", "", []surface.Inbound{a, b, c, d}},
		{"equal excluded", a.Cursor, []surface.Inbound{b, c, d}},
		{"equivalent cursor", "099999999999999999999.0000010", []surface.Inbound{b, c, d}},
		{"subnanosecond", b.Cursor, []surface.Inbound{c, d}},
		{"last excluded", d.Cursor, nil},
		{"after last", "100000000000000000001.0", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := reduceHistoryPages(conv, tc.cursor, pages)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("reduction = %+v, %v; want %+v", got, err, tc.want)
			}
			if !reflect.DeepEqual(pages, original) {
				t.Fatal("input pages reordered or changed")
			}
		})
	}
	for _, pages := range [][][]surface.Inbound{nil, {}, {nil, {}}} {
		got, err := reduceHistoryPages(conv, "1.0", pages)
		if err != nil || len(got) != 0 {
			t.Fatalf("empty pages = %v, %v", got, err)
		}
	}
}

func TestReduceHistoryPrecision(t *testing.T) {
	conv := surface.Conversation{Channel: "channel"}
	stamps := []string{"9.9", "10.000001", "10.000002", "10.001", "10.01", "10.1", "10.10000000000000000001", "10.11", "10.2"}
	var want, reversed []surface.Inbound
	for _, stamp := range stamps {
		want = append(want, historyInput(conv, stamp))
	}
	for i := len(want) - 1; i >= 0; i-- {
		reversed = append(reversed, want[i])
	}
	got, err := reduceHistoryPages(conv, "0.0", [][]surface.Inbound{reversed})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("precision/order = %+v, %v; want %+v", got, err, want)
	}
}

func TestReduceHistoryRefusesInvalidInput(t *testing.T) {
	conv := surface.Conversation{Channel: "channel", Thread: "thread"}
	valid := historyInput(conv, "2.0")
	for _, invalid := range []string{"bad", "1", ".1", "1.", "1.2.3", "-1.0", "+1.0", "1e2.0", "NaN", "Inf", " 1.0", "1.0\n", "１.0", "1.\x00"} {
		got, err := reduceHistoryPages(conv, invalid, nil)
		if err == nil || got != nil {
			t.Fatalf("invalid cursor %q accepted: %v, %v", invalid, got, err)
		}
		bad := valid
		bad.Cursor = invalid
		got, err = reduceHistoryPages(conv, "3.0", [][]surface.Inbound{{valid, bad}})
		if err == nil || got != nil {
			t.Fatalf("invalid message cursor %q accepted: %v, %v", invalid, got, err)
		}
	}
	for _, change := range []func(*surface.Inbound){
		func(m *surface.Inbound) { m.Cursor = "" },
		func(m *surface.Inbound) { m.Ref.Conv.Channel = "other" },
		func(m *surface.Inbound) { m.Ref.Conv.Thread = "other" },
		func(m *surface.Inbound) { m.Ref.ID = "" },
		func(m *surface.Inbound) { m.Text = "conflict" },
		func(m *surface.Inbound) { m.Author.ID = "other" },
		func(m *surface.Inbound) { m.Cursor = "02.00" },
	} {
		bad := valid
		change(&bad)
		got, err := reduceHistoryPages(conv, "3.0", [][]surface.Inbound{{valid}, {bad}})
		if err == nil || got != nil {
			t.Fatalf("invalid/conflicting message accepted: %v, %v", got, err)
		}
	}
	got, err := reduceHistoryPages(surface.Conversation{}, "", nil)
	if err == nil || got != nil {
		t.Fatalf("missing conversation accepted: %v, %v", got, err)
	}
}

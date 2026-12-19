package slack

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These tests supply normalized policy facts, not invented Slack API output.
func TestReadHistoryOverlappingPages(t *testing.T) {
	for _, conv := range []surface.Conversation{{Channel: "channel"}, {Channel: "channel", Thread: "root"}, {Channel: "direct"}} {
		a := historyInput(conv, "10.000000000000000001")
		b := historyInput(conv, "10.000000000000000002")
		c := historyInput(conv, "10.000000000000000003")
		calls := 0
		got, err := readHistory(context.Background(), conv, a.Cursor, 2, 5, func(_ context.Context, req historyReadRequest) (historyReadPage, error) {
			want := historyReadRequest{Conv: conv, After: a.Cursor, Limit: 5}
			if calls == 1 {
				want.Continuation, want.Limit = "opaque next", 3
			}
			if req != want {
				t.Fatalf("request = %+v; want %+v", req, want)
			}
			calls++
			if calls == 1 {
				return historyReadPage{Messages: []surface.Inbound{c, b}, Next: "opaque next"}, nil
			}
			return historyReadPage{Messages: []surface.Inbound{b, a, c}}, nil
		})
		if err != nil || !got.Complete || !reflect.DeepEqual(got.Messages, []surface.Inbound{b, c}) || calls != 2 {
			t.Fatalf("history = %+v, %v; calls = %d", got, err, calls)
		}
	}
}

func TestReadHistoryBoundsAndContinuation(t *testing.T) {
	conv := surface.Conversation{Channel: "channel"}
	for _, tc := range []struct {
		name         string
		pages, limit int
		page         historyReadPage
		wantCalls    int
	}{
		{"page bound", 2, 10, historyReadPage{Next: "next"}, 2},
		{"message bound counts old duplicates", 10, 2, historyReadPage{Messages: []surface.Inbound{historyInput(conv, "1.0"), historyInput(conv, "1.0")}, Next: "next"}, 1},
		{"oversized terminal page", 10, 1, historyReadPage{Messages: []surface.Inbound{historyInput(conv, "3.0"), historyInput(conv, "4.0")}}, 1},
		{"repeated continuation", 10, 10, historyReadPage{Next: "repeat"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			got, err := readHistory(context.Background(), conv, "2.0", tc.pages, tc.limit, func(_ context.Context, req historyReadRequest) (historyReadPage, error) {
				calls++
				if calls > tc.wantCalls {
					t.Fatal("read exceeded expected bound")
				}
				page := tc.page
				if tc.name == "page bound" {
					page.Next += req.Continuation
				}
				return page, nil
			})
			if err == nil || got.Complete || got.Messages != nil || calls != tc.wantCalls {
				t.Fatalf("history = %+v, %v; calls = %d", got, err, calls)
			}
		})
	}
}

func TestReadHistoryRejectsWrongConversationAndConflicts(t *testing.T) {
	conv := surface.Conversation{Channel: "channel", Thread: "root"}
	valid := historyInput(conv, "1.0")
	for _, change := range []func(*surface.Inbound){
		func(m *surface.Inbound) { m.Ref.Conv.Channel = "other" },
		func(m *surface.Inbound) { m.Ref.Conv.Thread = "other" },
		func(m *surface.Inbound) { m.Text = "conflict" },
		func(m *surface.Inbound) { m.Cursor = "invalid" },
		func(m *surface.Inbound) { m.Ref.ID = "" },
	} {
		bad := valid
		change(&bad)
		calls := 0
		got, err := readHistory(context.Background(), conv, "2.0", 2, 2, func(context.Context, historyReadRequest) (historyReadPage, error) {
			calls++
			if calls == 1 {
				return historyReadPage{Messages: []surface.Inbound{valid}, Next: "next"}, nil
			}
			return historyReadPage{Messages: []surface.Inbound{bad}}, nil
		})
		if err == nil || got.Complete || got.Messages != nil {
			t.Fatalf("invalid/conflicting history = %+v, %v", got, err)
		}
	}
}

func TestReadHistoryConversationGuard(t *testing.T) {
	conv := surface.Conversation{Channel: "channel", Thread: "root"}
	for _, other := range []surface.Conversation{{Channel: "other", Thread: "root"}, {Channel: "channel", Thread: "other"}} {
		for _, stamp := range []string{"1.0", "3.0"} {
			got, err := readHistory(context.Background(), conv, "2.0", 1, 1, func(context.Context, historyReadRequest) (historyReadPage, error) {
				return historyReadPage{Messages: []surface.Inbound{historyInput(other, stamp)}}, nil
			})
			if err == nil || got.Complete || got.Messages != nil {
				t.Fatalf("foreign conversation accepted: %+v, %v", got, err)
			}
		}
	}
}

func TestReadHistorySnapshotsReaderBuffers(t *testing.T) {
	conv := surface.Conversation{Channel: "channel"}
	a, b := historyInput(conv, "1.0"), historyInput(conv, "2.0")
	buffer := []surface.Inbound{a}
	calls := 0
	got, err := readHistory(context.Background(), conv, "", 2, 2, func(context.Context, historyReadRequest) (historyReadPage, error) {
		calls++
		if calls == 1 {
			return historyReadPage{Messages: buffer, Next: "next"}, nil
		}
		buffer[0] = b
		return historyReadPage{Messages: buffer}, nil
	})
	if err != nil || !got.Complete || !reflect.DeepEqual(got.Messages, []surface.Inbound{a, b}) {
		t.Fatalf("buffer reuse lost history: %+v, %v", got, err)
	}
	for _, mutate := range []func(*surface.Inbound){
		func(m *surface.Inbound) { m.Files[0].Name = "changed" },
		func(m *surface.Inbound) { m.OwnMentions[0].End = 99 },
		func(m *surface.Inbound) { m.ReplyTo.ID = "changed" },
	} {
		buffer := []surface.Inbound{historyInput(conv, "1.0")}
		calls := 0
		got, err := readHistory(context.Background(), conv, "", 2, 2, func(context.Context, historyReadRequest) (historyReadPage, error) {
			calls++
			if calls == 1 {
				return historyReadPage{Messages: buffer, Next: "next"}, nil
			}
			mutate(&buffer[0])
			return historyReadPage{Messages: buffer}, nil
		})
		if err == nil || got.Complete || got.Messages != nil {
			t.Fatalf("buffer reuse hid conflicting copy: %+v, %v", got, err)
		}
	}
}

func TestReadHistoryCancellationAndReaderError(t *testing.T) {
	conv := surface.Conversation{Channel: "channel"}
	for _, when := range []string{"before", "during", "between", "error"} {
		t.Run(when, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if when == "before" {
				cancel()
			}
			calls := 0
			wantErr := error(context.Canceled)
			if when == "error" {
				wantErr = surface.ErrGone
			}
			got, err := readHistory(ctx, conv, "", 3, 3, func(gotCtx context.Context, _ historyReadRequest) (historyReadPage, error) {
				calls++
				if calls > 1 || gotCtx != ctx {
					t.Fatal("reader retried or lost context")
				}
				page := historyReadPage{Messages: []surface.Inbound{historyInput(conv, "1.0")}}
				if when == "error" {
					return page, wantErr
				}
				cancel()
				if when == "between" {
					page.Next = "next"
				}
				return page, nil
			})
			if !errors.Is(err, wantErr) || got.Complete || got.Messages != nil || (when == "before" && calls != 0) {
				t.Fatalf("history = %+v, %v; calls = %d", got, err, calls)
			}
		})
	}
}

// A context probe snapshots its error; cancellation can happen immediately
// after that snapshot. Model this interleaving without timing or sleeps.
type historyCancelAfterProbe struct {
	context.Context
	afterProbe func()
}

func (c *historyCancelAfterProbe) Err() error {
	err := c.Context.Err()
	if c.afterProbe != nil {
		f := c.afterProbe
		c.afterProbe = nil
		f()
	}
	return err
}

func TestReadHistoryCancellationBeforeCompletion(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &historyCancelAfterProbe{Context: parent}
	conv := surface.Conversation{Channel: "channel"}
	got, err := readHistory(ctx, conv, "", 1, 1, func(context.Context, historyReadRequest) (historyReadPage, error) {
		ctx.afterProbe = cancel
		return historyReadPage{Messages: []surface.Inbound{historyInput(conv, "1.0")}}, nil
	})
	if !errors.Is(err, context.Canceled) || got.Complete || got.Messages != nil {
		t.Fatalf("cancellation before completion = %+v, %v", got, err)
	}
}

func TestReadHistoryValidationAndEmptyCompletion(t *testing.T) {
	conv := surface.Conversation{Channel: "channel"}
	for _, tc := range []struct {
		conv            surface.Conversation
		after           string
		pages, messages int
	}{
		{surface.Conversation{}, "", 1, 1}, {conv, "bad", 1, 1},
		{conv, "", 0, 1}, {conv, "", 1, 0}, {conv, "", -1, 1}, {conv, "", 1, -1},
	} {
		got, err := readHistory(context.Background(), tc.conv, tc.after, tc.pages, tc.messages, func(context.Context, historyReadRequest) (historyReadPage, error) {
			t.Fatal("invalid request reached reader")
			return historyReadPage{}, nil
		})
		if err == nil || got.Complete || got.Messages != nil {
			t.Fatalf("invalid request = %+v, %v", got, err)
		}
	}
	if _, err := readHistory(context.Background(), conv, "", 1, 1, nil); err == nil {
		t.Fatal("nil reader accepted")
	}
	got, err := readHistory(context.Background(), conv, "", 1, 1, func(context.Context, historyReadRequest) (historyReadPage, error) {
		return historyReadPage{}, nil
	})
	if err != nil || !got.Complete || len(got.Messages) != 0 {
		t.Fatalf("empty completion = %+v, %v", got, err)
	}
}

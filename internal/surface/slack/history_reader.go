package slack

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/yousan/hataori/internal/surface"
)

type historyReadRequest struct {
	Conv         surface.Conversation
	After        string
	Continuation string
	Limit        int // remaining total message budget, including overlaps
}

// historyReadPage contains normalized facts, not a service payload. An empty
// Next explicitly confirms exhaustion for the requested conversation and After;
// an uncertain or inaccessible read must return an error instead.
type historyReadPage struct {
	Messages []surface.Inbound
	Next     string
}

// historyPageReader must honor ctx and Limit. Continuations are opaque and
// scoped to the unchanged Conv/After request; no timestamp is inferred from one.
// A reader may reuse its page buffers on the next call; readHistory snapshots
// the returned messages before calling it again.
type historyPageReader func(context.Context, historyReadRequest) (historyReadPage, error)

type historyReadResult struct {
	Messages []surface.Inbound
	Complete bool
}

// readHistory acquires a bounded page chain before returning any messages.
// Message bounds count every supplied entry, including overlaps and entries
// before After. Any failure discards the partial read with Complete false, so
// callers cannot mistake it for a complete empty history or advance a cursor.
// It owns no durable state and does not retry a failed reader.
func readHistory(ctx context.Context, conv surface.Conversation, after string, maxPages, maxMessages int, read historyPageReader) (historyReadResult, error) {
	if maxPages <= 0 || maxMessages <= 0 || read == nil {
		return historyReadResult{}, errors.New("slack: history requires positive bounds and a reader")
	}
	if _, err := reduceHistoryPages(conv, after, nil); err != nil {
		return historyReadResult{}, err
	}
	var pages [][]surface.Inbound
	seen := make(map[string]bool)
	next, remaining := "", maxMessages
	for pageNumber := 0; pageNumber < maxPages && remaining > 0; pageNumber++ {
		if err := ctx.Err(); err != nil {
			return historyReadResult{}, err
		}
		page, err := read(ctx, historyReadRequest{conv, after, next, remaining})
		if err != nil {
			return historyReadResult{}, fmt.Errorf("slack: read history: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return historyReadResult{}, err
		}
		if len(page.Messages) > remaining {
			return historyReadResult{}, errors.New("slack: history reader exceeded message bound")
		}
		if _, err := reduceHistoryPages(conv, after, [][]surface.Inbound{page.Messages}); err != nil {
			return historyReadResult{}, err
		}
		messages := slices.Clone(page.Messages)
		for i := range messages {
			messages[i].Files = slices.Clone(messages[i].Files)
			messages[i].OwnMentions = slices.Clone(messages[i].OwnMentions)
			if messages[i].ReplyTo != nil {
				ref := *messages[i].ReplyTo
				messages[i].ReplyTo = &ref
			}
		}
		pages = append(pages, messages)
		remaining -= len(page.Messages)
		if page.Next == "" {
			messages, err := reduceHistoryPages(conv, after, pages)
			if err != nil {
				return historyReadResult{}, err
			}
			if err := ctx.Err(); err != nil {
				return historyReadResult{}, err
			}
			return historyReadResult{Messages: messages, Complete: true}, nil
		}
		if seen[page.Next] {
			return historyReadResult{}, errors.New("slack: repeated history continuation")
		}
		seen[page.Next] = true
		next = page.Next
	}
	return historyReadResult{}, errors.New("slack: history bounds exhausted before completion")
}

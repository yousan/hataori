package slack

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/surface"
)

// historyMessageProjector turns one raw message of a history page into a
// normalized message for conv. Returning include false omits the message,
// which is not an error. It receives the message's own buffer and the pending
// request's conversation unchanged. Author admission and any other policy
// belong to the projector, not to projectHistoryPage.
type historyMessageProjector func(conv surface.Conversation, message json.RawMessage) (msg surface.Inbound, include bool, err error)

// projectHistoryPage turns one conversations.history or conversations.replies
// response body for req into a normalized page. The decoded page may hold at
// most maxRaw raw messages, checked before any message is projected, so
// omitting messages cannot hide an oversized response. Messages are projected
// in service order and every included message must belong to req.Conv.
//
// Next is the page's opaque cursor, unchanged: a page whose messages were all
// omitted still continues, and filtering never reports exhaustion. maxRaw
// bounds this page only; since readHistory counts included messages, no bound
// on raw messages across pages follows. Nothing is persisted. Any failure
// returns an empty page, never a partial one.
func projectHistoryPage(req historyReadRequest, body []byte, maxRaw int, project historyMessageProjector) (historyReadPage, error) {
	if req.Conv.Channel == "" || maxRaw <= 0 || project == nil {
		return historyReadPage{}, errors.New("slack: history projection requires a conversation, a positive raw bound and a projector")
	}
	wire, err := decodeHistoryPageWire(body)
	if err != nil {
		return historyReadPage{}, err
	}
	if len(wire.Messages) > maxRaw {
		return historyReadPage{}, fmt.Errorf("slack: history page has %d messages, over the bound of %d", len(wire.Messages), maxRaw)
	}
	page := historyReadPage{Next: wire.Next}
	for i, message := range wire.Messages {
		// decodeHistoryPageWire gives every message its own buffer.
		msg, include, err := project(req.Conv, message)
		if err != nil {
			return historyReadPage{}, fmt.Errorf("slack: history page message %d: %w", i, err)
		}
		if !include {
			continue
		}
		if msg.Ref.Conv != req.Conv {
			return historyReadPage{}, fmt.Errorf("slack: history page message %d projected outside the requested conversation", i)
		}
		page.Messages = append(page.Messages, msg)
	}
	return page, nil
}

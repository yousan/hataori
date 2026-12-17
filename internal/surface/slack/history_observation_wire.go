package slack

import (
	"errors"
	"fmt"
)

// historyObservationPage is one conversations.history or
// conversations.replies page observed record by record. Each observation
// binds a record's content, address and author fields from that record's own
// object, in service order; Next is the page's exact opaque cursor, empty only
// when the service reported the final page.
//
// It is evidence only. It holds no surface.Inbound, no person, bot, webhook or
// own-app verdict, no permission and no delivery status, and it is not a
// reconciliation of the conversation: records are not filtered, deduplicated
// or matched to a requested thread, so a replies page still carries its parent
// as the channel message the address decoder observes it to be.
type historyObservationPage struct {
	Observations []messageObservation
	Next         string
}

// These diagnostics are fixed strings: they never carry message text, IDs,
// timestamps or other payload content.
var (
	errHistoryObservationInput = errors.New("slack: history observation needs a trusted workspace, the requested channel and a positive raw bound")
	errHistoryObservationBound = errors.New("slack: history page has more raw messages than the bound")
	errHistoryObservationPage  = errors.New("slack: history response is not a valid page")
)

// observeHistoryPageWire decodes one history or replies response body into
// observations. in names the trusted workspace and the channel the request
// read: history records carry no channel of their own, and one that does must
// agree. maxRaw bounds the page's raw records and is checked before any record
// is observed, so a refused or oversized record set cannot be partly read.
//
// Every record goes through observeMessageWire on its own buffer, so no author
// is taken from the thread parent, a neighboring record, an embedded root or
// an earlier page, and text is decoded exactly once. A record that is
// malformed, conflicting or of an unsupported shape (an edit, delete, bot or
// service message) refuses the whole page: any error returns an empty page,
// never the records observed before it. A failed call or malformed framing is
// reported as one fixed diagnostic, since the framing decoder's own may quote
// the response. The result shares no memory with body.
func observeHistoryPageWire(in messageAddressWireInput, body []byte, maxRaw int) (historyObservationPage, error) {
	if in.Workspace == "" || in.Channel == "" || maxRaw <= 0 {
		return historyObservationPage{}, errHistoryObservationInput
	}
	wire, err := decodeHistoryPageWire(body)
	if err != nil {
		return historyObservationPage{}, errHistoryObservationPage
	}
	if len(wire.Messages) > maxRaw {
		return historyObservationPage{}, errHistoryObservationBound
	}
	page := historyObservationPage{Next: wire.Next, Observations: make([]messageObservation, 0, len(wire.Messages))}
	for i, record := range wire.Messages {
		// decodeHistoryPageWire gives every record its own buffer.
		observed, err := observeMessageWire(in, record)
		if err != nil {
			return historyObservationPage{}, fmt.Errorf("slack: history page message %d: %w", i, err)
		}
		if len(observed) != 1 {
			return historyObservationPage{}, fmt.Errorf("slack: history page message %d: no single observation", i)
		}
		page.Observations = append(page.Observations, observed[0])
	}
	return page, nil
}

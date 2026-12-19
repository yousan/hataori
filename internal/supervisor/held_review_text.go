package supervisor

import (
	"strconv"

	"github.com/yousan/hataori/internal/approvaltext"
)

const errHeldReviewText = refusal("the held-content review text cannot be composed")

// heldReviewRender is the caller's literal renderer, such as a surface's
// Verbatim: it returns text that shows s as its own characters and lines, with
// nothing in s read as markup or able to end the block. It is called once for
// the path and once for the content, never for the composed text. An error or
// an empty result refuses the whole presentation.
type heldReviewRender func(s string) (string, error)

// heldReviewText is the complete presentation of one bound review document and
// the unchanged identity of its request. It is presentation data only: it is
// not a display attestation (heldReleaseDisplay.CompleteLiteral), approval or
// release authority, and composing it posts, stores, or creates nothing. The
// caller still splits it for a surface, places choices under its last part,
// proves complete literal display and admits a press separately.
type heldReviewText struct {
	request heldContentRequest
	text    string
}

func (t heldReviewText) identity() heldContentRequest { return t.request }
func (t heldReviewText) presentation() string         { return t.text }

// composeHeldReviewText validates the document's complete path and content with
// the approval-text rules and renders each separately. Neither is shortened,
// escaped or read by the composer itself; the byte count and SHA-256 hash let a
// reader tell an empty file and the exact bytes. Any refusal returns no text.
func composeHeldReviewText(doc heldReviewDocument, render heldReviewRender) (heldReviewText, error) {
	request, content := doc.identity(), doc.literalContent()
	if render == nil || !request.valid() || versionOf(content) != request.DisplayedHash ||
		approvaltext.Validate(request.Path) != nil || approvaltext.Validate(content) != nil {
		return heldReviewText{}, errHeldReviewText
	}
	path, err := render(request.Path)
	if err != nil || path == "" {
		return heldReviewText{}, errHeldReviewText
	}
	body, err := render(content)
	if err != nil || body == "" {
		return heldReviewText{}, errHeldReviewText
	}
	text := "Release of a held file is requested. Path:\n" + path +
		"\nIts complete content, " + strconv.Itoa(len(content)) + " bytes, SHA-256 " + request.DisplayedHash + ":\n" + body
	return heldReviewText{request: request, text: text}, nil
}

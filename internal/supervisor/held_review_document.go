package supervisor

import "unicode/utf8"

const heldReviewContentMax = 32 * 1024

const errHeldReviewDocument = refusal("the exact held-content review document cannot be prepared")

// heldReviewContent is a caller-verified observation of the current bytes for
// an authenticated scope/path. Existing empty files differ from absent files;
// absence is unsupported for content-release review. This is not a file reader.
type heldReviewContent struct {
	Scope   string
	Path    string
	Exists  bool
	Content []byte
}

// heldReviewDocument is an immutable value: the complete literal content owns
// its bytes as a string, and the request carries the exact scope, path, request
// ID, revision and content hash. It contains no rendered or escaped markup.
//
// Downstream must display the complete path and content literally, bind the
// displayed identity to the response, authenticate and currently authorize the
// person, and serialize fresh observation/consumption with eventual release.
// Construction proves neither display, approval, current-request freshness nor
// authorization. It changes no request history, file, outbox or mark.
type heldReviewDocument struct {
	request heldContentRequest
	content string
}

func (d heldReviewDocument) identity() heldContentRequest { return d.request }
func (d heldReviewDocument) literalContent() string       { return d.content }

func buildHeldReviewDocument(request heldContentRequest, observed heldReviewContent) (heldReviewDocument, error) {
	if !request.valid() || !utf8.ValidString(request.ID) || !utf8.ValidString(request.Scope) ||
		observed.Scope != request.Scope || observed.Path != request.Path || !observed.Exists ||
		len(observed.Content) > heldReviewContentMax || !utf8.Valid(observed.Content) {
		return heldReviewDocument{}, errHeldReviewDocument
	}
	// Copy before hashing so the document and its hash describe the same bytes.
	content := string(observed.Content)
	if versionOf(content) != request.DisplayedHash {
		return heldReviewDocument{}, errHeldReviewDocument
	}
	return heldReviewDocument{request: request, content: content}, nil
}

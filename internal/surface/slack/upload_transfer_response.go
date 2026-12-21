package slack

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
)

var errUploadTransferResponseUnconfirmed = errors.New("slack: upload transfer response is unconfirmed")

// uploadTransferResponseInput contains one external byte-upload response and
// explicit, application-owned transport facts. TransportSucceeded means the
// transport finished successfully; ReadComplete means the entire response body
// was read. Neither is inferred from an HTTP status or body. Err includes any
// transport, cancellation or read failure, even after a response was received.
type uploadTransferResponseInput struct {
	Status             int
	Body               []byte
	TransportSucceeded bool
	ReadComplete       bool
	Err                error
}

// Format keeps response text and provider/transport errors out of diagnostics.
func (uploadTransferResponseInput) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "slack upload transfer response input (redacted)")
}

// uploadTransferResponseFacts confirms only the response to the byte transfer.
// It supplies no byte count, allocation identity or final delivery confirmation.
type uploadTransferResponseFacts struct {
	ResponseConfirmed bool
}

// decodeUploadTransferResponse recognizes only the exact HTTP 200 body in
// bot-2026-11-28/00157-upload-bytes.json. The scrubbed "OK - 26" is an opaque
// recorded shape, not evidence of a numeric receipt protocol. Other responses
// remain unconfirmed until supported by real captures. This pure classifier
// neither retries nor retains inputs. It does not replace uploadWireTransfer's
// exact local byte-count and successful Close checks, or final file completion.
func decodeUploadTransferResponse(in uploadTransferResponseInput) (uploadTransferResponseFacts, error) {
	if !in.TransportSucceeded || !in.ReadComplete || in.Err != nil {
		return uploadTransferResponseFacts{}, errUploadTransferResponseUnconfirmed
	}
	if in.Status != http.StatusOK || !bytes.Equal(in.Body, []byte("OK - 26")) {
		return uploadTransferResponseFacts{}, errUploadTransferResponseUnconfirmed
	}
	return uploadTransferResponseFacts{ResponseConfirmed: true}, nil
}

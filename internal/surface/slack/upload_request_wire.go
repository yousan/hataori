package slack

import (
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// errUploadRequestInput is the only error of the upload request encoders. It
// is fixed text: it never carries a path, title, file bytes or upload handle.
var errUploadRequestInput = errors.New("slack: invalid upload request input")

// uploadRequestMaxLength is the largest byte length the allocation request
// encodes: beyond 2^53-1 a JSON reader that parses numbers as float64 could
// no longer read the length exactly.
const uploadRequestMaxLength int64 = 1<<53 - 1

// uploadAllocationRequestWire is the argument object of one
// files.getUploadURLExternal call. Length stays an integer on the wire.
type uploadAllocationRequestWire struct {
	Filename string `json:"filename"`
	Length   int64  `json:"length"`
}

// uploadCompletionRequestWire is the argument object of one
// files.completeUploadExternal call for exactly one allocated file.
type uploadCompletionRequestWire struct {
	ChannelID string                     `json:"channel_id"`
	ThreadTS  string                     `json:"thread_ts,omitempty"`
	Files     []uploadCompletionFileWire `json:"files"`
}

type uploadCompletionFileWire struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// encodeUploadAllocationRequest returns the arguments of one
// files.getUploadURLExternal call as a JSON object: the explicitly supplied
// display filename and the exact byte length. It opens no source and derives
// nothing from a path; the filename is sent as given. A filename that is empty
// or not valid UTF-8, or a length that is negative or above
// uploadRequestMaxLength, is refused and no request is produced.
//
// Encoding is not allocation: preflight limits still apply before the call,
// and only a decoded, confirmed allocation may proceed to transfer. Framing the
// object for transport is the caller's.
func encodeUploadAllocationRequest(filename string, length int64) ([]byte, error) {
	if filename == "" || !utf8.ValidString(filename) || length < 0 || length > uploadRequestMaxLength {
		return nil, errUploadRequestInput
	}
	return marshalUploadRequest(uploadAllocationRequestWire{Filename: filename, Length: length})
}

// encodeUploadCompletionRequest returns the arguments of one
// files.completeUploadExternal call as a JSON object: target.Channel as
// channel_id, target.Thread verbatim as thread_ts when it is not empty, and a
// files list holding exactly the one supplied allocated file ID and title. It
// takes no upload handle, so a bearer URL cannot reach the request. A missing
// channel, file ID or title, or any value that is not valid UTF-8, is refused
// and no request is produced.
//
// The request confirms nothing: the transfer's confirmation must precede the
// call, and delivery is established only from its decoded response.
func encodeUploadCompletionRequest(target surface.Conversation, fileID, title string) ([]byte, error) {
	for _, v := range []string{target.Channel, fileID, title} {
		if v == "" || !utf8.ValidString(v) {
			return nil, errUploadRequestInput
		}
	}
	if !utf8.ValidString(target.Thread) {
		return nil, errUploadRequestInput
	}
	return marshalUploadRequest(uploadCompletionRequestWire{
		ChannelID: target.Channel,
		ThreadTS:  target.Thread,
		Files:     []uploadCompletionFileWire{{ID: fileID, Title: title}},
	})
}

// marshalUploadRequest encodes v with a fixed error: json's own error text
// could quote the input.
func marshalUploadRequest(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, errUploadRequestInput
	}
	return b, nil
}

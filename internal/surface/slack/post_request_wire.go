package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// These errors are fixed text: they never carry the target, the content or
// the delivery key of the refused request.
var (
	errPostRequestTarget   = errors.New("slack: post request requires a channel and a valid conversation identity")
	errPostRequestContent  = errors.New("slack: post request content is not one bounded markdown part")
	errPostRequestMetadata = errors.New("slack: post request metadata is not one delivery envelope")
)

// postRequestWire is the whole chat.postMessage body this package sends for
// one text part. Its fields are fixed: no caller-supplied field or credential
// can reach the body. Link and media previews are always suppressed, as in
// every recorded post.
type postRequestWire struct {
	Channel     string              `json:"channel"`
	ThreadTS    string              `json:"thread_ts,omitempty"`
	Text        string              `json:"text"`
	Blocks      []postMarkdownBlock `json:"blocks"`
	Metadata    json.RawMessage     `json:"metadata"`
	UnfurlLinks bool                `json:"unfurl_links"`
	UnfurlMedia bool                `json:"unfurl_media"`
}

// encodePostRequest serializes one postContent, as buildPostContent produced
// it, into one chat.postMessage request body. The channel and an optional
// thread are copied as exact strings; a channel post carries no thread_ts.
//
// It refuses, with no body, an empty channel, invalid UTF-8, content that is
// not exactly one non-empty markdown block and notification text within the
// formatter's limits, and metadata that is not byte for byte the envelope
// encodeDeliveryMetadata produces for a valid key. It never splits: content
// that needs more than one message is refused, and splitting and ordered
// delivery stay with the caller. Sending the body, authenticating it and
// decoding the acknowledgement are not done here.
func encodePostRequest(content postContent) ([]byte, error) {
	if content.Channel == "" || !utf8.ValidString(content.Channel) || !utf8.ValidString(content.ThreadTS) {
		return nil, errPostRequestTarget
	}
	if !boundedPostText(content.Text, notificationCharacterLimit) ||
		len(content.Blocks) != 1 || content.Blocks[0].Type != "markdown" ||
		!boundedPostText(content.Blocks[0].Text, markdownCharacterLimit) {
		return nil, errPostRequestContent
	}
	metadata, ok := canonicalDeliveryMetadata(content.Metadata)
	if !ok {
		return nil, errPostRequestMetadata
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	// Markdown keeps its literal <, > and &; HTML escaping would only obscure it.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(postRequestWire{
		Channel:  content.Channel,
		ThreadTS: content.ThreadTS,
		Text:     content.Text,
		Blocks:   []postMarkdownBlock{content.Blocks[0]},
		Metadata: metadata,
	}); err != nil {
		return nil, errPostRequestContent
	}
	return bytes.TrimSuffix(body.Bytes(), []byte("\n")), nil
}

// boundedPostText reports whether s is non-empty valid UTF-8 of at most limit
// code points, the unit formatMarkdown counts in.
func boundedPostText(s string, limit int) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit
}

// canonicalDeliveryMetadata accepts only the exact bytes encodeDeliveryMetadata
// produces for a valid key. Re-encoding the decoded envelope and comparing
// bytes refuses foreign event types, extra or repeated fields, other key case,
// trailing data and replaced invalid UTF-8 alike.
func canonicalDeliveryMetadata(raw json.RawMessage) (json.RawMessage, bool) {
	var m deliveryMetadata
	if json.Unmarshal(raw, &m) != nil {
		return nil, false
	}
	key, ok := deliveryMetadataKey(m)
	if !ok {
		return nil, false
	}
	want, err := encodeDeliveryMetadata(key)
	if err != nil || !bytes.Equal(raw, want) {
		return nil, false
	}
	return want, true
}

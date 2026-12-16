package slack

import "strings"

// messageObservation binds one message object's decoded content and address to
// the author fields observed on that same object. It is evidence only: it
// says nothing about whether the author is a person, a bot, a webhook or this
// adapter's own app, grants no permission to call hataori and carries no
// delivery status. An absent author field stays absent; nothing fills it from
// another object.
type messageObservation struct {
	Content messageContentFacts
	Author  messageAuthorFields
}

// observeMessageWire decodes one new message, reply or thread broadcast object
// with both decodeMessageContentWire and decodeMessageAuthorFields over the
// same bytes, so text, address and author fields always come from one object
// and never from an embedded root or a mutation's nested or previous message.
//
// It returns exactly one observation when both decoders accept the object,
// and no observation when either refuses: malformed or conflicting author
// data never leaves otherwise valid content behind, and content the content
// decoder refuses never leaves author fields behind. The text is the content
// decoder's single decoding and is not decoded again. The caller supplies the
// address context, as for decodeMessageContentWire; nothing here
// authenticates it or admits a message.
func observeMessageWire(in messageAddressWireInput, data []byte) ([]messageObservation, error) {
	content, err := decodeMessageContentWire(in, data)
	if err != nil {
		return nil, err
	}
	author, err := decodeMessageAuthorFields(data)
	if err != nil {
		return nil, err
	}
	if !messageObservationAuthorKeysCanonical(data) {
		return nil, errAuthorFieldsMalformed
	}
	return []messageObservation{{Content: content, Author: author}}, nil
}

// messageObservationAuthorKeysCanonical refuses differently cased spellings of
// the author keys, at the top level and in bot_profile. The author decoder
// reads exact keys only, but encoding/json matches struct fields without
// regard to case, so a "User" next to "user" would let a later struct decoding
// of the same bytes see a different author than the one observed here. The
// content decoder already refuses such spellings of the keys it reads.
func messageObservationAuthorKeysCanonical(data []byte) bool {
	fields, ok := decodeAuthTestObject(data)
	if !ok || !wireKeysCanonical(fields, "user", "bot_id", "app_id", "bot_profile") {
		return false
	}
	raw, present := fields["bot_profile"]
	if !present {
		return true
	}
	profile, ok := decodeAuthTestObject(raw)
	return ok && wireKeysCanonical(profile, "id", "app_id")
}

func wireKeysCanonical[V any](fields map[string]V, canonical ...string) bool {
	for key := range fields {
		for _, c := range canonical {
			if key != c && strings.EqualFold(key, c) {
				return false
			}
		}
	}
	return true
}

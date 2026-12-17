package slack

import "encoding/json"

// observeFileShareMessageWire observes one file_share message's own address,
// text and author fields. It grants no author provenance or admission. Files
// are not decoded: their IDs, authors, URLs, previews and bodies supply no
// facts, and this observer performs no I/O.
//
// The subtype is checked on the original object before an address/text-only
// projection is passed to the existing content decoder. This keeps its exact
// address rules and single text decoding without making the generic decoder
// accept file_share. Author fields come from the original object, never a file
// or embedded root. Any error returns no observation.
func observeFileShareMessageWire(in messageAddressWireInput, data []byte) ([]messageObservation, error) {
	fields, ok := messageContentWireObject(data)
	if !ok {
		return nil, errMessageContentMalformed
	}
	if kind, ok := wireString(fields["type"]); !ok || kind != "message" {
		return nil, errMessageContentUnsupported
	}
	if subtype, ok := wireString(fields["subtype"]); !ok || subtype != "file_share" {
		return nil, errMessageContentUnsupported
	}
	if !messageObservationAuthorKeysCanonical(data) {
		return nil, errAuthorFieldsMalformed
	}
	author, err := decodeMessageAuthorFields(data)
	if err != nil {
		return nil, err
	}

	// Only fields read by the content/address decoders cross this boundary.
	// Retain mutation markers so unsupported shapes still fail closed. The
	// checked subtype is the sole omitted shape field; files never cross it.
	projection := make(map[string]json.RawMessage)
	for _, key := range [...]string{"type", "channel", "channel_type", "ts", "thread_ts",
		"deleted_ts", "message", "previous_message", "root", "text"} {
		if raw, present := fields[key]; present {
			projection[key] = raw
		}
	}
	projected, err := json.Marshal(projection)
	if err != nil {
		return nil, errMessageContentMalformed
	}
	content, err := decodeMessageContentWire(in, projected)
	if err != nil {
		return nil, err
	}
	return []messageObservation{{Content: content, Author: author}}, nil
}

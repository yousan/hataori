package slack

import (
	"encoding/json"
	"errors"
)

// authorWireField is one observed string field of a message object. Present
// reports whether the key was there; Value is its exact wire string. A present
// field is never empty.
type authorWireField struct {
	Present bool
	Value   string
}

// messageAuthorFields are the author fields observed on one Slack message
// object, exactly as sent. They are evidence, not a verdict: nothing here says
// whether the author is a person, a bot or a webhook, whether it is this
// adapter's own app, or whether it may call hataori. An absent AppID stays
// unknown; it never means "no app". Only the object's own fields are read: the
// message, previous_message and root objects nested in an edit, delete or
// broadcast are not.
//
// BotProfile reports whether a bot_profile object was present; its id and
// app_id are kept separately from the top-level bot_id and app_id, which they
// must equal when both are present.
type messageAuthorFields struct {
	Subtype         authorWireField
	User            authorWireField
	BotID           authorWireField
	AppID           authorWireField
	BotProfile      bool
	BotProfileID    authorWireField
	BotProfileAppID authorWireField
}

// These diagnostics are fixed strings: they never carry IDs, text or other
// payload content.
var (
	errAuthorFieldsMalformed = errors.New("slack: malformed message author fields")
	errAuthorFieldsConflict  = errors.New("slack: conflicting message author fields")
)

// decodeMessageAuthorFields reads the subtype, user, bot_id, app_id and
// bot_profile id/app_id of one message object (an Events API event or a
// history/replies record). It performs no lookup and derives no ID from names,
// text, URLs or the message's team field.
//
// The input must be exactly one JSON object with no repeated key, and so must
// bot_profile when present; an escaped spelling of a key repeats it. A
// differently cased spelling of a read key (for example "User" or "ſubtype"),
// alone or next to the canonical key, is ambiguous and malformed: encoding/json
// would fold it into the canonical field elsewhere. The whole input must be
// valid UTF-8 with no unpaired surrogate escape, because encoding/json would
// silently replace either with U+FFFD. Each read field, when present, must be a nonempty
// string; null counts as malformed, not absent. A bot_profile whose id or
// app_id differs from the top-level bot_id or app_id, or whose id appears
// without a top-level bot_id, is conflicting. Any error returns zero facts.
func decodeMessageAuthorFields(data []byte) (messageAuthorFields, error) {
	if !interactionFieldsEncoding(data) {
		return messageAuthorFields{}, errAuthorFieldsMalformed
	}
	fields, ok := decodeAuthTestObject(data)
	if !ok || !wireKeysCanonical(fields, "subtype", "user", "bot_id", "app_id", "bot_profile") {
		return messageAuthorFields{}, errAuthorFieldsMalformed
	}
	var facts messageAuthorFields
	for _, f := range []struct {
		key string
		dst *authorWireField
	}{
		{"subtype", &facts.Subtype},
		{"user", &facts.User},
		{"bot_id", &facts.BotID},
		{"app_id", &facts.AppID},
	} {
		v, err := authorWireString(fields, f.key)
		if err != nil {
			return messageAuthorFields{}, err
		}
		*f.dst = v
	}
	if raw, present := fields["bot_profile"]; present {
		profile, ok := decodeAuthTestObject(raw)
		if !ok || !wireKeysCanonical(profile, "id", "app_id") {
			return messageAuthorFields{}, errAuthorFieldsMalformed
		}
		facts.BotProfile = true
		var err error
		if facts.BotProfileID, err = authorWireString(profile, "id"); err != nil {
			return messageAuthorFields{}, err
		}
		if facts.BotProfileAppID, err = authorWireString(profile, "app_id"); err != nil {
			return messageAuthorFields{}, err
		}
	}
	if !authorWireAgree(facts.BotProfileID, facts.BotID) || !authorWireAgree(facts.BotProfileAppID, facts.AppID) {
		return messageAuthorFields{}, errAuthorFieldsConflict
	}
	if facts.BotProfileID.Present && !facts.BotID.Present {
		return messageAuthorFields{}, errAuthorFieldsConflict
	}
	return facts, nil
}

// authorWireString reads an optional field that, when present, must be a
// nonempty JSON string.
func authorWireString(fields map[string]json.RawMessage, key string) (authorWireField, error) {
	raw, present := fields[key]
	if !present {
		return authorWireField{}, nil
	}
	value, isString := wireString(raw)
	if !isString || value == "" {
		return authorWireField{}, errAuthorFieldsMalformed
	}
	return authorWireField{Present: true, Value: value}, nil
}

// authorWireAgree reports whether two fields do not contradict each other:
// when both are present they are the same exact string.
func authorWireAgree(a, b authorWireField) bool {
	return !a.Present || !b.Present || a.Value == b.Value
}

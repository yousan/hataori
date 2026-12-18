package slack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// authorAmbiguityCapture is one committed real message object with the author
// facts its unchanged bytes must keep. A nil want only requires acceptance
// (history records whose exact facts other tests do not pin).
type authorAmbiguityCapture struct {
	name string
	data []byte
	want *messageAuthorFields
}

func authorAmbiguityCaptures(t *testing.T) []authorAmbiguityCapture {
	t.Helper()
	_, person := messageAddressEnvelope(t, "00009-envelope.json")
	_, ownBot := messageAddressEnvelope(t, authorFieldsWebAPIRoot)
	_, edit := messageAddressEnvelope(t, "00015-envelope.json")
	ownHook := authorFieldsWebhook(authorFieldsOwnHook)
	otherHook := authorFieldsWebhook(authorFieldsOtherHook)
	personFacts := messageAuthorFields{User: authorPresent(authorFieldsPerson)}
	botFacts := messageAuthorFields{
		User:            authorPresent(authorFieldsBotUser),
		BotID:           authorPresent(authorFieldsBotID),
		AppID:           authorPresent(authorFieldsAppID),
		BotProfile:      true,
		BotProfileID:    authorPresent(authorFieldsBotID),
		BotProfileAppID: authorPresent(authorFieldsAppID),
	}
	editFacts := messageAuthorFields{Subtype: authorPresent("message_changed")}
	captures := []authorAmbiguityCapture{
		{"person", person, &personFacts},
		{"own Web API bot", ownBot, &botFacts},
		{"own webhook", authorFieldsWebhookEvent(t, "00047-webhook-own-channel.json", "00050-step.json", "00048-envelope.json"), &ownHook},
		{"other-app webhook channel", authorFieldsWebhookEvent(t, "00039-webhook-other-channel.json", "00042-step.json", "00040-envelope.json"), &otherHook},
		{"other-app webhook thread", authorFieldsWebhookEvent(t, "00043-webhook-other-thread.json", "00046-step.json", "00044-envelope.json"), &otherHook},
		{"person edit", edit, &editFacts},
	}
	_, _, _, replies := messageAddressReplies(t)
	for i, data := range replies {
		captures = append(captures, authorAmbiguityCapture{name: fmt.Sprintf("captured-replies/%d", i), data: data})
	}
	return captures
}

// The canonical keys the decoder reads, and values used when a mutation adds
// a spelling of a key the capture does not carry. The values are captured IDs.
var (
	authorAmbiguityTopKeys = []string{"subtype", "user", "bot_id", "app_id", "bot_profile"}
	authorAmbiguityProfile = []string{"id", "app_id"}
	authorAmbiguityFill    = map[string]string{
		"subtype":     `"bot_message"`,
		"user":        `"` + authorFieldsPerson + `"`,
		"bot_id":      `"` + authorFieldsBotID + `"`,
		"app_id":      `"` + authorFieldsAppID + `"`,
		"bot_profile": `{"id":"` + authorFieldsBotID + `","app_id":"` + authorFieldsAppID + `"}`,
		"id":          `"` + authorFieldsBotID + `"`,
	}
)

// authorAmbiguityAliases are differently cased spellings of key that
// strings.EqualFold, and so encoding/json struct decoding, would match.
func authorAmbiguityAliases(key string) []string {
	aliases := []string{strings.ToUpper(key), strings.ToUpper(key[:1]) + key[1:]}
	if strings.Contains(key, "s") {
		aliases = append(aliases, strings.Replace(key, "s", "ſ", 1)) // U+017F folds to s
	}
	return aliases
}

// Mutations below are adversarial edits of committed real captures, labelled
// as such. Raw members are spliced into the compacted object so repeated keys
// survive; marshaling a map would drop them.
func authorAmbiguityInsert(t *testing.T, object []byte, members string, atEnd bool) []byte {
	t.Helper()
	var compact bytes.Buffer
	if err := json.Compact(&compact, object); err != nil {
		t.Fatal(err)
	}
	data := compact.Bytes()
	if atEnd {
		return append(bytes.Clone(data[:len(data)-1]), []byte(","+members+"}")...)
	}
	return append([]byte("{"+members+","), data[1:]...)
}

// authorAmbiguityInProfile applies change to the capture's bot_profile object
// only, keeping every other member's raw bytes.
func authorAmbiguityInProfile(t *testing.T, data []byte, change func([]byte) []byte) []byte {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	profile, present := fields["bot_profile"]
	if !present {
		t.Fatal("capture has no bot_profile")
	}
	fields["bot_profile"] = change(profile)
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func authorAmbiguityRename(t *testing.T, object []byte, from, to, value string) []byte {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(object, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, from)
	fields[to] = json.RawMessage(value)
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// authorAmbiguityRefused requires zero facts and the fixed malformed
// diagnostic. plainAccepts is the guard-removal control: plain encoding/json
// accepts the bytes, so only this decoder's own guards can refuse them.
func authorAmbiguityRefused(t *testing.T, data []byte) {
	t.Helper()
	var plain map[string]any
	if err := json.Unmarshal(data, &plain); err != nil {
		t.Fatalf("control: plain encoding/json refuses the mutation: %v", err)
	}
	got, err := decodeMessageAuthorFields(data)
	if err != errAuthorFieldsMalformed || got != (messageAuthorFields{}) {
		t.Fatalf("decode = %+v, %v; want zero facts and %v", got, err, errAuthorFieldsMalformed)
	}
	if err.Error() != "slack: malformed message author fields" {
		t.Fatalf("diagnostic %q is not the fixed redacted string", err)
	}
}

func authorAmbiguityKept(t *testing.T, want messageAuthorFields, data []byte) {
	t.Helper()
	got, err := decodeMessageAuthorFields(data)
	if err != nil || got != want {
		t.Fatalf("decode = %+v, %v; want %+v", got, err, want)
	}
}

// Unchanged captures keep exact presence and values. Webhook shapes keep app
// and user absent, and nothing in the facts is a person, webhook or self
// verdict (TestMessageAuthorFieldsGrantNothing pins the type).
func TestMessageAuthorFieldsAmbiguityCapturesUnchanged(t *testing.T) {
	for _, c := range authorAmbiguityCaptures(t) {
		t.Run(c.name, func(t *testing.T) {
			got, err := decodeMessageAuthorFields(c.data)
			if err != nil {
				t.Fatalf("unchanged capture refused: %v", err)
			}
			if c.want != nil && got != *c.want {
				t.Fatalf("decode = %+v; want %+v", got, *c.want)
			}
			if got.Subtype.Value == "bot_message" && (got.AppID.Present || got.User.Present) {
				t.Fatalf("webhook shape gained app or user: %+v", got)
			}
		})
	}
}

func TestMessageAuthorFieldsRefuseAmbiguousKeys(t *testing.T) {
	for _, c := range authorAmbiguityCaptures(t) {
		t.Run(c.name, func(t *testing.T) {
			var top map[string]json.RawMessage
			if err := json.Unmarshal(c.data, &top); err != nil {
				t.Fatal(err)
			}
			authorAmbiguityKeys(t, "", top, authorAmbiguityTopKeys, func(change func([]byte) []byte) []byte {
				return change(c.data)
			})
			if raw, present := top["bot_profile"]; present {
				var profile map[string]json.RawMessage
				if err := json.Unmarshal(raw, &profile); err != nil {
					t.Fatal(err)
				}
				authorAmbiguityKeys(t, "bot_profile.", profile, authorAmbiguityProfile, func(change func([]byte) []byte) []byte {
					return authorAmbiguityInProfile(t, c.data, change)
				})
			}
		})
	}
}

// authorAmbiguityKeys runs every key mutation on one object. apply places the
// mutated object back into the whole capture.
func authorAmbiguityKeys(t *testing.T, prefix string, fields map[string]json.RawMessage,
	keys []string, apply func(change func([]byte) []byte) []byte) {
	t.Helper()
	for _, key := range keys {
		value, present := fields[key]
		fill := authorAmbiguityFill[key]
		if present {
			fill = string(value)
		}
		conflict := `"adversarial-author-marker"`
		if strings.HasPrefix(fill, "{") {
			conflict = `{}`
		}
		insert := func(members string, atEnd bool) []byte {
			return apply(func(o []byte) []byte { return authorAmbiguityInsert(t, o, members, atEnd) })
		}
		type mutation struct {
			name string
			data func() []byte
		}
		var mutations []mutation
		for _, alias := range authorAmbiguityAliases(key) {
			alias := alias
			// Alias alone: the canonical key is absent (renamed, or never
			// captured), so a folding decoder would borrow this identity.
			mutations = append(mutations, mutation{"alias-alone/" + alias, func() []byte {
				return apply(func(o []byte) []byte { return authorAmbiguityRename(t, o, key, alias, fill) })
			}})
			if !present {
				continue
			}
			for _, v := range []struct{ name, value string }{{"identical", fill}, {"conflicting", conflict}} {
				members := fmt.Sprintf("%q:%s", alias, v.value)
				mutations = append(mutations,
					mutation{"alias-before-canonical/" + v.name + "/" + alias, func() []byte { return insert(members, false) }},
					mutation{"alias-after-canonical/" + v.name + "/" + alias, func() []byte { return insert(members, true) }})
			}
		}
		// An escaped spelling of an alias is still that alias.
		escapedAlias := fmt.Sprintf(`"\u%04x%s":%s`, strings.ToUpper(key[:1])[0], key[1:], fill)
		mutations = append(mutations, mutation{"escaped-alias", func() []byte { return insert(escapedAlias, !present) }})
		if present {
			escapedKey := fmt.Sprintf(`"\u%04x%s":%s`, key[0], key[1:], value)
			mutations = append(mutations,
				mutation{"duplicate-identical", func() []byte { return insert(fmt.Sprintf("%q:%s", key, value), false) }},
				mutation{"duplicate-conflicting-first", func() []byte { return insert(fmt.Sprintf("%q:%s", key, conflict), false) }},
				mutation{"escaped-duplicate", func() []byte { return insert(escapedKey, false) }})
		}
		for _, m := range mutations {
			t.Run(prefix+key+"/"+m.name, func(t *testing.T) {
				authorAmbiguityRefused(t, m.data())
			})
		}
	}
}

func TestMessageAuthorFieldsRefuseBadEncoding(t *testing.T) {
	invalid := [][]byte{{0xff}, {0xc0, 0xaf}, {0xed, 0xa0, 0x80}, {0xe2, 0x82}}
	unpaired := []string{`\ud800`, `\udc00`, `\ud800A`, `\ud800\ud800`, `\udfff\ud800`, `x\uDBFF`}
	for _, c := range authorAmbiguityCaptures(t) {
		t.Run(c.name, func(t *testing.T) {
			var members []string
			for _, b := range invalid {
				members = append(members, `"opaque":"`+string(b)+`"`, `"opaque`+string(b)+`":true`)
			}
			for _, u := range unpaired {
				members = append(members, `"opaque":"`+u+`"`, `"`+u+`":true`)
			}
			for i, m := range members {
				t.Run(fmt.Sprintf("opaque/%d", i), func(t *testing.T) {
					authorAmbiguityRefused(t, authorAmbiguityInsert(t, c.data, m, false))
				})
			}
			// The same bytes inside a read value must not reach the facts as a
			// replacement rune.
			got, err := decodeMessageAuthorFields(c.data)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range []authorWireField{got.Subtype, got.User, got.BotID, got.AppID} {
				if !f.Present {
					continue
				}
				quoted := `"` + f.Value + `"`
				for i, bad := range []string{f.Value + "\xff", f.Value + `\ud800`, `\udc00` + f.Value} {
					t.Run(fmt.Sprintf("value/%s/%d", f.Value, i), func(t *testing.T) {
						var compact bytes.Buffer
						if err := json.Compact(&compact, c.data); err != nil {
							t.Fatal(err)
						}
						data := bytes.ReplaceAll(compact.Bytes(), []byte(quoted), []byte(`"`+bad+`"`))
						authorAmbiguityRefused(t, data)
					})
				}
			}
		})
	}
}

// Compatibility: bytes that are neither ambiguous nor badly encoded keep the
// unchanged capture's facts. Surrogate pairs and escaped backslashes are valid;
// case aliases of keys the decoder does not read are not its concern; and a
// nested message's own keys are never read, so they neither add nor refuse
// facts here.
func TestMessageAuthorFieldsAmbiguityKeepsUnambiguousCaptures(t *testing.T) {
	for _, c := range authorAmbiguityCaptures(t) {
		t.Run(c.name, func(t *testing.T) {
			want, err := decodeMessageAuthorFields(c.data)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range []string{
				`"opaque":"\ud83d\ude00"`,
				`"\udbff\udfff":true`,
				`"opaque":"\\ud800"`,
				`"opaque":"é ✓ 😀"`,
				`"TEXT":"opaque","Team":"T0000000099","Username":"U0000000099"`,
				`"opaque":{"User":"U0000000099","BOT_ID":"B0000000099","bot_id":null}`,
			} {
				t.Run(m, func(t *testing.T) {
					authorAmbiguityKept(t, want, authorAmbiguityInsert(t, c.data, m, false))
				})
			}
		})
	}
	// The edit's nested message keeps its author under its own keys; aliasing
	// them neither fills nor refuses the outer object's facts.
	_, edit := messageAddressEnvelope(t, "00015-envelope.json")
	want, err := decodeMessageAuthorFields(edit)
	if err != nil {
		t.Fatal(err)
	}
	nested := messageAddressMutate(t, edit, func(ev map[string]any) {
		msg := messageAddressObject(ev, "message")
		msg["User"] = msg["user"]
		delete(msg, "user")
	})
	authorAmbiguityKept(t, want, nested)
}

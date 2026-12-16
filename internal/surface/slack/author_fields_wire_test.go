package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Captured values, repeated here so a decoder that drifts from the recordings
// fails instead of agreeing with itself.
const (
	authorFieldsPerson     = "U0000000023"
	authorFieldsBotUser    = "U0000000024"
	authorFieldsBotID      = "B0000000002"
	authorFieldsAppID      = "A0000000001"
	authorFieldsOwnHook    = "B0000000003"
	authorFieldsOtherHook  = "B0000000004"
	authorFieldsRootTS     = "1000000000.527729"
	authorFieldsWebAPIRoot = "00007-envelope.json"
)

func authorFieldsRecord(t *testing.T, name string, v any) {
	t.Helper()
	data, err := os.ReadFile(messageAddressPersonRun + name)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// authorFieldsAuthBot returns the bot_id auth.test reported for the run's token.
func authorFieldsAuthBot(t *testing.T) string {
	t.Helper()
	var rec struct {
		Request struct {
			Method string `json:"method"`
		} `json:"request"`
		Body struct {
			BotID string `json:"bot_id"`
		} `json:"body"`
	}
	authorFieldsRecord(t, "00002-auth.json", &rec)
	if rec.Request.Method != "auth.test" || rec.Body.BotID == "" {
		t.Fatal("not the recorded auth.test response")
	}
	return rec.Body.BotID
}

// authorFieldsWebhookEvent returns the event the operator step bound to one
// recorded incoming-webhook post, checking that the event carries that post's
// text and that the step and envelope name the same envelope.
func authorFieldsWebhookEvent(t *testing.T, post, step, envelope string) []byte {
	t.Helper()
	var hook struct {
		Request struct {
			Method string `json:"method"`
			Body   struct {
				Text string `json:"text"`
			} `json:"body"`
		} `json:"request"`
	}
	authorFieldsRecord(t, post, &hook)
	var mark struct {
		Step       string `json:"step"`
		EnvelopeID string `json:"envelope_id"`
	}
	authorFieldsRecord(t, step, &mark)
	var env struct {
		Body struct {
			EnvelopeID string `json:"envelope_id"`
			Payload    struct {
				Event struct {
					Text string `json:"text"`
				} `json:"event"`
			} `json:"payload"`
		} `json:"body"`
	}
	authorFieldsRecord(t, envelope, &env)
	if hook.Request.Method != "incoming-webhook" || hook.Request.Body.Text == "" ||
		!strings.HasPrefix(mark.Step, "observe webhook ") || mark.EnvelopeID == "" ||
		env.Body.EnvelopeID != mark.EnvelopeID || env.Body.Payload.Event.Text != hook.Request.Body.Text {
		t.Fatalf("%s, %s and %s are not one recorded webhook delivery", post, step, envelope)
	}
	_, event := messageAddressEnvelope(t, envelope)
	return event
}

func authorPresent(v string) authorWireField { return authorWireField{Present: true, Value: v} }

// The person, own Web API bot, own webhook and other-app webhook recordings.
func TestMessageAuthorFieldsCaptured(t *testing.T) {
	authBot := authorFieldsAuthBot(t)
	var root struct {
		Request struct {
			Method string `json:"method"`
		} `json:"request"`
		Body struct {
			TS string `json:"ts"`
		} `json:"body"`
	}
	authorFieldsRecord(t, "00006-person-root.json", &root)
	if root.Request.Method != "chat.postMessage" || root.Body.TS != authorFieldsRootTS {
		t.Fatal("00006 is not the recorded Web API root post")
	}
	_, ownBot := messageAddressEnvelope(t, authorFieldsWebAPIRoot)
	_, person := messageAddressEnvelope(t, "00009-envelope.json")
	_, edit := messageAddressEnvelope(t, "00015-envelope.json")

	for _, tc := range []struct {
		name  string
		event []byte
		want  messageAuthorFields
	}{
		{"person", person, messageAuthorFields{User: authorPresent(authorFieldsPerson)}},
		{"own Web API bot", ownBot, messageAuthorFields{
			User:            authorPresent(authorFieldsBotUser),
			BotID:           authorPresent(authorFieldsBotID),
			AppID:           authorPresent(authorFieldsAppID),
			BotProfile:      true,
			BotProfileID:    authorPresent(authorFieldsBotID),
			BotProfileAppID: authorPresent(authorFieldsAppID),
		}},
		{"own webhook", authorFieldsWebhookEvent(t, "00047-webhook-own-channel.json", "00050-step.json", "00048-envelope.json"),
			authorFieldsWebhook(authorFieldsOwnHook)},
		{"other-app webhook channel", authorFieldsWebhookEvent(t, "00039-webhook-other-channel.json", "00042-step.json", "00040-envelope.json"),
			authorFieldsWebhook(authorFieldsOtherHook)},
		{"other-app webhook thread", authorFieldsWebhookEvent(t, "00043-webhook-other-thread.json", "00046-step.json", "00044-envelope.json"),
			authorFieldsWebhook(authorFieldsOtherHook)},
		// Only the object's own fields: the edited message's author is nested
		// and not read.
		{"person edit", edit, messageAuthorFields{Subtype: authorPresent("message_changed")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeMessageAuthorFields(tc.event)
			if err != nil || got != tc.want {
				t.Fatalf("decode = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}

	// The own Web API post is the auth.test bot; the own webhook is not, and
	// nothing in its fields says it belongs to the same app.
	if authBot != authorFieldsBotID {
		t.Fatalf("auth.test bot = %q", authBot)
	}
	own, _ := decodeMessageAuthorFields(authorFieldsWebhookEvent(t, "00047-webhook-own-channel.json", "00050-step.json", "00048-envelope.json"))
	if own.BotID.Value == authBot || own.AppID.Present || own.BotProfile {
		t.Fatalf("own webhook equated to the auth.test bot: %+v", own)
	}
}

// authorFieldsWebhook is a captured webhook post's facts. An absent app_id
// stays unknown: no AppID and no user is filled in.
func authorFieldsWebhook(bot string) messageAuthorFields {
	return messageAuthorFields{Subtype: authorPresent("bot_message"), BotID: authorPresent(bot)}
}

// Fields outside the author fields never supply or change an ID: not the
// message team, text, profile name, username, icons or api_app_id-like keys.
func TestMessageAuthorFieldsIgnoreOtherFields(t *testing.T) {
	_, ownBot := messageAddressEnvelope(t, authorFieldsWebAPIRoot)
	want, err := decodeMessageAuthorFields(ownBot)
	if err != nil {
		t.Fatal(err)
	}
	_, hook := messageAddressEnvelope(t, "00040-envelope.json")
	hookWant, err := decodeMessageAuthorFields(hook)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		event  []byte
		want   messageAuthorFields
		change func(ev map[string]any)
	}{
		"team":             {ownBot, want, func(ev map[string]any) { ev["team"] = "T0000000099" }},
		"text":             {ownBot, want, func(ev map[string]any) { ev["text"] = "<@U0000000099> B0000000099 A0000000099" }},
		"profile name":     {ownBot, want, func(ev map[string]any) { messageAddressObject(ev, "bot_profile")["name"] = "U0000000099" }},
		"profile user_id":  {ownBot, want, func(ev map[string]any) { messageAddressObject(ev, "bot_profile")["user_id"] = "U0000000099" }},
		"webhook username": {hook, hookWant, func(ev map[string]any) { ev["username"] = "name-3" }},
		"webhook team":     {hook, hookWant, func(ev map[string]any) { ev["team"] = "T0000000022" }},
		"webhook text":     {hook, hookWant, func(ev map[string]any) { ev["text"] = "https://example.invalid/A0000000001" }},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := decodeMessageAuthorFields(messageAddressMutate(t, tc.event, tc.change))
			if err != nil || got != tc.want {
				t.Fatalf("decode = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

// authorFieldsSplice is a fixture-derived corruption: it inserts text right
// after the one occurrence of anchor in the compacted captured event.
func authorFieldsSplice(t *testing.T, event []byte, anchor, insert string) []byte {
	t.Helper()
	var compact bytes.Buffer
	if err := json.Compact(&compact, event); err != nil {
		t.Fatal(err)
	}
	data := compact.String()
	if strings.Count(data, anchor) != 1 {
		t.Fatalf("anchor %q is not unique in the capture", anchor)
	}
	return []byte(strings.Replace(data, anchor, anchor+insert, 1))
}

// Every case below is fixture-derived: a captured event with one targeted
// corruption. validJSON cases are accepted by plain encoding/json, so only the
// decoder's own guards reject them (the guard-removal control).
func TestMessageAuthorFieldsRefuseCorruptions(t *testing.T) {
	_, ownBot := messageAddressEnvelope(t, authorFieldsWebAPIRoot)
	_, hook := messageAddressEnvelope(t, "00048-envelope.json")
	set := func(key string, v any) func(ev map[string]any) {
		return func(ev map[string]any) { ev[key] = v }
	}
	setProfile := func(key string, v any) func(ev map[string]any) {
		return func(ev map[string]any) { messageAddressObject(ev, "bot_profile")[key] = v }
	}
	mutate := func(event []byte, change func(ev map[string]any)) func(t *testing.T) []byte {
		return func(t *testing.T) []byte { return messageAddressMutate(t, event, change) }
	}
	splice := func(event []byte, anchor, insert string) func(t *testing.T) []byte {
		return func(t *testing.T) []byte { return authorFieldsSplice(t, event, anchor, insert) }
	}
	raw := func(s string) func(t *testing.T) []byte { return func(*testing.T) []byte { return []byte(s) } }

	for name, tc := range map[string]struct {
		data      func(t *testing.T) []byte
		want      error
		validJSON bool
	}{
		// Malformed objects.
		"empty":          {raw(""), errAuthorFieldsMalformed, false},
		"array":          {raw(`[{"user":"U0000000023"}]`), errAuthorFieldsMalformed, true},
		"null":           {raw("null"), errAuthorFieldsMalformed, true},
		"string":         {raw(`"U0000000023"`), errAuthorFieldsMalformed, true},
		"truncated":      {func(t *testing.T) []byte { return ownBot[:len(ownBot)/2] }, errAuthorFieldsMalformed, false},
		"trailing value": {func(t *testing.T) []byte { return append(bytes.Clone(ownBot), []byte(`{"user":"U0000000023"}`)...) }, errAuthorFieldsMalformed, false},

		// Wrong types; null is not absence.
		"user number":        {mutate(ownBot, set("user", 23)), errAuthorFieldsMalformed, true},
		"user null":          {mutate(ownBot, set("user", nil)), errAuthorFieldsMalformed, true},
		"user empty":         {mutate(ownBot, set("user", "")), errAuthorFieldsMalformed, true},
		"bot_id array":       {mutate(ownBot, set("bot_id", []any{authorFieldsBotID})), errAuthorFieldsMalformed, true},
		"app_id bool":        {mutate(ownBot, set("app_id", true)), errAuthorFieldsMalformed, true},
		"app_id null":        {mutate(hook, set("app_id", nil)), errAuthorFieldsMalformed, true},
		"subtype object":     {mutate(hook, set("subtype", map[string]any{"type": "bot_message"})), errAuthorFieldsMalformed, true},
		"subtype empty":      {mutate(hook, set("subtype", "")), errAuthorFieldsMalformed, true},
		"bot_profile string": {mutate(ownBot, set("bot_profile", authorFieldsBotID)), errAuthorFieldsMalformed, true},
		"bot_profile null":   {mutate(ownBot, set("bot_profile", nil)), errAuthorFieldsMalformed, true},
		"profile id number":  {mutate(ownBot, setProfile("id", 2)), errAuthorFieldsMalformed, true},
		"profile app_id nil": {mutate(ownBot, setProfile("app_id", nil)), errAuthorFieldsMalformed, true},

		// Duplicate keys: encoding/json would silently keep the last one.
		"duplicate user":           {splice(ownBot, `{"type":"message",`, `"user":"U0000000023",`), errAuthorFieldsMalformed, true},
		"duplicate bot_id":         {splice(ownBot, `"bot_id":"B0000000002","app_id":"A0000000001",`, `"bot_id":"B0000000004",`), errAuthorFieldsMalformed, true},
		"duplicate app_id":         {splice(ownBot, `{"type":"message",`, `"app_id":"A0000000001",`), errAuthorFieldsMalformed, true},
		"duplicate subtype":        {splice(hook, `"subtype":"bot_message",`, `"subtype":"bot_message",`), errAuthorFieldsMalformed, true},
		"duplicate bot_id webhook": {splice(hook, `"bot_id":"B0000000003",`, `"bot_id":"B0000000002",`), errAuthorFieldsMalformed, true},
		"duplicate bot_profile":    {splice(ownBot, `{"type":"message",`, `"bot_profile":{"id":"B0000000002"},`), errAuthorFieldsMalformed, true},
		"duplicate profile id":     {splice(ownBot, `"bot_profile":{`, `"id":"B0000000004",`), errAuthorFieldsMalformed, true},
		"duplicate profile app_id": {splice(ownBot, `"bot_profile":{`, `"app_id":"A0000000001",`), errAuthorFieldsMalformed, true},

		// Conflicting identity fields.
		"profile id differs":       {mutate(ownBot, setProfile("id", authorFieldsOtherHook)), errAuthorFieldsConflict, true},
		"profile app_id differs":   {mutate(ownBot, setProfile("app_id", "A0000000002")), errAuthorFieldsConflict, true},
		"profile without bot_id":   {mutate(ownBot, func(ev map[string]any) { delete(ev, "bot_id") }), errAuthorFieldsConflict, true},
		"webhook profile mismatch": {mutate(hook, set("bot_profile", map[string]any{"id": authorFieldsBotID})), errAuthorFieldsConflict, true},
	} {
		t.Run(name, func(t *testing.T) {
			data := tc.data(t)
			if tc.validJSON != json.Valid(data) {
				t.Fatalf("control: json.Valid = %v, want %v", !tc.validJSON, tc.validJSON)
			}
			got, err := decodeMessageAuthorFields(data)
			if !errors.Is(err, tc.want) || got != (messageAuthorFields{}) {
				t.Fatalf("decode = %+v, %v; want zero facts and %v", got, err, tc.want)
			}
			// Bounded and non-payload: a fixed diagnostic with no ID or text.
			msg := err.Error()
			if len(msg) > 64 || strings.ContainsAny(msg, "0123456789[]{}\"") {
				t.Fatalf("diagnostic %q is unbounded or carries payload", msg)
			}
		})
	}
}

// The facts value carries no author, kind or authorization verdict and cannot
// stand in for the verified inboundAuthorProvenance.
func TestMessageAuthorFieldsGrantNothing(t *testing.T) {
	typ := reflect.TypeOf(messageAuthorFields{})
	field := reflect.TypeOf(authorWireField{})
	for i := range typ.NumField() {
		f := typ.Field(i)
		switch {
		case f.Type == field:
		case f.Name == "BotProfile" && f.Type.Kind() == reflect.Bool:
		default:
			t.Fatalf("field %s %v is not an observed wire field", f.Name, f.Type)
		}
		for _, verdict := range []string{"Human", "Bot", "IncomingWebhook", "Webhook", "Person", "Author", "Kind", "Own"} {
			if f.Name == verdict {
				t.Fatalf("field %s is a verdict", f.Name)
			}
		}
	}
	if typ.ConvertibleTo(reflect.TypeOf(inboundAuthorProvenance{})) {
		t.Fatal("facts convert to verified provenance")
	}
	// The decoder returns facts and an error only: no surface.Author.
	fn := reflect.TypeOf(decodeMessageAuthorFields)
	if fn.NumOut() != 2 || fn.Out(0) != typ || fn.Out(1) != reflect.TypeOf((*error)(nil)).Elem() {
		t.Fatalf("decoder signature %v", fn)
	}
}

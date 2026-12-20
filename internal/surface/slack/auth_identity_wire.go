package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// authTestResponse is what the transport read for the one auth.test call made
// with the configured bot token before Socket Mode starts. err reports a
// transport failure: no complete response was read, so status and body mean
// nothing.
type authTestResponse struct {
	status int
	body   []byte
	err    error
}

// authIdentity is the identity auth.test reported for the bot token. Slack's
// answer names no app, so none is kept: an app ID must come from elsewhere.
type authIdentity struct {
	teamID string
	userID string
	botID  string
}

var (
	// errAuthIdentityConfig means the expected identity is unusable; no
	// response can satisfy it.
	errAuthIdentityConfig = errors.New("slack: auth identity: configuration refused")
	// errAuthIdentityRejected means the response does not prove the configured
	// workspace and bot.
	errAuthIdentityRejected = errors.New("slack: auth identity rejected")
)

// verifyAuthIdentity checks the auth.test response read for settings' bot
// token against settings' team_id and bot_id. It reads no file and opens no
// connection. Passing proves only which workspace and bot the token belongs
// to; it neither identifies incoming webhook apps nor authorizes an inbound
// message.
//
// It accepts only HTTP 200 and a single JSON object with ok exactly true, no
// error field, and nonempty string team_id, user_id and bot_id each given
// once, where team_id and bot_id equal the configured ones exactly. Anything
// else returns the zero identity and an error wrapping errAuthIdentityConfig
// or errAuthIdentityRejected. Errors name at most a configuration field and a
// fixed category: never the response, its values, or the transport error.
func verifyAuthIdentity(settings Settings, resp authTestResponse) (authIdentity, error) {
	for _, field := range []struct{ key, value string }{
		{"team_id", settings.TeamID},
		{"bot_id", settings.BotID},
	} {
		if field.value == "" {
			return authIdentity{}, fmt.Errorf("slack: auth identity: %q: expected identity is empty: %w", field.key, errAuthIdentityConfig)
		}
	}
	if resp.err != nil {
		// Context errors carry no service text; keep them for the caller.
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(resp.err, cause) {
				return authIdentity{}, fmt.Errorf("slack: auth identity: response not read: %w: %w", errAuthIdentityRejected, cause)
			}
		}
		return authIdentity{}, fmt.Errorf("slack: auth identity: response not read: %w", errAuthIdentityRejected)
	}
	if resp.status != 200 {
		return authIdentity{}, fmt.Errorf("slack: auth identity: answered HTTP %d: %w", resp.status, errAuthIdentityRejected)
	}
	// JSON decoding replaces malformed text. Check the entire body before
	// any decoded value can become authentication identity evidence.
	if !interactionFieldsEncoding(resp.body) {
		return authIdentity{}, fmt.Errorf("slack: auth identity: response encoding refused: %w", errAuthIdentityRejected)
	}
	fields, ok := decodeAuthTestObject(resp.body)
	if !ok {
		return authIdentity{}, fmt.Errorf("slack: auth identity: response is not one JSON object with unique fields: %w", errAuthIdentityRejected)
	}
	if success, isBool := wireBool(fields["ok"]); !isBool || !success {
		return authIdentity{}, fmt.Errorf("slack: auth identity: response does not report success: %w", errAuthIdentityRejected)
	}
	if _, hasError := fields["error"]; hasError {
		return authIdentity{}, fmt.Errorf("slack: auth identity: response is both ok and an error: %w", errAuthIdentityRejected)
	}
	var got authIdentity
	for _, field := range []struct {
		key string
		dst *string
	}{
		{"team_id", &got.teamID},
		{"user_id", &got.userID},
		{"bot_id", &got.botID},
	} {
		value, isString := wireString(fields[field.key])
		if !isString || value == "" {
			return authIdentity{}, fmt.Errorf("slack: auth identity: response lacks a nonempty string %q: %w", field.key, errAuthIdentityRejected)
		}
		*field.dst = value
	}
	if got.teamID != settings.TeamID {
		return authIdentity{}, fmt.Errorf("slack: auth identity: token belongs to another workspace than %q: %w", "team_id", errAuthIdentityRejected)
	}
	if got.botID != settings.BotID {
		return authIdentity{}, fmt.Errorf("slack: auth identity: token belongs to another bot than %q: %w", "bot_id", errAuthIdentityRejected)
	}
	return got, nil
}

// decodeAuthTestObject reads exactly one JSON object whose top-level keys are
// all distinct, followed by nothing but white space.
func decodeAuthTestObject(body []byte) (map[string]json.RawMessage, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, isKey := tok.(string)
		if !isKey {
			return nil, false
		}
		if _, seen := fields[key]; seen {
			return nil, false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, false
		}
		fields[key] = value
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return fields, true
}

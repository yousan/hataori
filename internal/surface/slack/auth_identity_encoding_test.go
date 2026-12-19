package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// All changed bodies below are synthetic mutations of committed auth.test
// captures, not additional observations of Slack. Settings that contain U+FFFD
// deliberately match encoding/json's replacement, so an identity mismatch
// cannot hide a missing encoding guard.
func TestAuthIdentityEncodingRejectsCaptureMutationsBeforeConnect(t *testing.T) {
	for _, name := range authCaptures {
		t.Run(name, func(t *testing.T) {
			c := loadAuthCapture(t, name)
			for _, wire := range []struct{ name, text string }{
				{"invalid byte", "\"synthetic-secret-\xff\""},
				{"truncated UTF-8", "\"synthetic-secret-\xe3\x81\""},
				{"overlong UTF-8", "\"synthetic-secret-\xc0\xaf\""},
				{"UTF-8 surrogate", "\"synthetic-secret-\xed\xa0\x80\""},
				{"out of range UTF-8", "\"synthetic-secret-\xf4\x90\x80\x80\""},
				{"high surrogate", `"synthetic-secret-\ud800"`},
				{"low surrogate", `"synthetic-secret-\udfff"`},
				{"high then ordinary escape", `"synthetic-secret-\ud800\u0041"`},
				{"high then high", `"synthetic-secret-\ud800\udbff"`},
				{"reversed pair", `"synthetic-secret-\udc00\ud800"`},
				{"high then literal backslash", `"synthetic-secret-\ud800\\udc00"`},
			} {
				for _, location := range []string{"team_id", "user_id", "bot_id", "team", "user", "url", "extra key", "nested key", "nested value"} {
					t.Run(wire.name+"/"+location, func(t *testing.T) {
						resp := c.resp
						resp.body = authEncodingMutation(t, c.resp.body, location, wire.text)
						var normalized string
						if err := json.Unmarshal([]byte(wire.text), &normalized); err != nil {
							t.Fatalf("synthetic encoding mutation must remain JSON-decodable: %v", err)
						}
						settings := c.settings
						if location == "team_id" {
							settings.TeamID = normalized
						}
						if location == "bot_id" {
							settings.BotID = normalized
						}
						requireAuthRejected(t, location, settings, resp, errAuthIdentityRejected, "synthetic-secret-")
						_, err := verifyAuthIdentity(settings, resp)
						requireAuthEncodingRefusal(t, err)
						authCalls, connectCalls := 0, 0
						err = authenticateAndConnect(context.Background(), settings, func(context.Context) authTestResponse {
							authCalls++
							return resp
						}, func(context.Context, authIdentity) error {
							connectCalls++
							return nil
						})
						requireAuthEncodingRefusal(t, err)
						if authCalls != 1 || connectCalls != 0 {
							t.Errorf("authenticate calls = %d, connect calls = %d; want 1, 0", authCalls, connectCalls)
						}
					})
				}
			}
		})
	}
}

func requireAuthEncodingRefusal(t *testing.T, err error) {
	t.Helper()
	// Exact equality also excludes tokens, payloads and expected/received IDs
	// from both the decoder and connection diagnostics.
	if !errors.Is(err, errAuthIdentityRejected) || err.Error() != "slack: auth identity: response encoding refused: slack: auth identity rejected" {
		t.Errorf("wanted fixed redacted encoding refusal, got %v", err)
	}
}

func TestAuthIdentityEncodingPreservesCapturesAndValidUnicode(t *testing.T) {
	for _, name := range authCaptures {
		t.Run(name, func(t *testing.T) {
			c := loadAuthCapture(t, name)
			check := func(t *testing.T, settings Settings, resp authTestResponse, want authIdentity) {
				t.Helper()
				got, err := verifyAuthIdentity(settings, resp)
				if err != nil || got != want {
					t.Fatalf("identity = %+v, %v; want %+v", got, err, want)
				}
				connectCalls := 0
				err = authenticateAndConnect(context.Background(), settings, func(context.Context) authTestResponse {
					return resp
				}, func(_ context.Context, identity authIdentity) error {
					connectCalls++
					if identity != want {
						t.Errorf("connect identity = %+v; want %+v", identity, want)
					}
					return nil
				})
				if err != nil || connectCalls != 1 {
					t.Errorf("connect calls = %d, error = %v; want 1, nil", connectCalls, err)
				}
			}
			check(t, c.settings, c.resp, c.want)
			for _, wire := range []struct{ name, text, want string }{
				{"multibyte", `"synthetic-日本語-😀"`, "synthetic-日本語-😀"},
				{"paired escapes", `"synthetic-\ud83d\ude00"`, "synthetic-😀"},
				{"uppercase paired escapes", `"synthetic-\uD83D\uDE00"`, "synthetic-😀"},
				{"literal escape text", `"synthetic-\\ud800"`, `synthetic-\ud800`},
				{"literal replacement", `"synthetic-�"`, "synthetic-�"},
				{"escaped replacement", `"synthetic-\ufffd"`, "synthetic-�"},
			} {
				for _, location := range []string{"team_id", "user_id", "bot_id", "extra key", "nested key", "nested value"} {
					t.Run(wire.name+"/"+location, func(t *testing.T) {
						resp := c.resp
						resp.body = authEncodingMutation(t, c.resp.body, location, wire.text)
						settings, want := c.settings, c.want
						switch location {
						case "team_id":
							settings.TeamID, want.teamID = wire.want, wire.want
						case "user_id":
							want.userID = wire.want
						case "bot_id":
							settings.BotID, want.botID = wire.want, wire.want
						}
						check(t, settings, resp, want)
					})
				}
			}
		})
	}
}

// Insert a marker before replacing its raw JSON text, so the test never
// marshals malformed strings through encoding/json's replacement behavior.
func authEncodingMutation(t *testing.T, body []byte, location, wire string) []byte {
	t.Helper()
	const marker = "synthetic-auth-encoding-marker"
	mutated := corruptAuthBody(t, body, func(fields map[string]any) {
		switch location {
		case "extra key":
			fields[marker] = "synthetic-extra-value"
		case "nested key":
			fields["synthetic_extra"] = map[string]any{marker: "synthetic-extra-value"}
		case "nested value":
			fields["synthetic_extra"] = []any{map[string]any{"synthetic_key": marker}}
		default:
			fields[location] = marker
		}
	})
	quoted := []byte(`"` + marker + `"`)
	if bytes.Count(mutated, quoted) != 1 {
		t.Fatal("synthetic mutation marker must occur exactly once")
	}
	return bytes.Replace(mutated, quoted, []byte(wire), 1)
}

package slack

import (
	"encoding/json"
	"strings"
	"testing"
)

// These are user configuration inputs, not invented Slack service payloads.
func validSettingsInput() map[string]any {
	return map[string]any{
		"bot_token_file": "slack-bot.token",
		"app_token_file": "slack-app.token",
		"team_id":        "T_TEST",
		"bot_id":         "U_TEST",
	}
}

func encodeSettingsInput(t *testing.T, input map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDecodeSettingsValid(t *testing.T) {
	want := Settings{"slack-bot.token", "slack-app.token", "T_TEST", "U_TEST"}
	got, err := DecodeSettings(encodeSettingsInput(t, validSettingsInput()))
	if err != nil || got != want {
		t.Fatalf("DecodeSettings = %+v, %v; want %+v", got, err, want)
	}
	for _, name := range []string{"token", ".bot-token", "bot_token-2.txt", "A0", "bot..token"} {
		t.Run(name, func(t *testing.T) {
			input := validSettingsInput()
			input["bot_token_file"], input["app_token_file"] = name, name
			got, err := DecodeSettings(encodeSettingsInput(t, input))
			if err != nil || got.BotTokenFile != name || got.AppTokenFile != name {
				t.Fatalf("plain filename rejected or changed: %+v, %v", got, err)
			}
		})
	}
}

func requireSettingsError(t *testing.T, data []byte, field string) {
	t.Helper()
	got, err := DecodeSettings(data)
	if err == nil || !strings.Contains(err.Error(), field) {
		t.Fatalf("expected error naming %q, got %+v, %v", field, got, err)
	}
	if got != (Settings{}) {
		t.Fatalf("error returned partial settings: %+v", got)
	}
}

func TestDecodeSettingsRequiredFields(t *testing.T) {
	for _, key := range []string{"bot_token_file", "app_token_file", "team_id", "bot_id"} {
		t.Run(key, func(t *testing.T) {
			input := validSettingsInput()
			delete(input, key)
			requireSettingsError(t, encodeSettingsInput(t, input), key)
			for _, value := range []any{"", " \t\n", nil, true, 42, []string{"token"}, map[string]string{"token": "secret"}} {
				input[key] = value
				requireSettingsError(t, encodeSettingsInput(t, input), key)
			}
		})
	}
}

func TestDecodeSettingsUnknownAndDuplicateFields(t *testing.T) {
	for _, key := range []string{"token", "token_file", "Bot_ID", "BOT_TOKEN_FILE", "extra"} {
		t.Run(key, func(t *testing.T) {
			input := validSettingsInput()
			input[key] = "synthetic-secret-value"
			requireSettingsError(t, encodeSettingsInput(t, input), key)
		})
	}
	for _, key := range []string{"bot_token_file", "app_token_file", "team_id", "bot_id"} {
		input := encodeSettingsInput(t, validSettingsInput())
		duplicate := append(input[:len(input)-1], []byte(`,"`+key+`":"replacement"}`)...)
		requireSettingsError(t, duplicate, key)
	}
}

func TestDecodeSettingsHostileTokenNames(t *testing.T) {
	for _, key := range []string{"bot_token_file", "app_token_file"} {
		t.Run(key, func(t *testing.T) {
			for _, name := range []string{
				"/tmp/token", "../token", "..", ".", "a/../token", "a/token", "a//token", "./token", "token/",
				`..\token`, `a\token`, `C:\token`, `C:token`, `\\server\token`,
				" token", "token ", "token\t", "token\n", "token\x00", "token.", "~token", "token:stream",
				"token\u202e", "token\u200b", "token\u00a0", "tökén", "NUL", "con.txt", "COM1", "lpt9.token",
			} {
				t.Run(name, func(t *testing.T) {
					input := validSettingsInput()
					input[key] = name
					requireSettingsError(t, encodeSettingsInput(t, input), key)
				})
			}
		})
	}
}

func TestDecodeSettingsMalformedDocument(t *testing.T) {
	valid := string(encodeSettingsInput(t, validSettingsInput()))
	for _, input := range []string{"", "null", "[]", `"settings"`, "true", "{", valid[:len(valid)-1], valid + "{}", valid + " null", valid + "garbage"} {
		t.Run(input, func(t *testing.T) {
			requireSettingsError(t, []byte(input), "slack: settings:")
		})
	}
}

func TestDecodeSettingsErrorsDoNotEchoValues(t *testing.T) {
	const secret = "synthetic-secret-value"
	for _, key := range []string{"bot_token_file", "app_token_file", "team_id", "bot_id"} {
		for _, value := range []any{"../" + secret, []string{secret}, map[string]string{secret: secret}} {
			if _, ok := value.(string); ok && (key == "team_id" || key == "bot_id") {
				continue // Service identity verification belongs to the integration child.
			}
			input := validSettingsInput()
			input[key] = value
			_, err := DecodeSettings(encodeSettingsInput(t, input))
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Fatalf("expected value-free error for %s, got %v", key, err)
			}
		}
	}
	for _, input := range []string{
		`{"bot_token_file":"` + secret + `\q"}`,
		`{"bot_token_file":` + secret + `}`,
	} {
		_, err := DecodeSettings([]byte(input))
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Fatalf("malformed value escaped into error: %v", err)
		}
	}
}

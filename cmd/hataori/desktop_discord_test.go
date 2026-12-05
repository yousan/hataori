package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/surface/discord"
)

func TestDesktopDiscordConfirmationCancellationExpiryReplayAndOwner(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"confirm", "cancel-before", "cancel-after", "expired", "unverified", "wrong-account", "existing-owner", "changed-config"} {
		t.Run(action, func(t *testing.T) {
			ctx, root, state := localTaskFixture(t)
			config, _ := desktopLocalConfig()
			if action == "existing-owner" {
				var data map[string]any
				json.Unmarshal(config, &data)
				data["people"] = []any{map[string]any{"name": "local", "ids": []string{"discord:1000000000000000002"}}}
				config, _ = json.Marshal(data)
			}
			if err := os.Mkdir(filepath.Join(root, "config"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, instance.ConfigFile), config, 0600); err != nil {
				t.Fatal(err)
			}
			draft := desktopDraft{Key: desktopstate.NewLocalKey(), Text: "retain URL-free local request"}
			if err := state.PutLocalRecord(ctx, "draft", draft, false); err != nil {
				t.Fatal(err)
			}
			input, send := io.Pipe()
			receive, output := io.Pipe()
			defer send.Close()
			defer receive.Close()
			deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
			if action == "expired" {
				cancel()
				deadline, cancel = context.WithTimeout(ctx, 500*time.Millisecond)
			}
			defer cancel()
			allowProof := make(chan struct{})
			joined := make(chan struct{})
			verify := func(ctx context.Context, _ string, channel, _ string, ready func(string)) (discord.DesktopProof, error) {
				defer close(joined)
				ready("1000000000000000007")
				select {
				case <-ctx.Done():
					return discord.DesktopProof{}, ctx.Err()
				case <-allowProof:
				}
				return discord.DesktopProof{Bot: "1000000000000000007", Channel: channel, Account: discord.DesktopAccount{ID: "1000000000000000001", Name: "verified capture account"}}, nil
			}
			done := make(chan error, 1)
			go func() {
				err := desktopDiscordMain(deadline, root, input, output, verify)
				input.Close()
				output.Close()
				done <- err
			}()
			encoder := json.NewEncoder(send)
			decoder := json.NewDecoder(receive)
			if err := encoder.Encode(desktopDiscordInput{Action: "begin", Token: "inert-desktop-fixture-token", Channel: "1000000000000000005"}); err != nil {
				t.Fatal(err)
			}
			var event struct {
				Event   string                 `json:"event"`
				Nonce   string                 `json:"nonce"`
				Account discord.DesktopAccount `json:"account"`
			}
			if err := decoder.Decode(&event); err != nil || event.Event != "challenge" {
				t.Fatal("no challenge", err, event)
			}
			nonce := event.Nonce
			if action == "cancel-before" {
				send.Close()
			} else if action == "unverified" {
				encoder.Encode(desktopDiscordInput{Action: "confirm", Challenge: nonce, Account: "1000000000000000001"})
			} else {
				close(allowProof)
				if action == "existing-owner" {
					if decoder.Decode(&event) == nil {
						t.Fatal("another owner was verified for elevation")
					}
				} else {
					if err := decoder.Decode(&event); err != nil || event.Event != "verified" {
						t.Fatal("no verified account", err, event)
					}
					switch action {
					case "cancel-after":
						send.Close()
					case "expired":
						<-deadline.Done()
					case "wrong-account":
						encoder.Encode(desktopDiscordInput{Action: "confirm", Challenge: nonce, Account: "1000000000000000003"})
					default:
						if action == "changed-config" {
							os.WriteFile(filepath.Join(root, instance.ConfigFile), append(config, ' '), 0600)
						}
						encoder.Encode(desktopDiscordInput{Action: "confirm", Challenge: nonce, Account: event.Account.ID})
						if action == "confirm" {
							if err := decoder.Decode(&event); err != nil || event.Event != "saved" {
								t.Fatal("save failed", err, event)
							}
						}
					}
				}
			}
			select {
			case err := <-done:
				if action == "confirm" && err != nil {
					t.Fatal(err)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("helper did not join")
			}
			select {
			case <-joined:
			default:
				t.Fatal("gateway not joined")
			}
			record, err := state.Integration(ctx, discord.Name)
			if action != "confirm" {
				if !errors.Is(err, sql.ErrNoRows) {
					t.Fatal("cancel/expired/unverified gained authority", record, err)
				}
			} else {
				if err != nil || record.Owner != "local" || record.Account != "1000000000000000001" || state.CheckIntegration(record) != nil {
					t.Fatal("wrong persisted authority", record, err)
				}
				info, err := os.Stat(filepath.Join(root, "config", record.TokenFile))
				if err != nil || info.Mode().Perm() != 0600 {
					t.Fatal("token not private", err)
				}
				cfg, err := instance.ParseConfig(config)
				if err != nil {
					t.Fatal(err)
				}
				if err := desktopLoadDiscord(ctx, root, cfg); err != nil {
					t.Fatal(err)
				}
				if cfg.Owner != "local" || cfg.People.Owner() != "local" {
					t.Fatal("owner replaced")
				}
				if name, ok := cfg.People.Resolve("discord:" + record.Account); !ok || name != "local" {
					t.Fatal("verified association missing")
				}
				if err := desktopDiscordMain(ctx, root, io.NopCloser(&emptyReader{}), io.Discard, verify); err == nil {
					t.Fatal("replayed integration overwrote saved connection")
				}
				if err := desktopDiscordInfo(ctx, root, io.Discard); err != nil {
					t.Fatal("relaunch lost saved association", err)
				}
			}
			var retained desktopDraft
			if err := state.LocalRecord(ctx, "draft", &retained); err != nil || retained != draft {
				t.Fatal("draft changed", err)
			}
			if action != "changed-config" {
				after, _ := os.ReadFile(filepath.Join(root, instance.ConfigFile))
				if string(after) != string(config) {
					t.Fatal("base config rewritten")
				}
			}
		})
	}
}

type emptyReader struct{}

func (*emptyReader) Read([]byte) (int, error) { return 0, io.EOF }

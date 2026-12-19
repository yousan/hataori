//go:build unix

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/surface/discord"
)

// blockingStdin returns the helper's end and the parent's end of a blocking
// AF_UNIX socketpair, the descriptor Node's child_process gives a child as
// stdin with stdio 'pipe'. Unlike io.Pipe or os.Pipe, closing the helper's
// end does not wake a read already waiting on it.
func blockingStdin(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	child, parent := os.NewFile(uintptr(fds[0]), "stdin"), os.NewFile(uintptr(fds[1]), "parent")
	t.Cleanup(func() { parent.Close(); child.Close() })
	return child, parent
}

func TestDesktopDiscordExitsWhileParentKeepsStdinOpen(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"saved", "refused-before-challenge", "refused-after-verified"} {
		t.Run(mode, func(t *testing.T) {
			ctx, root, state := localTaskFixture(t)
			config, _ := desktopLocalConfig()
			if err := os.Mkdir(filepath.Join(root, "config"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, instance.ConfigFile), config, 0600); err != nil {
				t.Fatal(err)
			}
			stdin, parent := blockingStdin(t)
			receive, output := io.Pipe()
			defer receive.Close()
			verify := func(ctx context.Context, _ string, channel, _ string, ready func(string)) (discord.DesktopProof, error) {
				if mode == "refused-before-challenge" {
					return discord.DesktopProof{}, errors.New("fixture: token refused")
				}
				ready("1000000000000000007")
				return discord.DesktopProof{Bot: "1000000000000000007", Channel: channel, Account: discord.DesktopAccount{ID: "1000000000000000001", Name: "verified capture account"}}, nil
			}
			done := make(chan error, 1)
			go func() {
				err := desktopDiscordMain(ctx, root, stdin, output, verify)
				output.Close()
				done <- err
			}()
			encoder := json.NewEncoder(parent)
			if err := encoder.Encode(desktopDiscordInput{Action: "begin", Token: "inert-desktop-fixture-token", Channel: "1000000000000000005"}); err != nil {
				t.Fatal(err)
			}
			var event struct {
				Event   string                 `json:"event"`
				Nonce   string                 `json:"nonce"`
				Account discord.DesktopAccount `json:"account"`
			}
			decoder := json.NewDecoder(receive)
			if mode != "refused-before-challenge" {
				if err := decoder.Decode(&event); err != nil || event.Event != "challenge" {
					t.Fatal("no challenge", err, event)
				}
				nonce := event.Nonce
				if err := decoder.Decode(&event); err != nil || event.Event != "verified" {
					t.Fatal("no verified account", err, event)
				}
				account := event.Account.ID
				if mode == "refused-after-verified" {
					account = "1000000000000000003"
				}
				if err := encoder.Encode(desktopDiscordInput{Action: "confirm", Challenge: nonce, Account: account}); err != nil {
					t.Fatal(err)
				}
				if mode == "saved" {
					if err := decoder.Decode(&event); err != nil || event.Event != "saved" {
						t.Fatal("save failed", err, event)
					}
				}
			}
			// The parent's end stays open: the helper must return on its own.
			go io.Copy(io.Discard, receive)
			select {
			case err := <-done:
				if (mode == "saved") != (err == nil) {
					t.Fatal("unexpected outcome", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("helper still running 2 s after its result while stdin stayed open")
			}
			if mode == "saved" {
				if _, err := state.Integration(ctx, discord.Name); err != nil {
					t.Fatal("integration not saved", err)
				}
			}
		})
	}
}

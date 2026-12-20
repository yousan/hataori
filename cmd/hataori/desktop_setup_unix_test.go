//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/dashboard"
	"github.com/yousan/hataori/internal/desktopsetup"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/nativehttp"
)

// desktop setup must release the root lock and its listener when it ends,
// even while the parent keeps a blocking stdin open.
func TestDesktopSetupExitsWhileParentKeepsStdinOpen(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"cancelled", "completed"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			parentDir, err := os.MkdirTemp("/tmp", "desktop-setup-stdin-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(parentDir) })
			r, err := desktopsetup.CreateRoot(filepath.Join(parentDir, "default"))
			if err != nil {
				t.Fatal(err)
			}
			root := r.Name()
			r.Close()
			if mode == "completed" {
				// An existing valid configuration is adopted, so completing
				// setup needs no agent executable or token.
				config, _ := desktopLocalConfig()
				if err := os.Mkdir(filepath.Join(root, "config"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, instance.ConfigFile), config, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			stdin, parent := blockingStdin(t)
			receive, output := io.Pipe()
			defer receive.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				err := desktopSetupMain(ctx, root, stdin, output)
				output.Close()
				done <- err
			}()
			var event struct {
				Event   string            `json:"event"`
				Binding nativehttp.Config `json:"binding"`
			}
			decoder := json.NewDecoder(receive)
			if err := decoder.Decode(&event); err != nil || event.Event != "setup" {
				t.Fatal("no setup event", err, event)
			}
			cfg := event.Binding
			var ended time.Time
			if mode == "cancelled" {
				cancel()
				ended = time.Now()
			} else {
				client := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					return nativehttp.Dial(ctx, cfg)
				}}}
				request, _ := http.NewRequest(http.MethodPost, "http://instance/api/setup", bytes.NewReader([]byte(`{"start_at_login":true}`)))
				request.Header.Set("Origin", dashboard.NativeOrigin)
				request.Header.Set("Content-Type", "application/json")
				response, err := client.Do(request)
				if err != nil {
					t.Fatal(err)
				}
				io.Copy(io.Discard, response.Body)
				response.Body.Close()
				client.CloseIdleConnections()
				if response.StatusCode != http.StatusOK {
					t.Fatal("setup not completed", response.Status)
				}
				ended = time.Now()
				if err := decoder.Decode(&event); err != nil || event.Event != "configured" {
					t.Fatal("no configured event", err, event)
				}
			}
			go io.Copy(io.Discard, receive)
			select {
			case err := <-done:
				if mode == "cancelled" && err != context.Canceled {
					t.Fatal("cancelled setup returned", err)
				}
				if mode == "completed" && err != nil {
					t.Fatal("completed setup returned", err)
				}
			case <-time.After(time.Second):
				parent.Close()
				<-done
				t.Fatalf("desktopSetupMain still running %v after it ended while stdin stays open", time.Since(ended).Round(time.Millisecond))
			}
			lock, err := os.OpenFile(filepath.Join(root, "state", "lock"), os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				t.Fatal("setup root lock still held after return:", err)
			}
			if conn, err := nativehttp.Dial(context.Background(), cfg); err == nil {
				conn.Close()
				t.Fatal("setup listener still accepts connections after return")
			}
		})
	}
}

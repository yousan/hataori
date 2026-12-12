package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// loginRenewAge is how old the stored login may be before a confined launch
// renews it. The CLI rewrites auth.json at every login and every refresh, so
// the file's age is the age of its access token, and hataori never reads the
// file. Access tokens were seen to expire ten days after their refresh, and
// the CLI treats a login older than eight days as stale and refreshes it:
// inside the confinement it cannot, as the login is read-only there (#2197).
const loginRenewAge = 7 * 24 * time.Hour

// renewTimeout bounds one refresh; tests shorten it.
var renewTimeout = 30 * time.Second

// renewMu keeps two launches from refreshing at once: a refresh token is
// used once, and a second refresh with the same one fails.
var renewMu sync.Mutex

// renewLogin refreshes the stored login outside the confinement when it is
// old, with the CLI itself and the session environment, and checks that the
// CLI wrote it again.
func (a *Adapter) renewLogin(spec agent.Spec, auth string) error {
	renewMu.Lock()
	defer renewMu.Unlock()
	before, err := os.Stat(auth)
	if err != nil {
		return err
	}
	if time.Since(before.ModTime()) < loginRenewAge {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), renewTimeout)
	defer cancel()
	if err := a.refreshLogin(ctx, spec); err != nil {
		return fmt.Errorf("it is %d days old, and refreshing it failed: %w", int(time.Since(before.ModTime())/(24*time.Hour)), err)
	}
	after, err := os.Stat(auth)
	if err != nil || !after.Mode().IsRegular() || !after.ModTime().After(before.ModTime()) {
		return errors.New("it is old, and the CLI did not write it again when asked to refresh it")
	}
	return nil
}

// refreshLogin asks app-server for the account with a refresh first
// (account/read, refreshToken). It sends nothing else: no thread starts.
func (a *Adapter) refreshLogin(ctx context.Context, spec agent.Spec) error {
	cmd := exec.CommandContext(ctx, a.command, "app-server")
	cmd.Env = a.sessionEnv(spec)
	cmd.Dir = os.TempDir()
	cmd.WaitDelay = 2 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		// Input closed, app-server exits at once (the exit capture).
		stdin.Close()
		stop := time.AfterFunc(5*time.Second, func() { cmd.Process.Kill() })
		cmd.Wait()
		stop.Stop()
	}()
	// The context's end kills only the process started; a child of it (a
	// launcher's real binary) may keep the pipes open, so close them too, or
	// a hung refresh would block the read, and renewMu, for good.
	unblock := context.AfterFunc(ctx, func() { stdout.Close(); stdin.Close() })
	defer unblock()
	lines := bufio.NewScanner(stdout)
	lines.Buffer(make([]byte, 64*1024), 4*1024*1024)
	send := func(m map[string]any) error {
		b, _ := json.Marshal(m)
		_, err := stdin.Write(append(b, '\n'))
		return err
	}
	await := func(id int) (json.RawMessage, error) {
		for lines.Scan() {
			var m struct {
				ID     *int            `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(lines.Bytes(), &m) != nil || m.ID == nil || *m.ID != id || m.Method != "" {
				continue // notifications
			}
			if m.Error != nil {
				return nil, fmt.Errorf("app-server: %s", m.Error.Message)
			}
			return m.Result, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("app-server ended without an answer")
	}
	if err := send(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"clientInfo": map[string]any{"name": "hataori", "version": "0"}, "capabilities": map[string]any{"experimentalApi": true}}}); err != nil {
		return err
	}
	if _, err := await(1); err != nil {
		return err
	}
	if err := send(map[string]any{"method": "initialized", "params": map[string]any{}}); err != nil {
		return err
	}
	if err := send(map[string]any{"id": 2, "method": "account/read", "params": map[string]any{"refreshToken": true}}); err != nil {
		return err
	}
	result, err := await(2)
	if err != nil {
		return err
	}
	var account struct {
		Account *struct {
			Type string `json:"type"`
		} `json:"account"`
	}
	if json.Unmarshal(result, &account) != nil || account.Account == nil || account.Account.Type != "chatgpt" {
		return errors.New("app-server reports no ChatGPT account")
	}
	return nil
}

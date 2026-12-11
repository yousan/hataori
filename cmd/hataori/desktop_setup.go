package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/dashboard"
	"github.com/yousan/hataori/internal/desktopsetup"
	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/nativehttp"
	"github.com/yousan/hataori/internal/surface/discord"
	"github.com/yousan/hataori/internal/version"
	"github.com/yousan/hataori/internal/workspace"
)

func desktopAgents(look func(string) (string, error)) []desktopsetup.Agent {
	home, _ := os.UserHomeDir()
	return desktopGUIAgents(look, runtime.GOOS, home)
}

func desktopGUIAgents(look func(string) (string, error), platform, home string) []desktopsetup.Agent {
	found := []desktopsetup.Agent{}
	for _, candidate := range []struct{ name, command string }{{codex.Name, "codex"}, {claudecode.Name, "claude"}} {
		// Detection never invokes an agent or reads its login/Keychain.
		commands := []string{candidate.command}
		if platform == "darwin" {
			if candidate.name == codex.Name {
				commands = append(commands, "/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex")
				if filepath.IsAbs(home) {
					commands = append(commands, filepath.Join(home, "Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex"))
				}
			}
			commands = append(commands, "/opt/homebrew/bin/"+candidate.command, "/usr/local/bin/"+candidate.command)
			if filepath.IsAbs(home) {
				commands = append(commands, filepath.Join(home, ".local/bin", candidate.command))
			}
		}
		for _, name := range commands {
			command, err := look(name)
			if err != nil || !filepath.IsAbs(command) {
				continue
			}
			file, err := nativehttp.OpenInstalledExecutable(command)
			if err != nil {
				continue
			}
			found = append(found, desktopsetup.Agent{Name: candidate.name, Command: file.Name()})
			file.Close()
			break
		}
	}
	return found
}

var desktopID = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

func desktopValidID(value string) bool {
	if !desktopID.MatchString(value) {
		return false
	}
	_, err := strconv.ParseUint(value, 10, 64)
	return err == nil
}

func desktopBuildConfig(in desktopsetup.Input, selected desktopsetup.Agent, tokenFile string) ([]byte, error) {
	if strings.TrimSpace(in.Owner) == "" || !desktopValidID(in.OwnerID) || !desktopValidID(in.BotID) || !desktopValidID(in.Scope) || workspace.CheckAddress(in.Repository) != nil {
		return nil, errors.New("invalid first-run input")
	}
	return json.MarshalIndent(map[string]any{
		"owner": in.Owner, "people": []any{map[string]any{"name": in.Owner, "ids": []string{discord.Name + ":" + in.OwnerID}}},
		"trigger": "!hataori", "idle": "30m", "holder": instance.HolderHost,
		"scopes": []any{map[string]any{"key": in.Scope, "client": discord.Name, "enabled": true,
			"supervisor": map[string]any{"repos": []string{in.Repository}, "autonomy": instance.AutonomyWatch}}},
		"drivers":  map[string]any{discord.Name: map[string]string{"bot_id": in.BotID, "token_file": tokenFile}},
		"adapters": map[string]any{selected.Name: map[string]string{"command": selected.Command}},
	}, "", "  ")
}

func desktopValidateConfig(data []byte) error {
	cfg, err := instance.ParseConfig(data)
	if err != nil {
		return err
	}
	if len(cfg.Adapters) == 0 && (len(cfg.Scopes) != 0 || len(cfg.Drivers) != 0 || len(cfg.Forges) != 0) {
		return errors.New("agent required for an externally configured instance")
	}
	for name, settings := range cfg.Adapters {
		factory, ok := agent.Lookup(name)
		if !ok {
			return errors.New("unknown agent")
		}
		if _, err := factory(settings); err != nil {
			return err
		}
	}
	return nil
}

func desktopSetupMain(ctx context.Context, root string, input io.ReadCloser, output io.Writer) error {
	setup, err := desktopsetup.Open(root, desktopAgents(exec.LookPath), desktopBuildConfig, desktopValidateConfig)
	if err != nil {
		return err
	}
	defer setup.Close()
	id, err := desktopstate.InitializeMainIdentity(ctx, setup.Root())
	if err != nil {
		return err
	}
	cfg := nativehttp.Config{Root: setup.Root(), Instance: id, Version: version.String()}
	ln, err := nativehttp.Listen(cfg)
	if err != nil {
		return err
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		var unexpected [1]byte
		input.Read(unexpected[:])
		cancel()
	}()
	// Do not join the reader. Closing a blocking descriptor (the pipe or
	// socket a parent such as Node gives as stdin) does not interrupt a
	// read already waiting on it, so joining would hold the root lock and
	// the listener until the parent closes its end. The reader only
	// cancels a context that is already done by then.
	defer input.Close()
	go func() {
		select {
		case <-setup.Done:
			cancel()
		case <-ctx.Done():
		}
	}()
	if err := json.NewEncoder(output).Encode(map[string]any{"event": "setup", "binding": cfg}); err != nil {
		return err
	}
	if err := dashboard.ServeSetup(ctx, ln, dashboard.SetupHandler(cfg, setup)); err != nil {
		return err
	}
	select {
	case <-setup.Done:
		// No token/config body is returned to the launcher.
		return json.NewEncoder(output).Encode(map[string]any{"event": "configured", "root": cfg.Root, "instance": cfg.Instance})
	default:
		return ctx.Err()
	}
}

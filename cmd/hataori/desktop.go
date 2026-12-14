package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/surface/discord"
	"github.com/yousan/hataori/internal/version"
)

func desktopMain(ctx context.Context, args []string, input io.ReadCloser, output, stderr io.Writer) int {
	if len(args) == 0 {
		return exitUsage
	}
	if args[0] == "metadata" && len(args) == 1 {
		if json.NewEncoder(output).Encode(desktopMetadata()) != nil {
			return exitError
		}
		return 0
	}
	switch args[0] {
	case "child", "launcher", "register", "select", "start", "stop", "status", "setup", "prepare", "tasks", "discord", "discord-info", "stage", "login-install", "login-info", "launcher-status":
	default:
		return exitUsage
	}
	fs := flag.NewFlagSet("desktop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", "", "the explicitly selected private instance root")
	binary := fs.String("binary", "", "the verified immutable versioned daemon")
	selected := fs.String("version", "", "the verified bundled version")
	resources := fs.String("resources", "", "the selected matching application's resources")
	loginDir := fs.String("login-directory", "", "the user's LaunchAgents directory")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *root == "" {
		return exitUsage
	}
	if args[0] != "register" && args[0] != "select" && (*binary != "" || *selected != "") {
		return exitUsage
	}
	needsResources := args[0] == "stage" || args[0] == "prepare"
	if !needsResources && *resources != "" || needsResources && *resources == "" {
		return exitUsage
	}
	if args[0] != "login-install" && *loginDir != "" || args[0] == "login-install" && *loginDir == "" {
		return exitUsage
	}
	var err error
	if args[0] == "child" {
		// The launcher copies this process's stdout and stderr into its bounded
		// log. If the launcher ends first, a write to them must fail with EPIPE
		// instead of killing the daemon in the middle of its shutdown. Go's own
		// handler is installed for this, so programs the daemon starts still get
		// the default SIGPIPE disposition.
		signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
		if file, ok := input.(*os.File); ok {
			info, statErr := file.Stat()
			if statErr != nil || info.Mode()&os.ModeNamedPipe == 0 {
				fmt.Fprintln(stderr, "Managed daemon requires its launcher's lifetime pipe")
				return exitError
			}
		}
		err = desktopChild(ctx, *root, input, func(ctx context.Context, root string) int {
			return command(ctx, "run", []string{"--root", root, "--native"}, output, stderr)
		})
	} else if args[0] == "discord" {
		err = desktopDiscordMain(ctx, *root, input, output, discord.VerifyDesktop)
	} else if args[0] == "discord-info" {
		err = desktopDiscordInfo(ctx, *root, output)
	} else if args[0] == "tasks" {
		err = desktopTaskMain(ctx, *root, input, output)
	} else if args[0] == "prepare" {
		var selected desktopstate.Selection
		selected, err = desktopPrepare(ctx, *root, *resources)
		if err == nil {
			err = json.NewEncoder(output).Encode(selected)
		}
	} else if args[0] == "setup" {
		err = desktopSetupMain(ctx, *root, input, output)
	} else {
		var s *desktopstate.State
		s, err = desktopstate.Open(ctx, *root)
		if err == nil {
			defer s.Close()
			switch args[0] {
			case "login-info", "login-install":
				var reg desktopstate.Registration
				if args[0] == "login-info" {
					reg, err = s.ReadLogin(ctx)
				} else {
					env := map[string]string{}
					for _, key := range []string{"HOME", "USER", "LOGNAME", "PATH", "TMPDIR", "LANG", "LC_ALL"} {
						if value, ok := os.LookupEnv(key); ok {
							env[key] = value
						}
					}
					reg, err = s.InstallLogin(ctx, *loginDir, env)
				}
				if err == nil {
					err = json.NewEncoder(output).Encode(reg)
				}
			case "stage":
				var d desktopstate.Selection
				d, err = s.Stage(ctx, *resources, version.Version)
				if err == nil {
					err = json.NewEncoder(output).Encode(d)
				}
			case "register":
				err = s.Register(ctx, desktopstate.Selection{Intent: desktopstate.Stopped, Version: *selected, Binary: *binary})
			case "select":
				err = s.Select(ctx, *selected, *binary)
			case "start":
				err = s.SetIntent(ctx, desktopstate.Running)
			case "stop":
				err = s.SetIntent(ctx, desktopstate.Stopped)
			case "status":
				var d desktopstate.Selection
				d, err = s.Read(ctx)
				if err == nil {
					err = json.NewEncoder(output).Encode(d)
				}
			case "launcher-status":
				var running bool
				running, err = s.LauncherRunning()
				if err == nil {
					err = json.NewEncoder(output).Encode(struct {
						Running bool `json:"running"`
					}{running})
				}
			case "launcher":
				err = desktopLauncher(ctx, *root, s)
			default:
				return exitUsage
			}
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "Desktop operation refused:", err)
		return exitError
	}
	return 0
}

// A parent lifetime pipe binds the managed daemon to this specific launcher.
// Launcher crash/replacement ends only the daemon context, never detached
// session hosts. No saved PID, /proc lookup, signal or process-tree kill is used.
func desktopChild(parent context.Context, root string, input io.ReadCloser, run func(context.Context, string) int) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	go func() {
		var unexpected [1]byte
		input.Read(unexpected[:]) // EOF or any unexpected byte ends the lease
		cancel()
	}()
	code := run(ctx, root)
	// Do not join the reader. The launcher's pipe is a blocking descriptor, and
	// closing it does not wake a Read already waiting on it, so a join would
	// hold this process until the launcher closes its end: the launcher would
	// never see the daemon end. The reader only cancels ctx, which run no
	// longer uses, and it ends with this process.
	input.Close()
	if code != 0 {
		return errors.New("managed daemon exited unsuccessfully")
	}
	return nil
}

type desktopOwnedChild struct {
	input io.WriteCloser
	done  chan struct{}
	once  sync.Once
	err   error
}

func (c *desktopOwnedChild) Stop() error {
	c.once.Do(func() { c.err = c.input.Close() })
	return c.err
}
func (c *desktopOwnedChild) Done() <-chan struct{} { return c.done }

// desktopStartChild starts binary as the managed daemon of root, bound to a
// lifetime pipe that this launcher holds. The daemon's stdout and stderr go to
// output; its exit status goes to events.
func desktopStartChild(binary, root string, output, events io.Writer) (desktopstate.Child, error) {
	cmd := exec.Command(binary, "desktop", "child", "--root", root)
	// Inherit the explicit LaunchAgent GUI environment, including absolute
	// configured agent paths. Never query a login shell or copy credentials.
	cmd.Env = os.Environ()
	cmd.Stdout, cmd.Stderr = output, output
	// A program the daemon started could keep its output pipe open. The daemon's
	// exit must still be seen; the delay only stops copying, it kills nothing.
	cmd.WaitDelay = 5 * time.Second
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	child := &desktopOwnedChild{input: input, done: make(chan struct{})}
	if err := cmd.Start(); err != nil {
		input.Close()
		return nil, err
	}
	go func() {
		err := cmd.Wait()
		desktopLogf(events, "managed daemon ended: %s", desktopExitText(cmd, err))
		close(child.done)
	}()
	return child, nil
}

func desktopExitText(cmd *exec.Cmd, err error) string {
	if cmd.ProcessState != nil {
		text := cmd.ProcessState.String()
		if errors.Is(err, exec.ErrWaitDelay) {
			text += " (its output was still held open)"
		}
		return text
	}
	if err != nil {
		return err.Error()
	}
	return "unknown status"
}

func desktopLogf(w io.Writer, format string, args ...any) {
	fmt.Fprintf(w, "%s "+format+"\n", append([]any{time.Now().UTC().Format(time.RFC3339)}, args...)...)
}

func desktopLauncher(ctx context.Context, root string, s *desktopstate.State) error {
	lease, err := s.LockLauncher()
	if err != nil {
		return err
	}
	defer lease.Close()
	// Both logs are opened only by the launcher holding the lease, so one
	// process writes and rotates them. Neither receives tokens or terminal
	// content: only the daemon's own output and the launcher's decisions.
	events, err := s.OpenLog("launcher.log")
	if err != nil {
		return err
	}
	defer events.Close()
	output, err := s.OpenLog("daemon.log")
	if err != nil {
		desktopLogf(events, "launcher stopped: daemon log unavailable: %v", err)
		return err
	}
	defer output.Close()
	desktopLogf(events, "launcher started")
	c := &desktopstate.Controller{Read: s.Read, Launch: func(_ context.Context, d desktopstate.Selection) (desktopstate.Child, error) {
		if err := s.VerifySelection(ctx, d); err != nil {
			desktopLogf(events, "managed daemon %s not started: %v", d.Version, err)
			return nil, err
		}
		child, err := desktopStartChild(d.Binary, root, output, events)
		if err != nil {
			desktopLogf(events, "managed daemon %s not started: %v", d.Version, err)
			return nil, err
		}
		desktopLogf(events, "managed daemon %s started", d.Version)
		return child, nil
	}}
	return desktopSupervise(ctx, c, events, time.Second)
}

// desktopSupervise runs the launcher's serial loop and records in events why
// it ends, including the reason it stops restarting the daemon.
func desktopSupervise(ctx context.Context, c *desktopstate.Controller, events io.Writer, every time.Duration) (err error) {
	defer func() {
		joinCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err = errors.Join(err, c.Close(joinCtx))
		if err != nil {
			desktopLogf(events, "launcher stopped: %v", err)
		} else {
			desktopLogf(events, "launcher stopped")
		}
	}()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if err := c.Tick(ctx); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

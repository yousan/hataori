package claudecode

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/host"
)

// Name is the name the adapter is registered under.
const Name = "claude-code"

// Config is the adapter's section of the instance's config.
type Config struct {
	// Command is the CLI to run; "claude" on the PATH by default.
	Command string `json:"command"`
	// Hataori is the hataori binary the hooks run; this binary by default.
	Hataori string `json:"hataori"`
	// HookTimeout bounds how long a hook that waits for an answer (a
	// question, an approval) waits, as a Go duration; 24h by default.
	HookTimeout string `json:"hook_timeout"`
	// InputTimeout bounds how long input may go unreported by the CLI's
	// UserPromptSubmit hook before it counts as not delivered; 30s by default.
	InputTimeout string `json:"input_timeout"`
	// PassEnv names variables of the daemon's environment to pass on
	// besides the fixed list, for example an API key the CLI logs in with.
	PassEnv []string `json:"pass_env"`
}

// Adapter runs Claude Code.
type Adapter struct {
	command      string
	hataori      string
	hookTimeout  time.Duration
	inputTimeout time.Duration
	passEnv      []string

	environ func() []string // the daemon's environment; os.Environ unless a test sets it

	reportVersion *agent.ObservedCLIVersion
}

var _ agent.Adapter = (*Adapter)(nil)

// CheckConfined accepts every model and effort: the CLI launch confines its
// tools and inputs independently of these choices.
func (*Adapter) CheckConfined(model, effort string) error { return nil }

// New makes the adapter from its config section (JSON; may be empty).
func New(settings []byte) (agent.Adapter, error) {
	var c Config
	if len(bytes.TrimSpace(settings)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(settings))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			return nil, fmt.Errorf("%s: config: %w", Name, err)
		}
	}
	a := &Adapter{command: strings.TrimSpace(c.Command), hataori: strings.TrimSpace(c.Hataori),
		hookTimeout: 24 * time.Hour, passEnv: c.PassEnv, environ: os.Environ, reportVersion: new(agent.ObservedCLIVersion)}
	if a.command == "" {
		a.command = "claude"
	}
	if a.hataori == "" {
		exe, err := os.Executable()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", Name, err)
		}
		a.hataori = exe
	}
	if t := strings.TrimSpace(c.InputTimeout); t != "" {
		d, err := time.ParseDuration(t)
		if err != nil || d < time.Second {
			return nil, fmt.Errorf("%s: config: input_timeout %q is not a duration of a second or more", Name, t)
		}
		a.inputTimeout = d
	}
	if t := strings.TrimSpace(c.HookTimeout); t != "" {
		d, err := time.ParseDuration(t)
		if err != nil || d < time.Second {
			return nil, fmt.Errorf("%s: config: hook_timeout %q is not a duration of a second or more", Name, t)
		}
		a.hookTimeout = d
	}
	return a, nil
}

// Files Launch asks the host to write into the session's state directory.
const (
	SettingsFile     = "claude-settings.json"
	InstructionsFile = "claude-instructions.md"
	MCPConfigFile    = "claude-mcp.json" // a confined session's only MCP servers
)

// ConfinedTools are the built-in tools a confined session keeps: those that
// read files, which --restricted confines to the working directory. The
// flags of Launch are the ones checked against Claude Code 2.1.327 with the
// file tools that write too (design, Appendix B, "Confining a supervisor
// session"); that this shorter list leaves no tool that writes was checked
// against 2.1.332 (there, "No built-in tool that writes").
const ConfinedTools = "Read,Glob,Grep"

// ConfinedEnv is added to a confined session's environment, so that what
// the session can write in its own directory reaches nothing: no CLAUDE.md
// files, no automatic memory and no claude.ai connectors, as the real
// checks run the CLI, and no git repository, since a .git it wrote there
// could name commands that git runs, as the CLI's own look at the
// directory at its start would.
var ConfinedEnv = []string{"CLAUDE_CODE_DISABLE_CLAUDE_MDS=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1",
	"ENABLE_CLAUDEAI_MCP_SERVERS=false", "GIT_DIR=/dev/null"}

// baseEnv is the fixed list of variables passed from the daemon's
// environment. Nothing else is, unless the config's pass_env names it.
var baseEnv = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LC_ALL", "LC_CTYPE",
	"TZ", "TMPDIR", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR"}

// Launch returns the interactive CLI on a terminal, with the hooks of this
// session registered by --settings. A new session gets a fresh
// --session-id; a resumed one --resume. Permission requests are answered
// by the hooks, so the CLI never runs in its bypass mode.
func (a *Adapter) Launch(spec agent.Spec) (agent.Launch, error) {
	// The CLI runs in the workspace, so a relative path would point there.
	if !filepath.IsAbs(spec.StateDir) {
		return agent.Launch{}, fmt.Errorf("%s: state directory %q is not an absolute path", Name, spec.StateDir)
	}
	settings, err := a.settings(spec)
	if err != nil {
		return agent.Launch{}, err
	}
	files := map[string][]byte{SettingsFile: settings}
	argv := []string{a.command, "--settings", stateFile(spec, SettingsFile), "--permission-mode", "default"}
	if spec.ResumeID != "" {
		argv = append(argv, "--resume", spec.ResumeID)
	} else {
		argv = append(argv, "--session-id", newUUID())
	}
	if spec.Model != "" {
		argv = append(argv, "--model", spec.Model)
	}
	if spec.Effort != "" {
		argv = append(argv, "--effort", spec.Effort)
	}
	instructions := spec.Instructions
	if spec.Confine != nil {
		// First: what follows may end in a person's file, or in a block of
		// code that it left open.
		instructions = strings.TrimSpace(atSignNote + "\n\n" + instructions)
	}
	if instructions != "" {
		files[InstructionsFile] = []byte(instructions)
		argv = append(argv, "--append-system-prompt-file", stateFile(spec, InstructionsFile))
	}
	// Here, where the workspace is: its folder-trust dialog no longer says
	// what trusting it loads (found.go).
	l := agent.Launch{Argv: argv, Env: a.env(spec), Terminal: true, Files: files, Found: findLoads(spec.Dir)}
	if spec.NoProjectSettings && spec.Confine == nil {
		// The project's and the local settings stay out, with their hooks:
		// every launch of the spec, a --resume too (#590).
		l.Argv = append(l.Argv, "--setting-sources", "user")
		l.NoProjectSettings = true
	}
	if spec.Confine != nil {
		// The flags belong to each launch: a --resume without them has a
		// shell again (Appendix B), so every launch of the spec has them.
		mcp, err := mcpConfig(spec)
		if err != nil {
			return agent.Launch{}, err
		}
		files[MCPConfigFile] = mcp
		// --setting-sources user: the project's and the local settings are
		// files in its own directory, which it can write; they stay out by
		// the flag, not only by --restricted.
		l.Argv = append(l.Argv, "--restricted", "--strict-mcp-config", "--mcp-config", stateFile(spec, MCPConfigFile),
			"--tools", ConfinedTools, "--setting-sources", "user")
		l.Env = append(l.Env, ConfinedEnv...)
		l.Confined = true
		l.NoMentions = true   // pasteText
		l.NoWriteTools = true // ConfinedTools
		l.NoCommands = true   // pasteText
	}
	return l, nil
}

// mcpConfig is the file given with --mcp-config: the spec's servers, each
// on stdio, and those that report with what they hand to the session's
// host (mcpwait.go).
func mcpConfig(spec agent.Spec) ([]byte, error) {
	type server struct {
		Type    string            `json:"type"`
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env,omitempty"`
	}
	all := map[string]server{}
	for _, s := range spec.Confine.MCP {
		if s.Name == "" || len(s.Argv) == 0 {
			return nil, fmt.Errorf("%s: an MCP server needs a name and a command", Name)
		}
		if _, dup := all[s.Name]; dup {
			return nil, fmt.Errorf("%s: MCP server %q is named twice", Name, s.Name)
		}
		v := server{Type: "stdio", Command: s.Argv[0], Args: append([]string{}, s.Argv[1:]...)}
		env := s.Env
		if s.Reports {
			env = append(slices.Clone(env), host.HookEnv(spec.StateDir), agent.MCPReportEnv+"="+mcpReport(s.Name))
		}
		for _, kv := range env {
			k, val, ok := strings.Cut(kv, "=")
			if !ok || k == "" {
				return nil, fmt.Errorf("%s: MCP server %q: %q is not NAME=value", Name, s.Name, kv)
			}
			if v.Env == nil {
				v.Env = map[string]string{}
			}
			v.Env[k] = val
		}
		all[s.Name] = v
	}
	return json.MarshalIndent(map[string]any{"mcpServers": all}, "", "  ")
}

func stateFile(spec agent.Spec, name string) string {
	return strings.TrimSuffix(spec.StateDir, "/") + "/" + name
}

// env builds the CLI's environment from the fixed list, the config's
// pass_env, a terminal type and where the hooks find the host.
func (a *Adapter) env(spec agent.Spec) []string {
	return append(a.loginEnv(spec), host.HookEnv(spec.StateDir))
}

// loginEnv is baseEnv with the configuration directory of a session started
// from spec, which holds its login.
func (a *Adapter) loginEnv(spec agent.Spec) []string {
	env := a.baseEnv()
	if spec.ConfigDirDefault {
		// Setting CLAUDE_CONFIG_DIR even to HOME/.claude moves the CLI's
		// global config file. Preserve the window's unset variable, and its
		// home when recorded, instead of inheriting the daemon's override.
		env = slices.DeleteFunc(env, func(kv string) bool {
			return strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") ||
				filepath.IsAbs(spec.ConfigDir) && strings.HasPrefix(kv, "HOME=")
		})
		if filepath.IsAbs(spec.ConfigDir) {
			env = append(env, "HOME="+filepath.Dir(spec.ConfigDir))
		}
	} else if spec.ConfigDir != "" {
		// The configuration directory the session ran with, such as the one
		// of a window it was taken in from: instead of the daemon's.
		env = slices.DeleteFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") })
		env = append(env, "CLAUDE_CONFIG_DIR="+spec.ConfigDir)
	}
	return env
}

var _ agent.LoginDirs = (*Adapter)(nil)

// LoginDir is spec's configuration directory, and "" when that is the one
// baseEnv has: CLAUDE_CONFIG_DIR, or .claude under HOME when it is not set.
// Observed with 2.1.331 on Linux: the CLI reads the same login from
// ~/.claude whether or not CLAUDE_CONFIG_DIR names it. On macOS, where it
// keeps the login in the keychain, that was not observed, so there the two
// are told apart, and so are two spellings of one directory: a login in one
// is never taken for one in the other.
func (a *Adapter) LoginDir(spec agent.Spec) string {
	if spec.ConfigDir == "" {
		return ""
	}
	clean := filepath.Clean
	if runtime.GOOS == "darwin" {
		clean = func(p string) string { return p }
	}
	var home, own string
	for _, kv := range a.baseEnv() {
		if v, ok := strings.CutPrefix(kv, "HOME="); ok {
			home = v
		}
		if v, ok := strings.CutPrefix(kv, "CLAUDE_CONFIG_DIR="); ok {
			own = v
		}
	}
	if own == "" && home != "" && runtime.GOOS != "darwin" {
		own = filepath.Join(home, ".claude")
	}
	if own != "" && clean(own) == clean(spec.ConfigDir) {
		return ""
	}
	return clean(spec.ConfigDir)
}

// baseEnv is the environment without the hooks' variable: the fixed list,
// pass_env, and a terminal type.
func (a *Adapter) baseEnv() []string {
	allowed := map[string]bool{}
	for _, k := range append(append([]string{}, baseEnv...), a.passEnv...) {
		allowed[k] = true
	}
	var env []string
	for _, kv := range a.environ() {
		k, _, _ := strings.Cut(kv, "=")
		if allowed[k] {
			env = append(env, kv)
		}
	}
	return append(env, "TERM=xterm-256color")
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Probe reports the installed version and whether the CLI is logged in, in
// the configuration directory of a session started from spec. It runs only `--version` and `auth status`, which read and change nothing.
//
// auth status runs with --setting-sources user: the env block of the
// project's and the local settings in its working directory can choose the
// login kind, and that directory is the system temp directory, which others
// can write, not the session's workspace (#2046).
func (a *Adapter) Probe(ctx context.Context, spec agent.Spec) (agent.Health, error) {
	var h agent.Health
	out, err := a.run(ctx, spec, "--version")
	if err != nil {
		h.Unknown = !errors.Is(err, exec.ErrNotFound) && !errors.Is(err, os.ErrNotExist)
		h.Detail = "not installed: " + err.Error()
		return h, nil
	}
	h.Installed = true
	h.Version, _, _ = strings.Cut(strings.TrimSpace(string(out)), " ")
	out, err = a.run(ctx, spec, probeStatusArgs...)
	loggedIn, jerr := ParseStatus(out)
	if jerr != nil {
		h.Unknown = true
		if err == nil {
			err = jerr
		}
		h.Detail = "auth status: " + err.Error()
		return h, nil
	}
	h.SharedLogin = err == nil && SharedLogin(out)
	h.LoggedIn = loggedIn
	h.Unknown = ctx.Err() != nil
	if !loggedIn {
		h.Detail = "not logged in"
	}
	return h, nil
}

var _ agent.Advisor = (*Adapter)(nil)

// Advice says how to install Claude Code, or how to log it in: its first
// opening asks for a theme and for a login, and no session gets past it.
func (a *Adapter) Advice(h agent.Health) string {
	if !h.Installed {
		return fmt.Sprintf("the command %s was not found: install Claude Code so that this command is on the PATH of the user that runs hataori, "+
			"or set adapters.%s.command to the program's full path; then start hataori again", a.command, Name)
	}
	return fmt.Sprintf("Claude Code is not logged in: open %s once in a terminal on this machine, as the user that runs hataori, and finish its first-run setup and login", a.command)
}

// probeStatusArgs are the arguments of Probe's login check: auth status
// with the user's settings only.
var probeStatusArgs = []string{"--setting-sources", "user", "auth", "status"}

func (a *Adapter) run(ctx context.Context, spec agent.Spec, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.command, args...)
	cmd.Env = a.loginEnv(spec)
	cmd.Dir = os.TempDir()
	out, err := cmd.Output()
	if err == nil && len(args) == 1 && args[0] == "--version" {
		version, _, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
		a.reportVersion.Store(version)
	}
	return out, err
}

// ForWorker excludes ambient pass_env credentials from both probes and launches.
func (a *Adapter) ForWorker() agent.Adapter {
	copy := *a
	copy.passEnv = nil
	return &copy
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/surface/discord"
)

const (
	initTestToken = "a-token-nobody-may-see"
	// From the captures: the bot, its owner, and the channels used here.
	initTestBot, initTestOwner = "1000000000000000010", "1000000000000000001"
	initTestChannel            = "1000000000000000020"
)

// initDiscord answers with the responses captured for the discord package. A
// test changes them through edit, which it may set while a setup runs.
type initDiscord struct {
	mu     sync.Mutex
	edit   func(path string, body any) any
	others int // requests that were not a GET
	url    string
}

func (d *initDiscord) set(edit func(path string, body any) any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.edit = edit
}

func newInitDiscord(t *testing.T) *initDiscord {
	t.Helper()
	type capture struct {
		Request struct{ Path string }
		Status  int
		Body    json.RawMessage
	}
	files, err := filepath.Glob("../../internal/surface/discord/testdata/v10/init/*.json")
	if err != nil || len(files) == 0 {
		t.Fatal("no captures", err)
	}
	byPath, refused := map[string]capture{}, capture{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var c capture
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		if c.Status == http.StatusUnauthorized {
			refused = c
		} else {
			byPath[c.Request.Path] = c
		}
	}
	d := &initDiscord{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		if r.Method != http.MethodGet {
			d.others++
		}
		c, ok := byPath[r.URL.RequestURI()]
		if r.Header.Get("Authorization") != "Bot "+initTestToken {
			c, ok = refused, true
		}
		if !ok {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		var body any
		json.Unmarshal(c.Body, &body)
		if d.edit != nil {
			body = d.edit(r.URL.Path, body)
		}
		w.WriteHeader(c.Status)
		json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(func() {
		srv.Close()
		if d.others != 0 {
			t.Errorf("%d requests to Discord were not reads", d.others)
		}
	})
	d.url = srv.URL
	return d
}

// initAgentsOn puts command line tools on a PATH of their own that answer as
// the captured ones did: "in" is logged in, "out" is not, "" is not there. A
// claude that is "new" is logged in, as with a key in the user's settings, and
// was never opened.
func initAgentsOn(t *testing.T, claude, codexState string) {
	t.Helper()
	bin := t.TempDir()
	write := func(name, script string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	if claude != "new" {
		openClaude(t)
	}
	captures, err := filepath.Abs("../../internal/agent")
	if err != nil {
		t.Fatal(err)
	}
	if claude != "" {
		status := "2.1.322/probe/auth-status-logged-in.json"
		exit := "0"
		if claude == "out" {
			status, exit = "2.1.322/login/status-before.json", "1"
		}
		write("claude", `if [ "$1" = --version ]; then echo "2.1.322 (Claude Code)"; exit 0; fi
cat '`+filepath.Join(captures, "claudecode/testdata", status)+`'; exit `+exit+"\n")
	}
	if codexState != "" {
		answer := `cat '` + filepath.Join(captures, "codex/testdata/0.163.0/login-status/subscription.txt") + `' >&2; exit 0`
		if codexState == "out" {
			answer = `echo "Not logged in" >&2; exit 1`
		}
		write("codex", `if [ "$1" = --version ]; then echo "codex-cli 0.163.0"; exit 0; fi`+"\n"+answer+"\n")
	}
	for _, tool := range []string{"git", "sh", "cat"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
}

// openClaude leaves what the CLI does once a person finished its setup.
func openClaude(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), ".claude.json"), []byte(`{"hasCompletedOnboarding": true}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// person is somebody at a terminal who runs `hataori init`.
type person struct {
	t      *testing.T
	pty    *os.File
	mu     sync.Mutex
	screen bytes.Buffer
	seen   int
	cancel context.CancelFunc
	exit   chan int
}

func startInit(t *testing.T, d *initDiscord, args ...string) *person {
	t.Helper()
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &person{t: t, pty: ptmx, cancel: cancel, exit: make(chan int, 1)}
	t.Cleanup(func() { cancel(); ptmx.Close(); tty.Close() })
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := ptmx.Read(b)
			p.mu.Lock()
			p.screen.Write(b[:n])
			p.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	s := &setup{in: tty, out: tty, interactive: true, getenv: func(string) string { return "" }, discordURL: d.url}
	go func() { p.exit <- s.main(ctx, args, tty) }()
	return p
}

func (p *person) text() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.screen.String()
}

// sees waits for text after what was seen before.
func (p *person) sees(text string) {
	p.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		all := p.text()
		if i := strings.Index(all[p.seen:], text); i >= 0 {
			p.seen += i + len(text)
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("never saw %q; the terminal shows:\n%s", text, all)
		}
	}
}

func (p *person) types(line string) {
	p.t.Helper()
	if _, err := p.pty.Write([]byte(line + "\n")); err != nil {
		p.t.Fatal(err)
	}
}

func (p *person) answers(prompt, line string) {
	p.t.Helper()
	p.sees(prompt)
	p.types(line)
}

func (p *person) exits(want int) {
	p.t.Helper()
	select {
	case got := <-p.exit:
		if got != want {
			p.t.Fatalf("exit %d, want %d; the terminal shows:\n%s", got, want, p.text())
		}
	case <-time.After(30 * time.Second):
		p.t.Fatalf("does not end; the terminal shows:\n%s", p.text())
	}
}

// filesUnder is every file below dir, with its mode and content.
func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := e.Info()
		if err != nil {
			return err
		}
		var b []byte
		if !e.IsDir() {
			if b, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		rel, _ := filepath.Rel(dir, path)
		out[rel] = st.Mode().String() + " " + string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func editObject(path string, change func(m map[string]any)) func(string, any) any {
	return func(p string, body any) any {
		if p == path {
			change(body.(map[string]any))
		}
		return body
	}
}

// The whole of it, with every hurdle Discord can put in the way, and then
// what `hataori run` makes of the result.
func TestInitFromNothing(t *testing.T) {
	d := newInitDiscord(t)
	initAgentsOn(t, "in", "in")
	repo := bareRepo(t)
	t.Chdir(t.TempDir())
	if out, err := exec.Command("sh", "-c", "git init -q && git remote add origin '"+repo+"'").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	root := filepath.Join(t.TempDir(), "my instance")

	const app = "/applications/@me"
	d.set(editObject(app, func(m map[string]any) { m["flags"] = 0 }))
	p := startInit(t, d, "--root", root)
	p.answers("it does not show): ", "not-the-token")
	p.sees("Discord does not accept")
	p.answers("it does not show): ", initTestToken)
	p.sees("The bot is name-1.")
	p.sees("https://discord.com/developers/applications/" + initTestBot + "/bot")
	p.sees("Message Content Intent")
	d.set(func(path string, body any) any {
		if path == "/users/@me/guilds" {
			return []any{}
		}
		return body
	})
	p.types("")
	p.sees("not in a server")
	p.sees("https://discord.com/oauth2/authorize?client_id=" + initTestBot)
	// Joined, but the bot may not open threads in the second channel.
	d.set(func(path string, body any) any {
		list, _ := body.([]any)
		for _, v := range list {
			if m := v.(map[string]any); m["id"] == initTestChannel {
				m["permission_overwrites"] = []any{map[string]any{"id": initTestBot, "type": 1, "allow": "0", "deny": "34359738368"}}
			}
		}
		return body
	})
	p.types("")
	p.sees("2) name-11")
	p.answers("Number (1-2", "1") // the wrong one, and back
	p.sees("Which channel in ")
	p.answers("b to go back to the servers): ", "b")
	p.sees("2) name-11")
	p.answers("Number (1-2", "2")
	p.sees("Which channel in name-11 ")
	p.sees("2) #name-9")
	p.answers("Number (1-5", "2")
	p.sees("In #name-9 the bot lacks: Create Public Threads.")
	// Allowed in the channel, but now a role takes another one in the whole server.
	d.set(func(path string, body any) any {
		if path == "/users/@me/guilds" {
			for _, v := range body.([]any) {
				v.(map[string]any)["permissions"] = "2248473465835009" // the captured ones without Add Reactions
			}
		}
		return body
	})
	p.types("")
	p.sees("In #name-9 the bot lacks: Add Reactions.")
	d.set(nil)
	p.types("")
	p.sees("has all the permissions")
	p.answers("Address (Enter for "+repo+"): ", "https://me:hunter2@example.com/o/r.git")
	p.sees("password in it")
	p.answers("Address (Enter for "+repo+"): ", "")
	p.sees("Git can read it.")
	p.sees("2) Codex")
	if _, err := os.Lstat(root); err == nil {
		t.Error("something was written before the last answer")
	}
	p.answers("Number (1-2): ", "1")
	p.sees("hataori run --root '" + root + "'")
	p.sees("in #name-9 on Discord, as name-2:")
	p.sees("@name-1 Read the README and summarise what this project does.")
	p.exits(0)
	if strings.Contains(p.text(), initTestToken) {
		t.Error("the terminal shows the token")
	}

	cfg, drivers, err := loadSetup(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OldForm {
		t.Error("the first line of hataori run would be a warning about the config's old form")
	}
	if len(cfg.Scopes) != 1 || cfg.Scopes[0].Key != initTestChannel || cfg.Scopes[0].Repo != repo || !cfg.Scopes[0].Enabled {
		t.Errorf("scopes %+v", cfg.Scopes)
	}
	if name, ok := cfg.People.Resolve("discord:" + initTestOwner); !ok || name != cfg.Owner || name != "name-2" {
		t.Errorf("the person who set it up is %q, %v; want the owner, by the name on Discord", name, ok)
	}
	if _, bot, ok := discord.InspectDriver(drivers[discord.Name]); !ok || bot != initTestBot {
		t.Errorf("the driver runs as %q, %v", bot, ok)
	}
	files := filesUnder(t, root)
	if len(files) != 4 || !strings.HasPrefix(files["."], "drwx------") || !strings.HasPrefix(files["config"], "drwx------") ||
		!strings.HasPrefix(files[instance.ConfigFile], "-rw-------") || files["config/discord-token"] != "-rw------- "+initTestToken+"\n" {
		t.Errorf("files: %q", files)
	}
	// `hataori run` opens the instance this way.
	in, err := instance.Open(root)
	if err != nil {
		t.Fatalf("hataori run would refuse this: %v", err)
	}
	in.Close()

	// Once more: nothing is asked, and nothing changes.
	before := filesUnder(t, root)
	p = startInit(t, d, "--root", root)
	p.sees("set up already")
	p.exits(exitError)
	sameTree(t, before, filesUnder(t, root))
}

func sameTree(t *testing.T, before, after map[string]string) {
	t.Helper()
	for name, v := range before {
		if after[name] != v {
			t.Errorf("%s changed", name)
		}
	}
	if len(before) != len(after) {
		t.Errorf("%d files before, %d after", len(before), len(after))
	}
}

// Ctrl-C reaches the command as the end of its context, also while it hides
// what is typed; an end of input is somebody pressing Ctrl-D.
func TestInitStoppedLeavesNothing(t *testing.T) {
	initAgentsOn(t, "in", "")
	d := newInitDiscord(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "instance")

	p := startInit(t, d, "--root", root)
	p.sees("it does not show): ")
	time.Sleep(50 * time.Millisecond) // until the terminal hides
	p.cancel()
	p.sees("nothing was written")
	p.exits(exitError)
	p.types("shown again")
	p.sees("shown again")

	p = startInit(t, d, "--root", root)
	p.answers("it does not show): ", initTestToken)
	p.sees("Number (1-2")
	p.pty.Write([]byte{4})
	p.sees("nothing was written")
	p.exits(exitError)
	if files := filesUnder(t, parent); len(files) != 1 {
		t.Errorf("left behind: %q", files)
	}
}

// onWrite calls itself with what is written.
type onWrite func(string)

func (f onWrite) Write(b []byte) (int, error) { f(string(b)); return len(b), nil }

// The terminal hides input before the prompt is there to be answered, and
// shows it again for good once the setup is stopped.
func TestHiddenBeforeThePrompt(t *testing.T) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ptmx.Close()
	defer tty.Close()
	shows := func() bool {
		state, err := unix.IoctlGetTermios(int(tty.Fd()), getTermios)
		if err != nil {
			t.Fatal(err)
		}
		return state.Lflag&unix.ECHO != 0
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := &setup{in: tty, interactive: true, out: onWrite(func(text string) {
		if text == "Token: " {
			if shows() {
				t.Error("input shows when the prompt is printed")
			}
			cancel()
		}
	})}
	if _, err := s.read(ctx, "Token: ", true); !errors.Is(err, errStopped) {
		t.Errorf("read = %v", err)
	}
	for range 20 {
		if !shows() {
			t.Fatal("the terminal still hides input after the setup was stopped")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A setup ended by a signal, with a token pasted and Enter not pressed yet,
// leaves nothing of it for the shell that has the terminal next.
func TestStoppedHiddenInputIsDropped(t *testing.T) {
	if os.Getenv("HATAORI_TEST_HIDDEN_READ") != "" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		defer stop()
		s := &setup{in: os.Stdin, out: os.Stdout, interactive: true}
		s.read(ctx, "Token: ", true)
		os.Exit(0)
	}
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ptmx.Close()
	defer tty.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestStoppedHiddenInputIsDropped$")
	cmd.Env = append(os.Environ(), "HATAORI_TEST_HIDDEN_READ=1")
	cmd.Stdin, cmd.Stdout = tty, tty
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	var screen []byte
	for b := make([]byte, 256); !bytes.Contains(screen, []byte("Token: ")); {
		n, err := ptmx.Read(b)
		if err != nil {
			t.Fatal(err)
		}
		screen = append(screen, b[:n]...)
	}
	ptmx.Write([]byte("placeholder"))
	time.Sleep(100 * time.Millisecond) // until the terminal has it
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	ptmx.Write([]byte("next\n"))
	b := make([]byte, 256)
	n, err := tty.Read(b)
	if err != nil || string(b[:n]) != "next\n" {
		t.Errorf("the shell reads %q, %v", b[:n], err)
	}
}

// Claude Code can be logged in and still wait at its first-run setup, where
// no thread gets past it.
func TestInitWaitsForTheFirstOpening(t *testing.T) {
	const unopened = "Claude Code has not been opened on this machine yet. In another terminal, run claude once and finish its setup and login."
	d := newInitDiscord(t)
	repo := bareRepo(t)
	args := []string{"--channel", initTestChannel, "--repo", repo, "--root"}

	initAgentsOn(t, "new", "out") // about Codex nothing is asked once Claude Code is ready
	p := startInit(t, d, append(args, filepath.Join(t.TempDir(), "a"))...)
	p.answers("it does not show): ", initTestToken)
	p.sees(unopened)
	p.answers("Press Enter when it is done: ", "")
	p.sees(unopened) // it was not done
	openClaude(t)
	p.answers("Press Enter when it is done: ", "")
	p.sees("Claude Code is installed and logged in.")
	p.exits(0)

	// With Codex ready, the person may go on without Claude Code.
	initAgentsOn(t, "new", "in")
	root := filepath.Join(t.TempDir(), "b")
	p = startInit(t, d, append(args, root)...)
	p.answers("it does not show): ", initTestToken)
	p.sees("Codex is installed and logged in.")
	p.sees(unopened)
	p.answers("Press Enter to use Codex, or type r to look again: ", "r")
	p.sees(unopened)
	p.answers("Press Enter to use Codex, or type r to look again: ", "")
	p.exits(0)
	cfg, _, err := loadSetup(root)
	if err != nil || cfg.Scopes[0].Agent != "codex" {
		t.Errorf("%+v, %v", cfg, err)
	}

	// A check of a setup with Claude Code says it too.
	initAgentsOn(t, "in", "")
	root = filepath.Join(t.TempDir(), "c")
	if code, out := runInit(t, d, map[string]string{initTokenEnv: initTestToken}, append(args, root)...); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	initAgentsOn(t, "new", "")
	if code, out := runInit(t, d, nil, "--check", "--root", root); code != exitError || !strings.Contains(out, "FIX  "+unopened) {
		t.Errorf("exit %d\n%s", code, out)
	}
}

// runInit is `hataori init` where nobody can be asked.
func runInit(t *testing.T, d *initDiscord, env map[string]string, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	s := &setup{out: &out, getenv: func(k string) string { return env[k] }, discordURL: d.url}
	code := s.main(context.Background(), args, &out)
	if strings.Contains(out.String(), initTestToken) {
		t.Errorf("the output shows the token:\n%s", out.String())
	}
	return code, out.String()
}

func TestInitWithoutTerminal(t *testing.T) {
	d := newInitDiscord(t)
	initAgentsOn(t, "out", "in")
	repo := bareRepo(t)
	parent := t.TempDir()
	root := filepath.Join(parent, "instance")
	env := map[string]string{initTokenEnv: initTestToken}

	code, out := runInit(t, d, nil, "--root", root)
	for _, want := range []string{initTokenEnv, "--channel", "--repo", "not a terminal"} {
		if code != exitError || !strings.Contains(out, want) {
			t.Errorf("exit %d, and no %q in:\n%s", code, want, out)
		}
	}
	// A token given as an argument is not repeated.
	if code, _ := runInit(t, d, env, initTestToken); code != exitUsage {
		t.Errorf("an argument: exit %d", code)
	}
	code, out = runInit(t, d, env, "--root", root, "--channel", initTestChannel, "--repo", repo, "--agent", "claude-code")
	if code != exitError || !strings.Contains(out, "claude auth login") {
		t.Errorf("an agent without a login: exit %d\n%s", code, out)
	}
	code, out = runInit(t, d, env, "--root", root, "--channel", initTestChannel, "--repo", repo+".none")
	if code != exitError || !strings.Contains(out, "Git cannot read") {
		t.Errorf("a repository that is not there: exit %d\n%s", code, out)
	}
	if files := filesUnder(t, parent); len(files) != 1 {
		t.Errorf("left behind: %q", files)
	}

	code, out = runInit(t, d, env, "--root", root, "--channel", initTestChannel, "--repo", repo)
	if code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	cfg, _, err := loadSetup(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Adapters["codex"]; !ok || len(cfg.Adapters) != 1 || cfg.Scopes[0].Agent != "codex" {
		t.Errorf("adapters %v, scope %+v; want Codex, the one that is logged in", cfg.Adapters, cfg.Scopes[0])
	}
}

func TestInitKeepsAnotherToken(t *testing.T) {
	d := newInitDiscord(t)
	initAgentsOn(t, "in", "")
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "config"), 0o700)
	os.WriteFile(filepath.Join(root, "config", initTokenFile), []byte("another"), 0o600)
	before := filesUnder(t, root)
	code, out := runInit(t, d, map[string]string{initTokenEnv: initTestToken}, "--root", root, "--channel", initTestChannel, "--repo", bareRepo(t))
	if code != exitError || !strings.Contains(out, "not overwritten") {
		t.Errorf("exit %d\n%s", code, out)
	}
	sameTree(t, before, filesUnder(t, root))
}

// An error halfway takes away what was made, and nothing that was there.
func TestWriteInitialTakesItsFilesBack(t *testing.T) {
	root := t.TempDir()
	config, err := initConfig(discord.Person{ID: initTestOwner, Name: ": "}, initTestBot, initTestChannel, "https://example.com/o/r.git", initAgents[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := writeInitial(t.Context(), root, bytes.Replace(config, []byte(`"claude-code"`), []byte(`"no-such-agent"`), 1), "t"); err == nil {
		t.Fatal("a config that hataori run refuses was kept")
	}
	stopped, stop := context.WithCancel(t.Context())
	stop() // as Ctrl-C while the files are written
	if err := writeInitial(stopped, root, config, "t"); err == nil {
		t.Error("a stopped setup was kept")
	}
	if files := filesUnder(t, root); len(files) != 1 {
		t.Errorf("left behind: %q", files)
	}
}

// Who follows the README by hand gets what init makes: a config in the form
// of today, and an invitation with the same permissions.
func TestReadmeMatchesInit(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	readme := string(b)
	invite := strings.Replace(discord.Application{ID: "ID"}.InviteURL(), "ID", "<application id>", 1)
	if !strings.Contains(readme, invite+"\n") {
		t.Errorf("the README does not have the invitation %s", invite)
	}
	examples := strings.Split(readme, "```json\n")[1:]
	if len(examples) == 0 {
		t.Fatal("the README has no example of a config")
	}
	for _, e := range examples {
		e, _, _ = strings.Cut(e, "```")
		cfg, err := instance.ParseConfig([]byte(e))
		if err != nil {
			t.Errorf("%v in:\n%s", err, e)
		} else if cfg.OldForm {
			t.Errorf("the old form:\n%s", e)
		}
	}
}

func TestInitCheck(t *testing.T) {
	d := newInitDiscord(t)
	initAgentsOn(t, "in", "")
	root := filepath.Join(t.TempDir(), "instance")
	code, out := runInit(t, d, nil, "--check", "--root", root)
	if code != exitError || !strings.Contains(out, "FIX  There is no setup") {
		t.Errorf("no setup: exit %d\n%s", code, out)
	}
	if _, err := os.Lstat(root); err == nil {
		t.Error("the check made the directory")
	}

	repo := bareRepo(t)
	if code, out := runInit(t, d, map[string]string{initTokenEnv: initTestToken}, "--root", root, "--channel", initTestChannel, "--repo", repo); code != 0 {
		t.Fatalf("exit %d\n%s", code, out)
	}
	before := filesUnder(t, root)
	code, out = runInit(t, d, nil, "--check", "--root", root)
	if code != 0 || strings.Contains(out, "FIX") || !strings.Contains(out, "Everything is in order") {
		t.Errorf("a new setup: exit %d\n%s", code, out)
	}
	sameTree(t, before, filesUnder(t, root))

	// Without an agent hataori run refuses to start, so the check does not pass it.
	bare := filepath.Join(t.TempDir(), "bare")
	if err := os.MkdirAll(filepath.Join(bare, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bare, instance.ConfigFile), []byte(`{"owner":"ada","trigger":"!hataori","idle":"30m","people":[{"name":"ada","ids":["discord:1"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := runInit(t, d, nil, "--check", "--root", bare); code != exitError || !strings.Contains(out, "FIX  adapters: no coding agent is named.") {
		t.Errorf("no agent: exit %d\n%s", code, out)
	}

	// A file where hataori run wants a directory, and a channel with no threads.
	if err := os.WriteFile(filepath.Join(root, "workspaces"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d.set(func(path string, body any) any {
		list, _ := body.([]any)
		for _, v := range list {
			if m := v.(map[string]any); m["id"] == initTestChannel {
				m["type"] = 2 // voice
			}
		}
		return body
	})
	code, out = runInit(t, d, nil, "--check", "--root", root)
	if code != exitError || !strings.Contains(out, "workspaces: exists and is not a directory") || !strings.Contains(out, "is not a text channel") || strings.Count(out, "FIX  ") != 2 {
		t.Errorf("a file and a voice channel: exit %d\n%s", code, out)
	}
	if err := os.Remove(filepath.Join(root, "workspaces")); err != nil {
		t.Fatal(err)
	}

	// The same of the lock file, and before init asks for anything.
	taken := t.TempDir()
	if err := os.MkdirAll(filepath.Join(taken, instance.LockFile), 0o700); err != nil {
		t.Fatal(err)
	}
	code, out = runInit(t, d, map[string]string{initTokenEnv: initTestToken}, "--root", taken, "--channel", initTestChannel, "--repo", repo)
	if _, err := os.Lstat(filepath.Join(taken, "config")); code != exitError || !strings.Contains(out, "cannot be opened") || err == nil {
		t.Errorf("a directory for the lock file: exit %d\n%s", code, out)
	}

	// What init does not write, and hataori run refuses to start with.
	initAgentsOn(t, "in", "in")
	external, _ := writePlugin(t, "ext", "exit 1")
	for name, c := range map[string]struct {
		add, want string
		fixes     int
	}{
		"nothing":    {`"scopes":[{"key":"1","client":"discord","supervisor":{"agent":"codex"}}]`, "Everything is in order", 0},
		"driver":     {`"drivers":{"no-such-chat":{}}`, `FIX  drivers: this build of hataori has no "no-such-chat".`, 1},
		"forge":      {`"forges":{"no-such-forge":{}}`, `FIX  forges: this build of hataori has no "no-such-forge".`, 1},
		"token file": {`"forges":{"github":{"token_file":"gone"}}`, "FIX  github: ", 1},
		"supervisor": {`"scopes":[{"key":"1","client":"discord","supervisor":{"agent":"other"}}]`, `"other" is not under adapters`, 1},
		"fallback":   {`"scopes":[{"key":"1","client":"discord","supervisor":{"agent":"claude-code","fallback":{"agent":"codex","effort":"no-such-effort"}}}]`, "supervisor.fallback", 1},
		"dashboard":  {`"dashboard":{"web":{"listen":"127.0.0.1:0","url":"https://example.com","tls_cert":"gone.pem","tls_key":"gone.key"}}`, "tls_cert", 1},
		"token":      {`"scopes":[{"key":"1","client":"discord"}],"plugins":[{"id":"ext","path":"` + external + `","external":true,"token_file":"gone","scopes":["1"]}]`, "plugins[0].token_file", 1},
		"plugin":     {`"plugins":[{"id":"p","path":"relative"}]`, "is not an absolute path", 1},
	} {
		if err := os.WriteFile(filepath.Join(bare, instance.ConfigFile), []byte(`{"owner":"ada","trigger":"!hataori","idle":"30m","people":[{"name":"ada","ids":["discord:1"]}],"agent":"claude-code","adapters":{"claude-code":{},"codex":{}},`+c.add+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out := runInit(t, d, nil, "--check", "--root", bare); (code == 0) != (c.fixes == 0) || !strings.Contains(out, c.want) || strings.Count(out, "FIX  ") != c.fixes {
			t.Errorf("%s: exit %d\n%s", name, code, out)
		}
	}

	// All of it broken at once: each is said, each on one line.
	initAgentsOn(t, "out", "")
	if err := os.Rename(strings.TrimPrefix(repo, "file://"), strings.TrimPrefix(repo, "file://")+".gone"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "config", initTokenFile), 0o644); err != nil {
		t.Fatal(err)
	}
	d.set(func(path string, body any) any {
		if path == "/applications/@me" {
			body.(map[string]any)["flags"] = 0
		}
		list, _ := body.([]any)
		for _, v := range list {
			if m := v.(map[string]any); m["id"] == initTestChannel {
				m["permission_overwrites"] = []any{map[string]any{"id": initTestBot, "type": 1, "allow": "0", "deny": "64"}}
			}
		}
		return body
	})
	before = filesUnder(t, root)
	code, out = runInit(t, d, nil, "--check", "--root", root)
	for _, want := range []string{"chmod 600", "Message Content Intent", "In #name-9 the bot lacks: Add Reactions.", "Git cannot read", "claude auth login", "5 things to fix."} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if code != exitError || strings.Count(out, "FIX  ") != 5 {
		t.Errorf("exit %d\n%s", code, out)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if !strings.HasPrefix(line, "ok ") && !strings.HasPrefix(line, "FIX ") && line != "5 things to fix." {
			t.Errorf("not a line of its own: %q", line)
		}
	}
	sameTree(t, before, filesUnder(t, root))
}

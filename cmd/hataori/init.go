package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/discord"
	"github.com/yousan/hataori/internal/workspace"
)

// initTokenEnv holds the bot token for `hataori init`, for who cannot or does
// not want to type it. There is no flag for the token itself: a command line
// stays in the shell's history and shows in the list of processes.
const initTokenEnv = "HATAORI_DISCORD_TOKEN"

const (
	initTokenFile    = "discord-token" // in the config directory
	initProbeTimeout = 30 * time.Second
	initRepoTimeout  = time.Minute
)

// initAgents are the coding agents the first setup offers, the one it
// suggests first.
var initAgents = []initAgent{
	{name: claudecode.Name, title: "Claude Code", first: "run claude once and finish its setup and login", install: "https://claude.com/claude-code", login: "claude auth login", terminal: true},
	{name: codex.Name, title: "Codex", first: "run codex login", install: "https://github.com/openai/codex", login: "codex login"},
}

type initAgent struct {
	name, title    string
	first          string // what to do once it is installed
	install, login string // where to get it, and the command that logs it in
	terminal       bool   // it runs on a terminal, whose size the config sets
}

// setup is one run of `hataori init`: what it was given, and where it talks.
type setup struct {
	in          *os.File
	out         io.Writer
	interactive bool // in and out are a person's terminal
	getenv      func(string) string
	discordURL  string // Discord's API; empty for the real one

	tokenFile, channel, repo, agent, owner string // the flags
}

// errStopped is a person ending the setup; errAsk is a setup that cannot go
// on without a person. What there is to do was printed before errAsk.
var (
	errStopped = errors.New("stopped; nothing was written")
	errAsk     = errors.New("nothing was written; do the above, then run hataori init again")
)

// initMain is `hataori init`: it asks a person for what it cannot find out,
// and writes the first configuration of an instance. With --check it looks at
// the configuration that is there and changes nothing.
func initMain(ctx context.Context, args []string, in *os.File, stdout, stderr io.Writer, getenv func(string) string) int {
	s := &setup{in: in, out: stdout, getenv: getenv}
	if f, ok := stdout.(*os.File); ok && in != nil {
		s.interactive = term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(f.Fd()))
	}
	return s.main(ctx, args, stderr)
}

func (s *setup) main(ctx context.Context, args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: hataori init [--root DIR]          set hataori up, one question at a time")
		fmt.Fprintln(stderr, "       hataori init --check [--root DIR]  check a setup that is there; changes nothing")
		fmt.Fprintln(stderr)
		fmt.Fprintf(stderr, "The bot token is never an argument: type it when asked, put it in $%s, or name a file with --token-file.\n\n", initTokenEnv)
		flags.PrintDefaults()
	}
	root := flags.String("root", s.getenv("HATAORI_ROOT"), "the `directory` to set up; ~/hataori-instance when neither this nor $HATAORI_ROOT is set")
	check := flags.Bool("check", false, "check the setup that is there, and change nothing")
	flags.StringVar(&s.tokenFile, "token-file", "", "a `file` that holds the bot token")
	flags.StringVar(&s.channel, "channel", "", "the `id` of the Discord channel to work in")
	flags.StringVar(&s.repo, "repo", "", "the `address` of the repository to work on")
	flags.StringVar(&s.agent, "agent", "", "the coding `agent` to use: claude-code or codex")
	flags.StringVar(&s.owner, "owner", "", "your Discord user `id`, when a team owns the bot")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if flags.NArg() != 0 {
		// Not repeated here: it may be a token.
		fmt.Fprintln(stderr, "hataori init: takes no arguments besides its flags")
		flags.Usage()
		return exitUsage
	}
	fail := func(err error) int {
		if ctx.Err() != nil {
			err = errStopped
		}
		fmt.Fprintln(stderr, "hataori init:", err)
		return exitError
	}
	dir := *root
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fail(errors.New("cannot find your home directory; name a directory with --root"))
		}
		dir = filepath.Join(home, "hataori-instance")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fail(err)
	}
	if *check {
		ready, err := s.check(ctx, abs)
		if ctx.Err() != nil {
			fmt.Fprintln(stderr, "hataori init: stopped")
			return exitError
		}
		if err != nil {
			return fail(err)
		}
		if !ready {
			return exitError
		}
		return 0
	}
	if err := s.create(ctx, abs); err != nil {
		return fail(err)
	}
	return 0
}

// create asks, and then writes. Nothing is written before the last question
// is answered.
func (s *setup) create(ctx context.Context, root string) error {
	if err := s.refuseExisting(root); err != nil {
		return err
	}
	if !s.interactive {
		if err := s.nameMissing(); err != nil {
			return err
		}
	}
	s.say("This sets hataori up in %s.", root)
	if s.interactive {
		s.say("Press Ctrl-C to stop. Nothing is written before the last step.")
	}

	s.say("\nThe Discord bot")
	look, token, bot, err := s.askToken(ctx)
	if err != nil {
		return err
	}
	s.say("The bot is %s.", clean(bot.Name))
	app, err := s.askMessageContent(ctx, look)
	if err != nil {
		return err
	}
	owner, err := s.askOwner(ctx, app)
	if err != nil {
		return err
	}

	s.say("\nThe Discord channel")
	channel, err := s.askChannel(ctx, look, app, bot)
	if err != nil {
		return err
	}

	s.say("\nThe repository")
	repo, err := s.askRepo(ctx)
	if err != nil {
		return err
	}

	s.say("\nThe coding agent")
	coder, err := s.askAgent(ctx)
	if err != nil {
		return err
	}

	config, err := initConfig(owner, bot.ID, channel.ID, repo, coder)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := writeInitial(ctx, root, config, token); err != nil {
		return err
	}
	s.say("\nDone. This was written:")
	s.say("  %s", filepath.Join(root, instance.ConfigFile))
	s.say("  %s", filepath.Join(root, "config", initTokenFile))
	s.say("\nStart hataori, and leave it running:")
	s.say("  %s", s.command("run", root))
	s.say("\nThen write this in #%s on Discord, as %s:", clean(channel.Name), clean(owner.Name))
	s.say("  @%s Read the README and summarise what this project does.", clean(bot.Name))
	s.say("Pick the bot from the list that Discord shows when you type @.")
	return nil
}

func (s *setup) say(format string, args ...any) { fmt.Fprintf(s.out, format+"\n", args...) }

// command is the command line for name on the instance at root.
func (s *setup) command(name, root string) string {
	if set, err := filepath.Abs(s.getenv("HATAORI_ROOT")); err == nil && s.getenv("HATAORI_ROOT") != "" && set == root {
		return "hataori " + name
	}
	return "hataori " + name + " --root " + shellWord(root)
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

func shellWord(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// clean is a name from Discord without what a terminal would act on.
func clean(name string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, name)
}

func (s *setup) refuseExisting(root string) error {
	for _, name := range []string{instance.ConfigFile, filepath.Join("config", initTokenFile)} {
		path := filepath.Join(root, name)
		_, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if name == instance.ConfigFile {
			s.say("%s is set up already. Nothing was changed.", root)
			s.say("To check it: %s", s.command("init --check", root))
			s.say("To start it: %s", s.command("run", root))
			return errors.New("to make another setup, name another directory with --root")
		}
		return fmt.Errorf("%s exists, and is not overwritten; move it away, or name another directory with --root", path)
	}
	if err := instance.CheckExisting(root); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w; move it away, or name another directory with --root", err)
	}
	return nil
}

// nameMissing says, all at once, what a setup without a person at a terminal
// was not given.
func (s *setup) nameMissing() error {
	var lines []string
	if s.tokenFile == "" && s.getenv(initTokenEnv) == "" {
		lines = append(lines, "The bot token is missing. Put it in $"+initTokenEnv+", or name a file that holds it with --token-file.")
	}
	if s.channel == "" {
		lines = append(lines, "The Discord channel is missing. Give its id with --channel.")
	}
	if s.repo == "" {
		lines = append(lines, "The repository is missing. Give its address with --repo.")
	}
	if len(lines) == 0 {
		return nil
	}
	for _, l := range lines {
		s.say("%s", l)
	}
	return errors.New("this is not a terminal, so nothing can be asked; nothing was written")
}

// Asking.

// read asks for one line. A hidden one does not show while it is typed. It
// returns when ctx ends, with the terminal as it was.
func (s *setup) read(ctx context.Context, prompt string, hidden bool) (string, error) {
	if !s.interactive {
		return "", errAsk
	}
	if ctx.Err() != nil {
		return "", errStopped
	}
	fd := int(s.in.Fd())
	restore := func(uint) {}
	if hidden {
		// Before the prompt, so that nothing typed or pasted after it shows,
		// and undone here, where the read below cannot come in between.
		var err error
		if restore, err = hideInput(fd); err != nil {
			return "", err
		}
	}
	fmt.Fprint(s.out, prompt)
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		var a answer
		a.line, a.err = readLine(s.in)
		got <- a
	}()
	select {
	case a := <-got:
		restore(setTermios)
		if hidden {
			s.say("") // the person's Enter did not show either
		}
		if a.err != nil {
			if !hidden {
				s.say("")
			}
			return "", errStopped
		}
		return strings.TrimSpace(a.line), nil
	case <-ctx.Done():
		// The read above goes on until the process ends, which is now. What
		// was typed of a hidden line must not reach the shell after it.
		restore(dropTermios)
		s.say("")
		return "", errStopped
	}
}

// hideInput has the terminal read whole lines without showing them. restore
// undoes it, with setTermios or dropTermios.
func hideInput(fd int) (restore func(how uint), err error) {
	before, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil {
		return nil, err
	}
	t := *before
	t.Lflag &^= unix.ECHO
	t.Lflag |= unix.ICANON | unix.ISIG
	t.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(fd, setTermios, &t); err != nil {
		return nil, err
	}
	return func(how uint) { unix.IoctlSetTermios(fd, how, before) }, nil
}

// readLine reads one line and nothing after it, so that the next question,
// which may be a hidden one, reads the terminal itself.
func readLine(in io.Reader) (string, error) {
	var line []byte
	var b [1]byte
	for {
		n, err := in.Read(b[:])
		if n == 1 {
			if b[0] == '\n' {
				return string(line), nil
			}
			line = append(line, b[0])
		}
		if err != nil {
			return "", err
		}
	}
}

// wait asks the person to do what was just printed.
func (s *setup) wait(ctx context.Context) error {
	_, err := s.read(ctx, "Press Enter when it is done: ", false)
	return err
}

// Letters a person may type in place of a number.
const (
	keyAgain = "r"
	keyBack  = "b"
)

// choose asks for one of n listed things, and returns its index, or the
// letter typed instead: one that begins an entry of letters, which say what
// they do.
func (s *setup) choose(ctx context.Context, n int, letters ...string) (index int, letter string, err error) {
	prompt := "Number (1"
	if n > 1 {
		prompt = fmt.Sprintf("Number (1-%d", n)
	}
	for _, l := range letters {
		prompt += ", " + l
	}
	for {
		line, err := s.read(ctx, prompt+"): ", false)
		if err != nil {
			return 0, "", err
		}
		for _, l := range letters {
			if strings.EqualFold(line, l[:1]) {
				return 0, l[:1], nil
			}
		}
		if i, err := strconv.Atoi(line); err == nil && i >= 1 && i <= n {
			return i - 1, "", nil
		}
		s.say("Type one of the numbers in the list.")
	}
}

func (s *setup) inspector(token string) (*discord.Inspector, error) {
	look, err := discord.NewInspector(token)
	if err == nil && s.discordURL != "" {
		look.URL = s.discordURL
	}
	return look, err
}

// askToken returns the token too, as it is to be written.
func (s *setup) askToken(ctx context.Context) (*discord.Inspector, string, discord.Person, error) {
	const again = "Get a new one at https://discord.com/developers/applications: your application, Bot, Reset Token."
	try := func(token string) (*discord.Inspector, discord.Person, error) {
		look, err := s.inspector(token)
		if err != nil {
			return nil, discord.Person{}, err
		}
		bot, err := look.Bot(ctx)
		return look, bot, err
	}
	given, from := s.getenv(initTokenEnv), "$"+initTokenEnv
	if s.tokenFile != "" {
		b, err := os.ReadFile(s.tokenFile)
		if err != nil {
			return nil, "", discord.Person{}, fmt.Errorf("cannot read the bot token: %w", err)
		}
		given, from = string(b), s.tokenFile
	}
	if given = strings.TrimSpace(given); given != "" || s.tokenFile != "" {
		look, bot, err := try(given)
		if err != nil {
			if errors.Is(err, discord.ErrToken) {
				s.say("%s", again)
			}
			return nil, "", discord.Person{}, fmt.Errorf("the bot token in %s: %w", from, err)
		}
		s.say("Using the bot token in %s.", from)
		return look, given, bot, nil
	}
	s.say("Open https://discord.com/developers/applications.")
	s.say("Make an application with New Application, or open one you have.")
	s.say("On its Bot page, press Reset Token and copy the token.")
	for {
		token, err := s.read(ctx, "Paste the bot token (it does not show): ", true)
		if err != nil {
			return nil, "", discord.Person{}, err
		}
		look, bot, err := try(token)
		if err == nil {
			return look, token, bot, nil
		}
		if ctx.Err() != nil {
			return nil, "", discord.Person{}, err
		}
		s.say("That did not work: %v.", err)
		if errors.Is(err, discord.ErrToken) {
			s.say("%s", again)
		}
	}
}

func messageContentFix(app discord.Application) string {
	return "Open " + app.SettingsURL() + ", switch on Message Content Intent, and press Save Changes."
}

func (s *setup) askMessageContent(ctx context.Context, look *discord.Inspector) (discord.Application, error) {
	for {
		app, err := look.Application(ctx)
		if err != nil {
			return app, err
		}
		if app.MessageContent {
			s.say("It may read the text of messages.")
			return app, nil
		}
		s.say("The bot may not read the text of messages yet.")
		s.say("%s", messageContentFix(app))
		if err := s.wait(ctx); err != nil {
			return app, err
		}
	}
}

func (s *setup) askOwner(ctx context.Context, app discord.Application) (discord.Person, error) {
	owner, err := s.findOwner(ctx, app)
	if err == nil {
		s.say("It will take requests from %s only.", clean(owner.Name))
	}
	return owner, err
}

func (s *setup) findOwner(ctx context.Context, app discord.Application) (discord.Person, error) {
	if s.owner != "" {
		for _, p := range app.Owners {
			if p.ID == s.owner {
				return p, nil
			}
		}
		return discord.Person{}, fmt.Errorf("--owner %s is not the owner of the bot, nor in the team that owns it", clean(s.owner))
	}
	switch len(app.Owners) {
	case 0:
		return discord.Person{}, errors.New("Discord does not say who owns this bot")
	case 1:
		return app.Owners[0], nil
	}
	s.say("A team owns this bot. Which of its members are you?")
	for i, p := range app.Owners {
		s.say("  %d) %s", i+1, clean(p.Name))
	}
	if !s.interactive {
		s.say("Give your Discord user id with --owner.")
		return discord.Person{}, errAsk
	}
	i, _, err := s.choose(ctx, len(app.Owners))
	if err != nil {
		return discord.Person{}, err
	}
	return app.Owners[i], nil
}

func (s *setup) askServers(ctx context.Context, look *discord.Inspector, app discord.Application) ([]discord.Server, error) {
	for {
		servers, err := look.Servers(ctx)
		if err != nil || len(servers) > 0 {
			return servers, err
		}
		s.say("The bot is not in a server yet.")
		if app.CodeGrant {
			s.say("Open %s and switch off Requires OAuth2 Code Grant.", app.SettingsURL())
		}
		s.say("Open this page and add the bot to your server:")
		s.say("  %s", app.InviteURL())
		s.say("It lists the servers where you have the Manage Server permission.")
		if err := s.wait(ctx); err != nil {
			return nil, err
		}
	}
}

// place is a channel in its server.
type place struct {
	server  discord.Server
	channel discord.Channel
}

// places are all channels of the servers.
func places(ctx context.Context, look *discord.Inspector, servers []discord.Server, bot string) ([]place, error) {
	var out []place
	for _, server := range servers {
		channels, err := look.Channels(ctx, server, bot)
		if err != nil {
			return nil, err
		}
		for _, c := range channels {
			out = append(out, place{server, c})
		}
	}
	return out, nil
}

func (s *setup) askChannel(ctx context.Context, look *discord.Inspector, app discord.Application, bot discord.Person) (discord.Channel, error) {
	for {
		servers, err := s.askServers(ctx, look, app)
		if err != nil {
			return discord.Channel{}, err
		}
		if s.channel != "" {
			return s.givenChannel(ctx, look, servers, bot)
		}
		server := servers[0]
		if len(servers) > 1 {
			s.say("The bot is in these servers:")
			for i, v := range servers {
				s.say("  %d) %s", i+1, clean(v.Name))
			}
			i, letter, err := s.choose(ctx, len(servers), "r to read the list again")
			if err != nil {
				return discord.Channel{}, err
			}
			if letter == keyAgain {
				continue
			}
			server = servers[i]
		}
		c, ok, err := s.channelIn(ctx, look, server, bot, len(servers) > 1)
		if err != nil || ok {
			return c, err
		}
	}
}

// channelIn asks for a channel of server; false when the servers are to be
// read again: the person wants another one, or, when there is only this one,
// the list read again.
func (s *setup) channelIn(ctx context.Context, look *discord.Inspector, server discord.Server, bot discord.Person, others bool) (discord.Channel, bool, error) {
	letters := []string{"r to read the list again"}
	if others {
		letters = append(letters, "b to go back to the servers")
	}
	for first := true; ; first = false {
		if !first {
			now, ok, err := serverNow(ctx, look, server)
			if err != nil {
				return discord.Channel{}, false, err
			}
			if !ok {
				s.say("The bot is not in %s any more.", clean(server.Name))
				return discord.Channel{}, false, nil
			}
			server = now
		}
		all, err := look.Channels(ctx, server, bot.ID)
		if err != nil {
			return discord.Channel{}, false, err
		}
		channels := slices.DeleteFunc(all, func(c discord.Channel) bool { return !c.Text || !c.Visible() })
		if len(channels) == 0 {
			s.say("The bot sees no text channel in %s.", clean(server.Name))
			s.say("Make one, or give the bot View Channel in one.")
			prompt := "Press Enter when it is done: "
			if others {
				prompt = "Press Enter when it is done, or type b to go back to the servers: "
			}
			line, err := s.read(ctx, prompt, false)
			if err != nil || !others || strings.EqualFold(line, keyBack) {
				return discord.Channel{}, false, err
			}
			continue
		}
		s.say("Which channel in %s should it work in?", clean(server.Name))
		for i, c := range channels {
			under := ""
			if c.Category != "" {
				under = " (" + clean(c.Category) + ")"
			}
			s.say("  %d) #%s%s", i+1, clean(c.Name), under)
		}
		s.say("A channel that is not in the list is one the bot does not see.")
		i, letter, err := s.choose(ctx, len(channels), letters...)
		if err != nil || letter == keyBack || letter == keyAgain && !others {
			return discord.Channel{}, false, err
		}
		if letter == keyAgain {
			continue
		}
		c, ok, err := s.askPermissions(ctx, look, server, bot, channels[i])
		if err != nil || ok {
			return c, ok, err
		}
	}
}

// serverNow is server read again: what the bot may do in its channels starts
// from what its roles allow in the whole server, which may have been changed
// too. False when the bot is no longer in it.
func serverNow(ctx context.Context, look *discord.Inspector, server discord.Server) (discord.Server, bool, error) {
	all, err := look.Servers(ctx)
	if err != nil {
		return server, false, err
	}
	i := slices.IndexFunc(all, func(v discord.Server) bool { return v.ID == server.ID })
	if i < 0 {
		return server, false, nil
	}
	return all[i], true, nil
}

func permissionFix(c discord.Channel) string {
	return fmt.Sprintf("In #%s the bot lacks: %s.", clean(c.Name), strings.Join(c.Missing, ", "))
}

const permissionHow = "In Discord, open Edit Channel, Permissions, add the bot, and allow them."

// askPermissions waits until the bot has what it needs in c; false when the
// person wants another channel.
func (s *setup) askPermissions(ctx context.Context, look *discord.Inspector, server discord.Server, bot discord.Person, c discord.Channel) (discord.Channel, bool, error) {
	for len(c.Missing) > 0 {
		s.say("%s", permissionFix(c))
		s.say(permissionHow)
		line, err := s.read(ctx, "Press Enter when it is done, or type r to choose another channel: ", false)
		if err != nil {
			return c, false, err
		}
		if strings.EqualFold(line, "r") {
			return c, false, nil
		}
		var ok bool
		if server, ok, err = serverNow(ctx, look, server); err != nil || !ok {
			return c, false, err
		}
		now, err := look.Channels(ctx, server, bot.ID)
		if err != nil {
			return c, false, err
		}
		i := slices.IndexFunc(now, func(n discord.Channel) bool { return n.ID == c.ID })
		if i < 0 {
			s.say("#%s is gone, or the bot does not see it any more.", clean(c.Name))
			return c, false, nil
		}
		c = now[i]
	}
	s.say("In #%s the bot has all the permissions it needs.", clean(c.Name))
	return c, true, nil
}

func (s *setup) givenChannel(ctx context.Context, look *discord.Inspector, servers []discord.Server, bot discord.Person) (discord.Channel, error) {
	all, err := places(ctx, look, servers, bot.ID)
	if err != nil {
		return discord.Channel{}, err
	}
	i := slices.IndexFunc(all, func(p place) bool { return p.channel.ID == s.channel })
	if i < 0 || !all[i].channel.Text {
		s.say("The bot sees no text channel with the id %s.", clean(s.channel))
		s.say("With Discord's Developer Mode on, a channel's menu has Copy Channel ID.")
		return discord.Channel{}, errAsk
	}
	c := all[i].channel
	if !s.interactive && len(c.Missing) > 0 {
		s.say("%s", permissionFix(c))
		s.say(permissionHow)
		return c, errAsk
	}
	c, ok, err := s.askPermissions(ctx, look, all[i].server, bot, c)
	if err == nil && !ok {
		err = errors.New("choose another channel: leave --channel out to see the list; nothing was written")
	}
	return c, err
}

// repoProblem is why hataori cannot work with address, and what to do; empty
// when it can.
func repoProblem(ctx context.Context, address string) []string {
	if workspace.HasCredentials(address) {
		return []string{"This address has a name or a password in it, which would be stored.",
			"Write it without, and let git keep the password (git help credentials)."}
	}
	if workspace.CheckAddress(address) != nil {
		return []string{"This is not a whole address. Write it like https://github.com/OWNER/REPO.git"}
	}
	short, cancel := context.WithTimeout(ctx, initRepoTimeout)
	defer cancel()
	err := workspace.CheckReachable(short, address)
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return []string{"The repository did not answer in time. Check the address and your connection."}
	}
	lines := []string{"Git cannot read " + clean(address) + " without asking you something.", "It said: " + clean(err.Error())}
	host := workspace.SSHHost(address)
	switch {
	case host != "":
		lines = append(lines, "Check the address, and that this works without a question: ssh -T "+shellWord(host))
	case strings.HasPrefix(address, "https://github.com/"):
		lines = append(lines, "Check the address. For a private repository, run gh auth login and then gh auth setup-git.")
	default:
		lines = append(lines, "Check the address. For a private repository, let git keep the password (git help credentials).")
	}
	return lines
}

func (s *setup) askRepo(ctx context.Context) (string, error) {
	if s.repo != "" {
		problem := repoProblem(ctx, s.repo)
		if problem == nil {
			s.say("Git can read %s.", clean(s.repo))
			return s.repo, nil
		}
		for _, l := range problem {
			s.say("%s", l)
		}
		if !s.interactive || ctx.Err() != nil {
			return "", errAsk
		}
	}
	suggest := s.repo
	if suggest == "" {
		if dir, err := os.Getwd(); err == nil {
			suggest = workspace.Origin(ctx, dir)
		}
	} else if workspace.HasCredentials(suggest) || workspace.CheckAddress(suggest) != nil {
		suggest = ""
	}
	s.say("Which repository should it work on? You can name another one in any request later.")
	for {
		prompt := "Address (like https://github.com/OWNER/REPO.git): "
		if suggest != "" {
			prompt = "Address (Enter for " + clean(suggest) + "): "
		}
		address, err := s.read(ctx, prompt, false)
		if err != nil {
			return "", err
		}
		if address == "" {
			if address = suggest; address == "" {
				continue
			}
		}
		problem := repoProblem(ctx, address)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if problem == nil {
			s.say("Git can read it.")
			return address, nil
		}
		for _, l := range problem {
			s.say("%s", l)
		}
		if !workspace.HasCredentials(address) && workspace.CheckAddress(address) == nil {
			suggest = address // Enter tries it again
		}
	}
}

// problem is why the agent, run with these settings, cannot work, and what to
// do; empty when it can. absent is whether it is not on this machine at all.
func (a initAgent) problem(ctx context.Context, settings []byte) (problem string, absent bool) {
	factory, ok := agent.Lookup(a.name)
	if !ok {
		return a.title + " is not in this build of hataori.", true
	}
	adapter, err := factory(settings)
	if err != nil {
		return a.title + ": " + clean(err.Error()) + ".", false
	}
	short, cancel := context.WithTimeout(ctx, initProbeTimeout)
	defer cancel()
	h, err := adapter.Probe(short, agent.Spec{})
	switch {
	case err != nil:
		return a.title + " could not be checked: " + clean(err.Error()) + ".", false
	case !h.Installed && !h.Unknown:
		return a.title + " is not installed. Get it at " + a.install + ", then " + a.first + ".", true
	case h.Unknown:
		return a.title + " could not be checked: " + clean(h.Detail) + ".", false
	}
	if first, ok := adapter.(agent.FirstOpen); ok && first.NeverOpened(agent.Spec{}) {
		return a.title + " has not been opened on this machine yet. In another terminal, " + a.first + ".", false
	}
	if !h.LoggedIn {
		return a.title + " is not logged in. Run " + a.login + ".", false
	}
	return "", false
}

func (s *setup) askAgent(ctx context.Context) (initAgent, error) {
	offered := initAgents
	if s.agent != "" {
		i := slices.IndexFunc(initAgents, func(a initAgent) bool { return a.name == s.agent })
		if i < 0 {
			return initAgent{}, fmt.Errorf("--agent is claude-code or codex, not %q", s.agent)
		}
		offered = initAgents[i : i+1]
	}
	for {
		var ready []initAgent
		var problems, almost []string // almost: of those that are installed
		for _, a := range offered {
			switch p, absent := a.problem(ctx, []byte("{}")); {
			case p == "":
				ready = append(ready, a)
			case absent:
				problems = append(problems, p)
			default:
				problems, almost = append(problems, p), append(almost, p)
			}
		}
		if ctx.Err() != nil {
			return initAgent{}, ctx.Err()
		}
		switch len(ready) {
		case 0:
			for _, p := range problems {
				s.say("%s", p)
			}
			if len(problems) > 1 {
				s.say("You need only one of them.")
			}
			if err := s.wait(ctx); err != nil {
				return initAgent{}, err
			}
			continue
		case 1:
			s.say("%s is installed and logged in.", ready[0].title)
			if len(almost) == 0 || ready[0].name == offered[0].name || !s.interactive {
				return ready[0], nil
			}
			// The one suggested first is installed, and may be wanted.
			for _, p := range almost {
				s.say("%s", p)
			}
			line, err := s.read(ctx, "Press Enter to use "+ready[0].title+", or type r to look again: ", false)
			if err != nil {
				return initAgent{}, err
			}
			if strings.EqualFold(line, keyAgain) {
				continue
			}
			return ready[0], nil
		}
		s.say("These are installed and logged in. Which one should work?")
		for i, a := range ready {
			s.say("  %d) %s", i+1, a.title)
		}
		if !s.interactive {
			s.say("Name one with --agent: claude-code or codex.")
			return initAgent{}, errAsk
		}
		i, _, err := s.choose(ctx, len(ready))
		if err != nil {
			return initAgent{}, err
		}
		return ready[i], nil
	}
}

// Writing.

// initConfig is the config file of the README's first steps, with these
// values.
func initConfig(owner discord.Person, bot, channel, repo string, a initAgent) ([]byte, error) {
	// A person's name in the config is a word without a colon.
	name := strings.TrimSpace(strings.ReplaceAll(clean(owner.Name), ":", ""))
	if name == "" {
		name = "owner"
	}
	type person struct {
		Name string   `json:"name"`
		IDs  []string `json:"ids"`
	}
	type size struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	type scope struct {
		Key     string `json:"key"`
		Client  string `json:"client"`
		Enabled bool   `json:"enabled"`
		Repo    string `json:"repo"`
		Agent   string `json:"agent,omitempty"`
	}
	file := struct {
		Owner    string                      `json:"owner"`
		People   []person                    `json:"people"`
		Trigger  string                      `json:"trigger"`
		Idle     string                      `json:"idle"`
		Size     *size                       `json:"terminal_size,omitempty"`
		Scopes   []scope                     `json:"scopes"`
		Drivers  map[string]discord.Settings `json:"drivers"`
		Adapters map[string]struct{}         `json:"adapters"`
	}{
		Owner: name, Trigger: "!hataori", Idle: "30m",
		People:   []person{{Name: name, IDs: []string{people.Join(discord.Name, owner.ID)}}},
		Scopes:   []scope{{Key: channel, Client: discord.Name, Enabled: true, Repo: repo}},
		Drivers:  map[string]discord.Settings{discord.Name: {BotID: bot, TokenFile: initTokenFile}},
		Adapters: map[string]struct{}{a.name: {}},
	}
	if a.terminal {
		file.Size = &size{Cols: 160, Rows: 60}
	} else {
		file.Scopes[0].Agent = a.name
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false) // an address may have a "&"
	enc.SetIndent("", "  ")
	if err := enc.Encode(file); err != nil {
		return nil, err
	}
	if _, err := instance.ParseConfig(b.Bytes()); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// writeInitial writes the two files, readable by this user only, and reads
// them back the way `hataori run` does. It overwrites nothing, and after an
// error it removes what it made, and only that.
func writeInitial(ctx context.Context, root string, config []byte, token string) (err error) {
	var made []string // in the order they were made
	defer func() {
		if err != nil {
			for _, path := range slices.Backward(made) {
				os.Remove(path) // a directory goes only when it is empty
			}
		}
	}()
	dir := filepath.Join(root, filepath.Dir(instance.ConfigFile))
	var absent []string
	for d := dir; ; d = filepath.Dir(d) {
		st, err := os.Stat(d)
		if err == nil && !st.IsDir() {
			return fmt.Errorf("%s is not a directory", d)
		}
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		absent = append(absent, d)
	}
	for _, d := range slices.Backward(absent) {
		if err := os.Mkdir(d, 0o700); err != nil {
			return err
		}
		made = append(made, d)
	}
	for _, f := range []struct {
		path string
		data []byte
	}{
		{filepath.Join(dir, initTokenFile), []byte(token + "\n")},
		{filepath.Join(root, instance.ConfigFile), config},
	} {
		w, err := os.OpenFile(f.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		made = append(made, f.path)
		_, err = w.Write(f.data)
		if err := errors.Join(err, w.Close(), ctx.Err()); err != nil {
			return err
		}
	}
	_, _, err = loadSetup(root)
	return errors.Join(err, ctx.Err())
}

// loadSetup reads the files at root with what `hataori run` reads them with,
// and starts and writes nothing.
func loadSetup(root string) (*instance.Config, map[string]surface.Driver, error) {
	cfg, err := instance.ReadConfig(root)
	if err != nil {
		return nil, nil, err
	}
	for name, settings := range cfg.Adapters {
		factory, ok := agent.Lookup(name)
		if !ok {
			return cfg, nil, fmt.Errorf("adapters: there is no %q in this build of hataori", name)
		}
		if _, err := factory(settings); err != nil {
			return cfg, nil, err
		}
	}
	dir, err := os.OpenRoot(filepath.Join(root, filepath.Dir(instance.ConfigFile)))
	if err != nil {
		return cfg, nil, err
	}
	defer dir.Close()
	drivers := map[string]surface.Driver{}
	for name, settings := range cfg.Drivers {
		factory, ok := surface.Lookup(name)
		if !ok {
			return cfg, nil, fmt.Errorf("drivers: there is no %q in this build of hataori", name)
		}
		d, err := factory(dir, settings)
		if err != nil {
			return cfg, nil, err
		}
		drivers[name] = d
	}
	return cfg, drivers, nil
}

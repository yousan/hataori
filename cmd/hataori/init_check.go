package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/forge"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/plugin"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/discord"
	"github.com/yousan/hataori/internal/workspace"
)

// checkup prints the result of a check, one line per thing looked at.
type checkup struct {
	s   *setup
	bad int
}

func (r *checkup) ok(format string, args ...any) { r.s.say("ok   "+format, args...) }

// fix is something that does not work, with what to do about it.
func (r *checkup) fix(format string, args ...any) {
	r.bad++
	r.s.say("FIX  "+format, args...)
}

// check looks at the setup at root as create would, and writes nothing. ready
// is whether everything was in order.
func (s *setup) check(ctx context.Context, root string) (ready bool, err error) {
	r := &checkup{s: s}
	path := filepath.Join(root, instance.ConfigFile)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		r.fix("There is no setup in %s. Make one with %s", root, s.command("init", root))
		return false, nil
	}
	cfg, err := instance.ReadConfig(root)
	if err != nil {
		r.fix("%s cannot be used: %s. Correct it; every key is in docs/configuration.md.", path, clean(strings.TrimPrefix(err.Error(), "instance: ")))
		return false, nil
	}
	r.ok("%s can be read.", path)
	if err := instance.CheckExisting(root); err != nil {
		r.fix("%s. Move it away; hataori makes its own there.", clean(err.Error()))
	}

	if settings, ok := cfg.Drivers[discord.Name]; ok {
		s.checkDiscord(ctx, r, root, cfg, settings)
	}
	checkRest(r, root, cfg)
	for _, repo := range checkedRepos(cfg) {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if problem := repoProblem(ctx, repo); problem != nil {
			// The address itself stays out: it may have a password in it.
			name := clean(repo)
			if workspace.HasCredentials(repo) {
				name = "A repository"
			}
			r.fix("%s: %s", name, strings.Join(problem, " "))
		} else {
			r.ok("Git can read %s.", clean(repo))
		}
	}
	if len(cfg.Adapters) == 0 {
		r.fix(`adapters: no coding agent is named. Write "adapters": {"claude-code": {}} or "adapters": {"codex": {}}.`)
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Adapters)) {
		settings := cfg.Adapters[name]
		i := slices.IndexFunc(initAgents, func(a initAgent) bool { return a.name == name })
		if i < 0 {
			r.fix("adapters: this build of hataori has no %q. Take it out of the configuration.", name)
			continue
		}
		if p, _ := initAgents[i].problem(ctx, settings); p != "" {
			r.fix("%s", p)
		} else {
			r.ok("%s is installed and logged in.", initAgents[i].title)
		}
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	switch r.bad {
	case 0:
		s.say("Everything is in order. To start hataori: %s", s.command("run", root))
	case 1:
		s.say("1 thing to fix.")
	default:
		s.say("%d things to fix.", r.bad)
	}
	return r.bad == 0, nil
}

// checkRest looks at what init does not write but hataori run reads before it
// starts, with the code that reads it there. It connects to nothing.
func checkRest(r *checkup, root string, cfg *instance.Config) {
	fix := func(err error) {
		r.fix("%s. Correct it; every key is in docs/configuration.md.", clean(strings.TrimPrefix(err.Error(), "config: ")))
	}
	config, err := os.OpenRoot(filepath.Join(root, filepath.Dir(instance.ConfigFile)))
	if err != nil {
		fix(err)
		return
	}
	defer config.Close()
	for _, name := range slices.Sorted(maps.Keys(cfg.Drivers)) {
		if name == discord.Name {
			continue // checkDiscord
		}
		factory, ok := surface.Lookup(name)
		if !ok {
			r.fix("drivers: this build of hataori has no %q. Take it out of the configuration.", name)
		} else if _, err := factory(config, cfg.Drivers[name]); err != nil {
			fix(err)
		} else {
			r.ok("The settings of %s can be read. Its connection was not tried.", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Forges)) {
		factory, ok := forge.Lookup(name)
		if !ok {
			r.fix("forges: this build of hataori has no %q. Take it out of the configuration.", name)
		} else if _, err := factory(config, cfg.Forges[name]); err != nil {
			fix(err)
		} else {
			r.ok("The settings of %s can be read. Its connection was not tried.", name)
		}
	}
	var scopes []string
	for i, scope := range cfg.Scopes {
		scopes = append(scopes, scope.Key)
		if scope.Supervisor == nil {
			continue
		}
		name := scope.Supervisor.Agent
		if _, ok := cfg.Adapters[name]; name != "" && !ok {
			r.fix("scopes[%d].supervisor.agent: %q is not under adapters. Add it there, or name another one.", i, name)
		}
		for j, repo := range scope.Supervisor.Repos {
			if err := workspace.CheckAddress(repo.Address); err != nil {
				fix(fmt.Errorf("scopes[%d].supervisor.repos[%d]: %w", i, j, err))
			}
		}
	}
	if grants, err := plugin.Load(cfg.Plugins, scopes); err != nil {
		fix(err)
	} else if _, err := plugin.ExternalTokens(grants, config.ReadFile); err != nil {
		fix(err)
	}
	if _, err := report.NewTracker(cfg.ReportDSN); err != nil {
		fix(err)
	}
	adapters := map[string]agent.Adapter{}
	for name, settings := range cfg.Adapters {
		if factory, ok := agent.Lookup(name); ok {
			if a, err := factory(settings); err == nil { // check says what is wrong with the others
				adapters[name] = a
			}
		}
	}
	if err := checkRepositoryEnvironment(cfg, adapters); err != nil {
		fix(err)
	}
	// As much of the core as decides which model a fallback runs.
	c := &core.Core{Agent: cfg.Agent, Model: cfg.Model, Effort: cfg.Effort, Agents: map[string]core.AgentDefaults{}, Scopes: map[string]core.Scope{}}
	for name, d := range cfg.AgentDefaults {
		c.Agents[name] = core.AgentDefaults{Model: d.Model, Effort: d.Effort}
	}
	for _, scope := range cfg.Scopes {
		c.Scopes[scope.Key] = core.Scope{Agent: scope.Agent, Model: scope.Model, Effort: scope.Effort}
	}
	if err := checkSupervisorFallbacks(cfg.Scopes, adapters, c); err != nil {
		fix(err)
	}
	if d := cfg.Dashboard; d != nil && d.Web != nil && d.Web.TLSCert != "" {
		top, err := os.OpenRoot(root)
		if err != nil {
			fix(err)
			return
		}
		defer top.Close()
		if _, err := loadCert(top, d.Web.Key, d.Web.TLSCert, d.Web.TLSKey); err != nil {
			fix(err)
		}
	}
}

// checkedRepos are the repositories the configuration's enabled scopes name
// for this machine, each once.
func checkedRepos(cfg *instance.Config) []string {
	var out []string
	for _, scope := range cfg.Scopes {
		if !scope.Enabled || scope.Repo == "" || slices.Contains(out, scope.Repo) {
			continue
		}
		if scope.Machines != nil && !slices.Contains(scope.Machines, "local") {
			continue // cloned on another machine, with that one's keys
		}
		out = append(out, scope.Repo)
	}
	return out
}

func (s *setup) checkDiscord(ctx context.Context, r *checkup, root string, cfg *instance.Config, settings []byte) {
	dir := filepath.Join(root, filepath.Dir(instance.ConfigFile))
	var named discord.Settings
	if json.Unmarshal(settings, &named) == nil && filepath.IsLocal(named.TokenFile) {
		path := filepath.Join(dir, named.TokenFile)
		st, err := os.Stat(path)
		switch {
		case err != nil:
			r.fix("The bot token's file %s cannot be read. Put the token in it.", path)
			return
		case st.Mode().Perm()&0o077 != 0:
			r.fix("Other users can read the bot token. Run chmod 600 %s", shellWord(path))
		default:
			r.ok("Only you can read the bot token.")
		}
	}
	config, err := os.OpenRoot(dir)
	if err != nil {
		r.fix("%s cannot be read: %s.", dir, clean(err.Error()))
		return
	}
	defer config.Close()
	d, err := discord.New(config, settings)
	if err != nil {
		r.fix("The Discord settings cannot be used: %s.", clean(err.Error()))
		return
	}
	look, configured, ok := discord.InspectDriver(d)
	if !ok {
		r.fix("The bot token's file does not hold a bot token. Put the token in it.")
		return
	}
	if s.discordURL != "" {
		look.URL = s.discordURL
	}
	bot, err := look.Bot(ctx)
	if errors.Is(err, discord.ErrToken) {
		r.fix("%v. Get a new one on the bot's page at https://discord.com/developers/applications and put it in the token's file.", err)
		return
	}
	if err != nil {
		r.fix("The bot could not be checked: %v.", err)
		return
	}
	if bot.ID != configured {
		r.fix("The token belongs to %s, whose id is %s, but bot_id is %s. Correct one of them.", clean(bot.Name), bot.ID, configured)
	} else {
		r.ok("The bot is %s.", clean(bot.Name))
	}
	app, err := look.Application(ctx)
	if err != nil {
		r.fix("The bot's settings could not be checked: %v.", err)
		return
	}
	if app.MessageContent {
		r.ok("The bot may read the text of messages.")
	} else {
		r.fix("The bot may not read the text of messages. %s", messageContentFix(app))
	}
	servers, err := look.Servers(ctx)
	if err != nil {
		r.fix("The bot's servers could not be checked: %v.", err)
		return
	}
	if len(servers) == 0 {
		r.fix("The bot is not in a server. Add it with %s", app.InviteURL())
		return
	}
	all, err := places(ctx, look, servers, bot.ID)
	if err != nil {
		r.fix("The bot's channels could not be checked: %v.", err)
		return
	}
	for _, scope := range cfg.Scopes {
		if scope.Client != discord.Name || !scope.Enabled {
			continue
		}
		i := slices.IndexFunc(all, func(p place) bool { return p.channel.ID == scope.Key })
		switch {
		case i < 0:
			r.fix("The bot sees no channel with the id %s. Correct the id, or give the bot View Channel there.", clean(scope.Key))
		case !all[i].channel.Text:
			r.fix("%s is not a text channel. Name the id of a text channel in its place.", clean(all[i].channel.Name))
		case len(all[i].channel.Missing) > 0:
			r.fix("%s %s", permissionFix(all[i].channel), permissionHow)
		default:
			r.ok("In #%s the bot has all the permissions it needs.", clean(all[i].channel.Name))
		}
	}
}

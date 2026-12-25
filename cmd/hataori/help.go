package main

import (
	"fmt"
	"io"
)

// usage is what help prints, and any use that is not one: one line per
// command. The commands hataori runs by itself come last.
const usage = `usage: hataori COMMAND [--root DIR] [ARGUMENTS]

Runs coding agents in parallel from chat. Everything about one instance lies in
its root directory: --root DIR, or the environment variable HATAORI_ROOT.

Start here:
  init                         set hataori up, one question at a time
  init --check                 check a setup that is there; changes nothing
  run [--native]               run hataori until Ctrl-C; its log goes to this terminal

Look at a running instance:
  threads                      one line per thread
  thread NUMBER                one thread
  events [--after N] [--follow]
                               the event log
  attach NUMBER                this terminal on the agent's; Ctrl-\ leaves it
  signin [--web]               a single-use link into the dashboard
  report NUMBER                a private draft of an issue about a failed thread

Act on a thread:
  stop NUMBER                  interrupt its running turn
  close NUMBER                 end its agent; the workspace stays
  reopen NUMBER                take it back after close or remove
  remove NUMBER                move the workspace of a closed thread into the trash
  take WINDOW --scope SCOPE [--key KEY]
                               make a thread of a window you started yourself
  release NUMBER               let such a window go
  trusts                       the files you trusted from chat
  untrust ID                   withdraw one of them

Set up:
  dashboard-setup ACTION       the dashboard's local setup; ACTION help tells more
  plugin                       write the plugin for windows you start yourself
  connect [[user@]host] [--root DIR] [--hataori PATH] [--port N]
                               on your own machine: the dashboard of an instance elsewhere
  worker main-id|init|run --root DIR --main ID [--installation ID]
  worker install|upgrade|run-selected|service-template --prefix DIR ...
                               another machine that runs agents for an instance

  version                      this binary's version
  help                         this text

Run by hataori itself:
  mcp --scope SCOPE [--output-max BYTES]
  host STATE-DIR
  hook [--wait] [--timeout DURATION]
  hook --window --root DIR
  statusline --last FILE [--run COMMAND]

The settings: https://github.com/yousan/hataori/blob/main/docs/configuration.md`

// noRoot tells a person that the command name was given no instance root,
// and how to give it one.
func noRoot(stderr io.Writer, name string) int {
	fmt.Fprintf(stderr, `hataori: %s needs the instance's root directory, the one that holds config/hataori.json, and neither --root nor HATAORI_ROOT gives it.
For this command, add:    --root "$HOME/hataori-instance"
For the whole terminal:   export HATAORI_ROOT="$HOME/hataori-instance"
Not set up yet? Run:      hataori init
`, name)
	return exitUsage
}

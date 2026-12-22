package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/worker"
	"github.com/yousan/hataori/internal/workerproto"
)

const workerUsage = "usage: hataori worker main-id|init|run --root DIR --main ID [--installation ID] | hataori worker install|upgrade --prefix DIR --manifest FILE --signature FILE --trust-key FILE --artifacts DIR | hataori worker run-selected --prefix DIR --root DIR --main ID --installation ID | hataori worker service-template --prefix DIR --manager systemd-user|launch-agent --root DIR --main ID --installation ID"

func workerMain(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, workerUsage)
		return exitUsage
	}
	mode := args[0]
	// Installation is an explicit operator command on the worker itself. No
	// daemon, reconnect or resident path reaches these modes.
	switch mode {
	case "install", "upgrade":
		return workerInstallMain(args[1:], stdout, stderr)
	case "run-selected":
		return workerRunSelected(args[1:], stderr)
	case "service-template":
		return workerServiceTemplateMain(args[1:], stdout, stderr)
	}
	fs := flag.NewFlagSet("worker "+mode, flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", "", "worker root; must be explicit, never HATAORI_ROOT")
	main := fs.String("main", "", "registered main installation identity")
	installation := fs.String("installation", "", "expected worker installation identity (run)")
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 || *root == "" || *main == "" && mode != "main-id" {
		return exitUsage
	}
	switch mode {
	case "main-id":
		if *main != "" || *installation != "" {
			return exitUsage
		}
		id, err := store.ReadMainIdentity(ctx, *root)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		fmt.Fprintln(stdout, id)
		return 0
	case "init":
		if *installation != "" {
			return exitUsage
		}
		binding, err := worker.Initialize(*root, *main)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		if err := json.NewEncoder(stdout).Encode(binding); err != nil {
			return exitError
		}
		return 0
	case "run":
		if *installation == "" {
			return exitUsage
		}
		// Future host and hook launches use this exact file. Started through
		// run-selected it is the selected versioned binary, never a path that
		// a later upgrade replaces.
		exe, err := os.Executable()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		r, err := worker.Open(*root, workerproto.Binding{Main: *main, Worker: *installation}, worker.Options{HostCommand: host.Command{Path: exe, Args: []string{"host"}, Env: []string{}}})
		if err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		defer r.Close()
		if _, err := r.Listen(); err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		if err := json.NewEncoder(stdout).Encode(map[string]string{"resident": "listening", "protocol": workerproto.Version, "executable": exe}); err != nil {
			return exitError
		}
		if err := r.Serve(ctx); err != nil {
			fmt.Fprintln(stderr, err)
			return exitError
		}
		return 0
	default:
		return exitUsage
	}
}

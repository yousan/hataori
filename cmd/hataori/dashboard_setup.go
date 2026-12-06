package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/dashboardsetup"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/wire"
)

func configureLocalDashboardSetup(ctx context.Context, root *os.Root, cfg *instance.Config, st *store.Store, c *core.Core) error {
	s := &dashboardsetup.Service{Store: st, Read: func() ([]byte, error) { return instance.ReadDashboardSource(root) }}
	s.Ready = func(listen string) bool {
		d, ok := c.SignIn.(interface{ LocalReady(string) bool })
		return ok && d.LocalReady(listen)
	}
	data, err := s.Read()
	if err != nil {
		return err
	}
	effective, err := dashboardsetup.Effective(ctx, st, data)
	if err != nil {
		return err
	}
	parsed, err := instance.ParseConfig(effective)
	if err != nil {
		return fmt.Errorf("dashboard setup: effective configuration invalid")
	}
	// Only the approved dashboard setting is projected, preserving already
	// configured adapters, scopes, owner and the explicit web selection.
	if parsed.People.Owner() == cfg.People.Owner() {
		cfg.Dashboard = parsed.Dashboard
	}
	c.Setup = s
	return nil
}

func dashboardSetupMain(ctx context.Context, args []string, out, errs io.Writer) int {
	return dashboardSetupCLI(ctx, args, out, errs, func(root string) (control.API, func(), error) {
		c, err := wire.Dial(root)
		if err != nil {
			return nil, nil, err
		}
		return c, func() { c.Close() }, nil
	})
}

// The CLI adapter uses the same authenticated operation, with no offline
// permission bypass. Tests supply an in-memory daemon, never a live socket.
func dashboardSetupCLI(ctx context.Context, args []string, out, errs io.Writer, dial func(string) (control.API, func(), error)) int {
	f := flag.NewFlagSet("dashboard-setup", flag.ContinueOnError)
	f.SetOutput(errs)
	root := f.String("root", os.Getenv("HATAORI_ROOT"), "instance root")
	listen := f.String("listen", "", "explicit loopback listen address for plan")
	if err := f.Parse(args); err != nil {
		return exitUsage
	}
	a := f.Args()
	if *root == "" || len(a) < 1 || len(a) > 3 {
		fmt.Fprintln(errs, "usage: hataori dashboard-setup --root DIR [--listen ADDRESS] help|plan|status|resume|apply|cancel|request-review|approve|deny|revoke [REFERENCE] [VERSION]")
		return exitUsage
	}
	r := control.DashboardSetupRequest{Action: a[0], Listen: *listen}
	if len(a) > 1 {
		r.Reference = a[1]
	}
	if len(a) > 2 {
		r.Version = a[2]
	}
	if r.Action == "plan" {
		var key [16]byte
		if _, err := rand.Read(key[:]); err != nil {
			return exitError
		}
		r.Key = "cli:" + hex.EncodeToString(key[:])
	}
	c, closeClient, err := dial(*root)
	if err != nil {
		fmt.Fprintln(errs, "dashboard setup: daemon unavailable; use the private config-file fallback and resume after restart")
		return exitError
	}
	defer closeClient()
	s, err := c.DashboardSetup(ctx, r)
	if err != nil {
		fmt.Fprintln(errs, err)
		return exitError
	}
	if err := json.NewEncoder(out).Encode(s); err != nil {
		return exitError
	}
	return 0
}

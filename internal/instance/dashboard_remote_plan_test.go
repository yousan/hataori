package instance

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestRemoteDashboardPlanRoutesAndRoundTrip(t *testing.T) {
	// These are isolated config/intent fixtures, not service or agent output.
	for _, dashboard := range []string{"", `,"dashboard":{"listen":"127.0.0.1:7466","web":{"listen":"127.0.0.1:9443","url":"https://dashboard.example","proxy":"127.0.0.1"}}`} {
		data := []byte(strings.TrimSuffix(validConfig, "}") + dashboard + "}")
		for _, choice := range []RemoteDashboardChoice{
			{RemoteRouteSSH, RemoteDeviceComputer, "http://localhost:8765"},
			{RemoteRouteSSH, RemoteDeviceComputer, "http://127.0.0.1:8765/"},
			{RemoteRouteSSH, RemoteDeviceComputer, "http://[::1]:8765"},
			{RemoteRouteVPN, RemoteDeviceComputer, "https://dashboard.example"},
			{RemoteRouteVPN, RemoteDevicePhone, "https://100.64.0.1"},
			{RemoteRouteVPN, RemoteDevicePhone, "https://100.127.255.255"},
			{RemoteRouteVPN, RemoteDevicePhone, "https://[::ffff:100.64.0.1]"},
			{RemoteRouteVPN, RemoteDevicePhone, "https://[fd00::1]:9443"},
			{RemoteRouteHTTPS, RemoteDeviceComputer, "https://10.0.0.1"},
			{RemoteRouteHTTPS, RemoteDeviceComputer, "https://172.16.0.1"},
			{RemoteRouteHTTPS, RemoteDeviceComputer, "https://172.31.255.255"},
			{RemoteRouteHTTPS, RemoteDeviceComputer, "https://[::ffff:10.0.0.1]"},
			{RemoteRouteHTTPS, RemoteDevicePhone, "https://dashboard.example/"},
		} {
			t.Run(choice.Route+"/"+choice.Device+"/"+choice.URL, func(t *testing.T) {
				before := bytes.Clone(data)
				plan, err := PlanRemoteDashboard(data, choice)
				if err != nil {
					t.Fatal(err)
				}
				if plan.Choice != choice || plan.Status != RemotePlanUnverified || plan.BaseVersion == "" || plan.Version == "" {
					t.Fatalf("incomplete or ready plan: %+v", plan)
				}
				action := RemoteActionPrivateRoute
				if choice.Route == RemoteRouteSSH {
					action = RemoteActionSSH
				}
				if plan.NextAction != action {
					t.Fatal("missing explicit owner action")
				}
				encoded, err := json.Marshal(plan)
				if err != nil {
					t.Fatal(err)
				}
				var restored RemoteDashboardPlan
				if err := json.Unmarshal(encoded, &restored); err != nil || restored != plan {
					t.Fatal("round trip changed identity", err)
				}
				if err := ValidateRemoteDashboardPlan(data, restored); err != nil {
					t.Fatal(err)
				}
				again, err := PlanRemoteDashboard(data, choice)
				if err != nil || again != plan || !bytes.Equal(before, data) {
					t.Fatal("planning was not deterministic or modified source")
				}
				for _, secret := range []string{"owner-1", "hook-1", "anything", "signin", "token", "proxy", "listen"} {
					if bytes.Contains(encoded, []byte(secret)) {
						t.Fatal("plan retained source configuration or credential material")
					}
				}
			})
		}
	}
}

func TestRemoteDashboardPlanFreshnessAndEditedIntent(t *testing.T) {
	data := []byte(validConfig)
	plan, err := PlanRemoteDashboard(data, RemoteDashboardChoice{RemoteRouteVPN, RemoteDeviceComputer, "https://dashboard.example"})
	if err != nil {
		t.Fatal(err)
	}
	changed := append(bytes.Clone(data), '\n')
	if err := ValidateRemoteDashboardPlan(changed, plan); !errors.Is(err, ErrRemotePlanStale) {
		t.Fatal("stale source accepted", err)
	}
	fresh, err := PlanRemoteDashboard(changed, plan.Choice)
	if err != nil || fresh.BaseVersion == plan.BaseVersion || fresh.Version == plan.Version || fresh.Status != RemotePlanUnverified {
		t.Fatal("new source retained old identity or became ready")
	}
	for _, edit := range []func(*RemoteDashboardPlan){
		func(p *RemoteDashboardPlan) { p.BaseVersion = "edited" },
		func(p *RemoteDashboardPlan) { p.Version = "edited" },
		func(p *RemoteDashboardPlan) { p.Choice.Device = RemoteDevicePhone },
		func(p *RemoteDashboardPlan) { p.Choice.Route = RemoteRouteHTTPS },
		func(p *RemoteDashboardPlan) { p.Choice.URL = "https://other.example" },
		func(p *RemoteDashboardPlan) { p.Status = "ready" },
		func(p *RemoteDashboardPlan) { p.Status = "" },
		func(p *RemoteDashboardPlan) { p.NextAction = "approve-access" },
	} {
		edited := plan
		edit(&edited)
		if err := ValidateRemoteDashboardPlan(data, edited); !errors.Is(err, ErrRemotePlanStale) {
			t.Fatal("edited intent accepted", err)
		}
		// Rebuilding a legitimate changed choice gets a distinct identity.
		if edited.Choice != plan.Choice {
			rebuilt, err := PlanRemoteDashboard(data, edited.Choice)
			if err != nil || rebuilt.Version == plan.Version {
				t.Fatal("choice was not bound into fingerprint")
			}
		}
	}
}

func TestRemoteDashboardPlanRejectsPublicFallbackAndCredentials(t *testing.T) {
	for _, choice := range []RemoteDashboardChoice{
		{"public", RemoteDeviceComputer, "https://dashboard.example"},
		{"funnel", RemoteDevicePhone, "https://dashboard.example"},
		{"", RemoteDeviceComputer, "https://dashboard.example"},
		{RemoteRouteSSH, RemoteDevicePhone, "http://localhost:7466"},
		{RemoteRouteSSH, "instance", "http://localhost:7466"},
		{RemoteRouteSSH, "", "http://localhost:7466"},
		{RemoteRouteSSH, RemoteDeviceComputer, "http://192.168.1.1:7466"},
		{RemoteRouteSSH, RemoteDeviceComputer, "https://localhost:7466"},
		{RemoteRouteSSH, RemoteDeviceComputer, "http://[localhost]:7466"},
		{RemoteRouteSSH, RemoteDeviceComputer, "http://[127.0.0.1]:7466"},
		{RemoteRouteSSH, RemoteDeviceComputer, "http://[::1%25eth0]:7466"},
	} {
		if plan, err := PlanRemoteDashboard([]byte(validConfig), choice); !errors.Is(err, ErrRemotePlanInvalid) || plan != (RemoteDashboardPlan{}) {
			t.Fatalf("unsafe choice accepted: %+v", choice)
		}
	}
	for _, address := range []string{
		"", " https://dashboard.example", "https://dashboard.example ",
		"https://user:private-sentinel@dashboard.example", "https://dashboard.example/?token=private-sentinel",
		"https://dashboard.example/#private-sentinel", "https://dashboard.example/signin",
		"https://dashboard.example/private-sentinel", "https://dashboard.example/?", "https://dashboard.example/#",
		"https://dashboard.example/%2f", "https://dashboard.example:0", "https://dashboard.example:65536",
		"https://dashboard.example:", "//dashboard.example", "http://dashboard.example", "https:dashboard.example",
		"https://8.8.8.8", "https://[2606:4700:4700::1111]", "https://[::ffff:8.8.8.8]",
		"https://0.0.0.0", "https://[::]", "https://169.254.1.1", "https://[fe80::1%25eth0]",
		"https://localhost", "https://127.0.0.1", "https://[::1]", "https://224.0.0.1",
		"https://LOCALHOST", "https://dashboard.localhost", "https://Dashboard.LOCALHOST", "https://a.b.localhost:9443",
		"https://100.63.255.255", "https://100.128.0.1", "https://172.15.0.1", "https://172.32.0.1", "https://192.169.0.1",
		"https://2130706433", "https://127.1", "https://-bad.example", "https://bad..example",
		"https://0x8.8.8.8", "https://0x7f.0.0.1", "https://0x08080808", "https://8.8.8.0x8",
		"https://010.010.010.010", "https://[dashboard.example]", "https://[10.0.0.1]",
		"https://dashboard.example.", "https://dash_board.example", "https://[not-an-ip]",
	} {
		for _, route := range []string{RemoteRouteVPN, RemoteRouteHTTPS} {
			plan, err := PlanRemoteDashboard([]byte(validConfig), RemoteDashboardChoice{route, RemoteDevicePhone, address})
			if !errors.Is(err, ErrRemotePlanInvalid) || plan != (RemoteDashboardPlan{}) || strings.Contains(err.Error(), "private-sentinel") {
				t.Fatalf("unsafe URL accepted or leaked: %q", address)
			}
		}
	}
}

func TestRemoteDashboardPlanRejectsInvalidSourceWithoutEcho(t *testing.T) {
	choice := RemoteDashboardChoice{RemoteRouteVPN, RemoteDeviceComputer, "https://dashboard.example"}
	for _, data := range []string{
		`{"owner":"private-sentinel",`, `null`, `{}`, validConfig + `{}`,
		strings.TrimSuffix(validConfig, "}") + `,"owner":"private-sentinel"}`,
	} {
		plan, err := PlanRemoteDashboard([]byte(data), choice)
		if !errors.Is(err, ErrRemotePlanInvalid) || plan != (RemoteDashboardPlan{}) || strings.Contains(err.Error(), "private-sentinel") {
			t.Fatal("invalid configuration accepted or echoed")
		}
	}
}

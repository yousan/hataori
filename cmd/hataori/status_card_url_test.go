package main

import (
	"github.com/yousan/hataori/internal/instance"
	"testing"
)

func TestStatusCardDashboardRequiresConfiguredURL(t *testing.T) {
	for _, tc := range []struct {
		d    *instance.Dashboard
		want string
	}{
		{nil, ""},
		{&instance.Dashboard{Local: &instance.DashboardLocal{Listen: "127.0.0.1:1234"}}, ""},
		{&instance.Dashboard{Web: &instance.DashboardWeb{Listen: "127.0.0.1:1234"}}, ""},
		{&instance.Dashboard{Local: &instance.DashboardLocal{URL: "http://localhost:1234"}}, "http://localhost:1234"},
		{&instance.Dashboard{Web: &instance.DashboardWeb{URL: "https://dash.example.com"}, Local: &instance.DashboardLocal{URL: "http://localhost:1234"}}, "https://dash.example.com"},
	} {
		if got := statusCardDashboardURL(tc.d); got != tc.want {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}
}

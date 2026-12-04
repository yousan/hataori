package main

import "github.com/yousan/hataori/internal/instance"

// A listener's inferred address is not a configured chat navigation URL.
// Dashboard startup validates these bases before front ends are initialized.
func statusCardDashboardURL(d *instance.Dashboard) string {
	if d == nil {
		return ""
	}
	if d.Web != nil && d.Web.URL != "" {
		return d.Web.URL
	}
	if d.Local != nil {
		return d.Local.URL
	}
	return ""
}

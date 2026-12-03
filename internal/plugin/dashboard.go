package plugin

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/registry"
)

var _ control.PluginDashboard = (*Dispatcher)(nil)

// SetDashboardViews activates effective config grants, never plugin requests.
// Config currently activates at daemon start. Replacements/revocations are
// atomic and do not alter existing hook, operation or conversation grants.
func (d *Dispatcher) SetDashboardViews(grants []Grant) {
	views := map[string]map[string]control.PluginView{}
	var order []control.PluginView
	for _, g := range grants {
		if registry.ValidName(g.ID) != nil {
			continue
		}
		for _, v := range g.DashboardViews {
			if v.Plugin != g.ID || v.Audience != "owner" || registry.ValidName(v.ID) != nil || !control.ValidPluginViewTitle(v.Title) {
				continue
			}
			if views[g.ID] == nil {
				views[g.ID] = map[string]control.PluginView{}
			}
			v.Metrics = slices.Clone(v.Metrics)
			views[g.ID][v.ID] = v
			order = append(order, v)
		}
	}
	d.mu.Lock()
	d.views = views
	d.viewOrder = order
	d.viewRevision++
	d.mu.Unlock()
}

func (d *Dispatcher) Views() []control.PluginView {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []control.PluginView{}
	// Stable configured plugin/view order, independent of map iteration.
	for _, v := range d.viewOrder {
		current, ok := d.views[v.Plugin][v.ID]
		if !ok {
			continue
		}
		current.Metrics = slices.Clone(current.Metrics)
		out = append(out, current)
	}
	return out
}

func (d *Dispatcher) Granted(plugin, view string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.views[plugin][view]
	return ok
}

// boundedViewData avoids allocating a typed series for an oversized response.
type boundedViewData struct{ control.PluginViewData }

func (d *boundedViewData) UnmarshalJSON(b []byte) error {
	if len(b) > control.MaxPluginViewBytes {
		return control.ErrPluginViewUnavailable
	}
	return json.Unmarshal(b, &d.PluginViewData)
}

func (d *Dispatcher) Read(ctx context.Context, r control.PluginViewRequest) (control.PluginViewData, error) {
	d.mu.Lock()
	revision := d.viewRevision
	d.mu.Unlock()
	if !d.Granted(r.Plugin, r.View) {
		return control.PluginViewData{}, control.ErrPluginViewUnavailable
	}
	conn := d.conn(r.Plugin)
	if conn == nil {
		return control.PluginViewData{}, control.ErrPluginViewUnavailable
	}
	read, cancel := context.WithTimeout(ctx, DefaultTimeout)
	defer cancel()
	var out boundedViewData
	err := conn.Request(read, control.OpPluginView, control.PluginViewCall{View: r.View, Query: r.Query, Left: left(read)}, &out)
	d.mu.Lock()
	changed := revision != d.viewRevision
	d.mu.Unlock()
	select {
	case <-conn.Done():
		return control.PluginViewData{}, control.ErrPluginViewUnavailable
	default:
	}
	if err != nil || read.Err() != nil || changed || !d.Granted(r.Plugin, r.View) || out.Validate(r.Query) != nil {
		d.log.Info("plugin dashboard unavailable", "plugin", r.Plugin, "view", r.View)
		return control.PluginViewData{}, control.ErrPluginViewUnavailable
	}
	return out.PluginViewData, nil
}

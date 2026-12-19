package core

import (
	"context"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/control"
)

type pluginViewKey struct{ plugin, view string }

func (a *api) PluginViews(ctx context.Context) ([]control.PluginView, error) {
	if err := a.check(control.OpRead, "PluginViews", ""); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := []control.PluginView{}
	if a.c.PluginDashboard == nil {
		return out, nil
	}
	for _, v := range a.c.PluginDashboard.Views() {
		if err := a.check(control.OpRead, "PluginView", "", pluginViewKey{v.Plugin, v.ID}); err != nil {
			continue
		}
		out = append(out, v)
	}
	return out, nil
}

func (a *api) PluginView(ctx context.Context, r control.PluginViewRequest) (control.PluginViewData, error) {
	key := pluginViewKey{r.Plugin, r.View}
	if err := a.check(control.OpRead, "PluginView", "", key); err != nil {
		return control.PluginViewData{}, err
	}
	if err := r.Query.Validate(); err != nil {
		return control.PluginViewData{}, fmt.Errorf("%w: %s", control.ErrPluginViewQuery, err)
	}
	read, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	d, err := a.c.PluginDashboard.Read(read, r)
	// A read cannot retain authority after its owner or exact grant changes.
	if check := a.check(control.OpRead, "PluginView", "", key); check != nil {
		return control.PluginViewData{}, check
	}
	if err != nil || read.Err() != nil || d.Validate(r.Query) != nil {
		return control.PluginViewData{}, control.ErrPluginViewUnavailable
	}
	return d, nil
}

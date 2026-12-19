package wire

import (
	"context"

	"github.com/yousan/hataori/internal/control"
)

func init() {
	operations["PluginViews"] = operation{struct{}{}, []control.PluginView{}, func(ctx context.Context, api control.API, args func(any) error) (any, error) {
		return api.PluginViews(ctx)
	}}
	operations["PluginView"] = operation{control.PluginViewRequest{}, control.PluginViewData{}, func(ctx context.Context, api control.API, args func(any) error) (any, error) {
		var r control.PluginViewRequest
		if err := args(&r); err != nil {
			return nil, err
		}
		return api.PluginView(ctx, r)
	}}
	requests[control.OpPluginView] = struct{ args, result any }{control.PluginViewCall{}, control.PluginViewData{}}
}

func (c *Client) PluginViews(ctx context.Context) ([]control.PluginView, error) {
	var out []control.PluginView
	err := c.call(ctx, "PluginViews", struct{}{}, &out)
	return out, err
}

func (c *Client) PluginView(ctx context.Context, r control.PluginViewRequest) (control.PluginViewData, error) {
	var out control.PluginViewData
	err := c.call(ctx, "PluginView", r, &out)
	return out, err
}

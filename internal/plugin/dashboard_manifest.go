package plugin

import (
	"fmt"
	"slices"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/registry"
)

func viewTitle(o object) (control.PluginViewTitle, error) {
	raw, ok, err := o.value("title")
	if err != nil {
		return control.PluginViewTitle{}, err
	}
	if !ok {
		return control.PluginViewTitle{}, o.missing("title")
	}
	x, err := readObject(o.prefix, o.at("title"), raw, []string{"en", "ja"})
	if err != nil {
		return control.PluginViewTitle{}, err
	}
	en, err := x.required("en")
	if err != nil {
		return control.PluginViewTitle{}, err
	}
	ja, err := x.required("ja")
	if err != nil {
		return control.PluginViewTitle{}, err
	}
	t := control.PluginViewTitle{EN: en, JA: ja}
	if !control.ValidPluginViewTitle(t) {
		return t, o.fail("title", "requires bounded plain English and Japanese labels")
	}
	return t, nil
}

func manifestViews(o object, plugin string) ([]control.PluginView, error) {
	list, _, err := o.list("dashboard_views")
	if err != nil {
		return nil, err
	}
	if len(list) > 8 {
		return nil, o.fail("dashboard_views", "at most 8 views")
	}
	var views []control.PluginView
	seen := map[string]bool{}
	for i, raw := range list {
		x, err := readObject(o.prefix, o.at(fmt.Sprintf("dashboard_views[%d]", i)), raw, []string{"id", "title", "audience", "metrics"})
		if err != nil {
			return nil, err
		}
		id, err := x.required("id")
		if err != nil {
			return nil, err
		}
		if registry.ValidName(id) != nil || len(id) > 64 || seen[id] {
			return nil, x.fail("id", "requires a unique view name of at most 64 bytes")
		}
		seen[id] = true
		title, err := viewTitle(x)
		if err != nil {
			return nil, err
		}
		audience, err := x.required("audience")
		if err != nil {
			return nil, err
		}
		if audience != "owner" {
			return nil, x.fail("audience", "only owner is supported")
		}
		v := control.PluginView{Plugin: plugin, ID: id, Title: title, Audience: audience}
		metrics, _, err := x.list("metrics")
		if err != nil {
			return nil, err
		}
		if len(metrics) > 32 {
			return nil, x.fail("metrics", "at most 32 metric descriptors")
		}
		for j, raw := range metrics {
			m, err := readObject(o.prefix, x.at(fmt.Sprintf("metrics[%d]", j)), raw, []string{"id", "title"})
			if err != nil {
				return nil, err
			}
			mid, err := m.required("id")
			if err != nil {
				return nil, err
			}
			if !control.ValidPluginMetric(mid) || slices.ContainsFunc(v.Metrics, func(other control.PluginViewMetric) bool { return other.ID == mid }) {
				return nil, m.fail("id", "requires a unique bounded metric identifier")
			}
			title, err := viewTitle(m)
			if err != nil {
				return nil, err
			}
			v.Metrics = append(v.Metrics, control.PluginViewMetric{ID: mid, Title: title})
		}
		views = append(views, v)
	}
	return views, nil
}

// Unlike existing operation narrowing, dashboard publishing is explicitly
// opt-in: omitting the config field grants no view.
func grantViews(o object, asked []control.PluginView) ([]control.PluginView, error) {
	ids, _, err := o.names("dashboard_views", func(id string) string {
		if !slices.ContainsFunc(asked, func(v control.PluginView) bool { return v.ID == id }) {
			return fmt.Sprintf("%q is not a declared dashboard view", id)
		}
		return ""
	})
	if err != nil {
		return nil, err
	}
	var out []control.PluginView
	for _, id := range ids {
		v := asked[slices.IndexFunc(asked, func(v control.PluginView) bool { return v.ID == id })]
		v.Metrics = slices.Clone(v.Metrics)
		out = append(out, v)
	}
	return out, nil
}

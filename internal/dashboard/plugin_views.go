package dashboard

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/yousan/hataori/internal/control"
)

const (
	PluginViewsPath = "/api/pluginviews"
	PluginViewPath  = "/api/pluginview"
)

func (s *Server) pluginViewRoutes() {
	s.mux.HandleFunc("GET "+PluginViewsPath, s.pluginViews)
	s.mux.HandleFunc("GET "+PluginViewPath, s.pluginView)
}

func (s *Server) pluginViews(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	views, err := api(r).PluginViews(r.Context())
	if err != nil {
		s.apiError(w, err)
		return
	}
	if views == nil {
		views = []control.PluginView{}
	}
	writeJSON(w, views)
}

func (s *Server) pluginView(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	integer := func(name string) int64 {
		v, err := strconv.ParseInt(q.Get(name), 10, 64)
		if err != nil {
			return -1
		}
		return v
	}
	out, err := api(r).PluginView(r.Context(), control.PluginViewRequest{Plugin: q.Get("plugin"), View: q.Get("view"), Query: control.PluginViewQuery{Metric: q.Get("metric"), From: integer("from"), To: integer("to"), Step: integer("step"), Host: q.Get("host")}})
	switch {
	case errors.Is(err, control.ErrPluginViewQuery):
		http.Error(w, "invalid plugin view query", http.StatusBadRequest)
	case errors.Is(err, control.ErrPluginViewUnavailable):
		http.Error(w, "plugin view unavailable", http.StatusServiceUnavailable)
	case err != nil:
		s.apiError(w, err)
	default:
		writeJSON(w, out)
	}
}

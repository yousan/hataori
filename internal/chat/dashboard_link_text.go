package chat

import (
	"embed"
	"errors"
	"io/fs"
	"net"
	"net/url"
	"strings"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/dashboard.json
var dashboardTextFiles embed.FS

var loadDashboardText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(dashboardTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// errUnusableDashboardLink is returned for a candidate link that is not an
// http or https URL with a host and without user info.
var errUnusableDashboardLink = errors.New("dashboard link: not a usable listener URL")

// dashboardLinkTextIn is dashboardLinkText in an explicit language (en or
// ja), for the candidate link and the instance host label given. It refuses
// the same links, picks the same localhost or web guidance, and shows host
// only when validDashboardHost accepts it. The link is appended once as it
// is; neither value is read as a template. It neither makes, fetches nor
// stores a link and writes nothing anywhere.
func dashboardLinkTextIn(language, link, host string) (string, error) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", errUnusableDashboardLink
	}
	c, err := loadDashboardText()
	if err != nil {
		return "", err
	}
	type part struct {
		id     string
		params map[string]string
	}
	parts := []part{{id: "dashboard.link.intro"}}
	name := u.Hostname()
	if ip := net.ParseIP(name); strings.EqualFold(name, "localhost") || (ip != nil && ip.IsLoopback()) {
		if validDashboardHost(host) {
			parts = append(parts, part{"dashboard.link.instance_host", map[string]string{"host": host}})
		} else {
			parts = append(parts, part{id: "dashboard.link.unknown_host"})
		}
		parts = append(parts, part{id: "dashboard.link.local_device"})
	} else {
		parts = append(parts, part{id: "dashboard.link.web"})
	}
	var guidance strings.Builder
	for _, p := range parts {
		s, err := c.Render(p.id, language, p.params)
		if err != nil {
			return "", err
		}
		guidance.WriteString(s)
	}
	return c.Render("dashboard.link.compose", language, map[string]string{"guidance": guidance.String(), "link": link})
}

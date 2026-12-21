package chat

import (
	"embed"
	"io/fs"
	"strconv"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/dashboard.json
var dashboardOwnerNoticeTextFiles embed.FS

var loadDashboardOwnerNoticeText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(dashboardOwnerNoticeTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// DashboardOwnerNoticeText formats explicit notice values without selecting a
// recipient or granting access. The caller enforces input and message limits.
func DashboardOwnerNoticeText(language, requester, identity, scope, route, reference, version string) (string, error) {
	c, err := loadDashboardOwnerNoticeText()
	if err != nil {
		return "", err
	}
	return c.Render("dashboard.owner.notice", language, map[string]string{
		"requesterQuoted": strconv.Quote(requester),
		"identityQuoted":  strconv.Quote(identity),
		"scopeQuoted":     strconv.Quote(scope),
		"route":           route,
		"reference":       reference,
		"version":         version,
	})
}

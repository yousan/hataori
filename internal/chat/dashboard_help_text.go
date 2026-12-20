package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/dashboard.json
var dashboardHelpTextFiles embed.FS

var loadDashboardHelpText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(dashboardHelpTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// renderDashboardSetupHelp formats guidance without resolving a recipient or
// changing configuration. language must be explicitly en or ja. commands says
// whether the surface supports commands; trigger is inserted literally otherwise.
func renderDashboardSetupHelp(language string, commands bool, trigger string) (string, error) {
	catalog, err := loadDashboardHelpText()
	if err != nil {
		return "", err
	}
	helpID, againID := "dashboard.setup.help_command", "dashboard.setup.again_command"
	var params map[string]string
	if !commands {
		helpID, againID = "dashboard.setup.text_help", "dashboard.setup.text_again"
		params = map[string]string{"trigger": trigger}
	}
	help, err := catalog.Render(helpID, language, params)
	if err != nil {
		return "", err
	}
	again, err := catalog.Render(againID, language, params)
	if err != nil {
		return "", err
	}
	privateRoute, err := renderDashboardPrivateRouteHelp(language)
	if err != nil {
		return "", err
	}
	return catalog.Render("dashboard.setup.help", language, map[string]string{
		"helpCommand": help, "againCommand": again, "privateRouteHelp": privateRoute,
	})
}

// renderDashboardPrivateRouteHelp formats device and privacy guidance only;
// it does not verify reachability, authorize access or configure a route.
func renderDashboardPrivateRouteHelp(language string) (string, error) {
	catalog, err := loadDashboardHelpText()
	if err != nil {
		return "", err
	}
	return catalog.Render("dashboard.route.help", language, nil)
}

package chat

import (
	"embed"
	"errors"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

// dashboardSetupExplanationKind is a presentation choice supplied by the caller,
// not a setup state or evidence that a listener is ready.
type dashboardSetupExplanationKind string

const (
	dashboardSetupExplanationPlanHelp        dashboardSetupExplanationKind = "plan_help"
	dashboardSetupExplanationRequested       dashboardSetupExplanationKind = "requested"
	dashboardSetupExplanationCancelled       dashboardSetupExplanationKind = "cancelled"
	dashboardSetupExplanationConflict        dashboardSetupExplanationKind = "conflict"
	dashboardSetupExplanationRestartRequired dashboardSetupExplanationKind = "restart_required"
	dashboardSetupExplanationReady           dashboardSetupExplanationKind = "ready"
)

//go:embed textcatalog/data/dashboard.json
var dashboardSetupExplanationFiles embed.FS

var loadDashboardSetupExplanationText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(dashboardSetupExplanationFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// dashboardSetupExplanation renders only the explicit kind, in en or ja. It
// neither interprets backend prose nor observes or changes setup or access.
// Unknown kinds and invalid languages return no explanation and an error.
func dashboardSetupExplanation(kind dashboardSetupExplanationKind, language string) (string, error) {
	var id string
	switch kind {
	case dashboardSetupExplanationPlanHelp:
		id = "dashboard.setup.plan_help"
	case dashboardSetupExplanationRequested:
		id = "dashboard.setup.requested"
	case dashboardSetupExplanationCancelled:
		id = "dashboard.setup.cancelled"
	case dashboardSetupExplanationConflict:
		id = "dashboard.setup.conflict"
	case dashboardSetupExplanationRestartRequired:
		id = "dashboard.setup.restart_required"
	case dashboardSetupExplanationReady:
		id = "dashboard.setup.ready"
	default:
		return "", errors.New("dashboard setup explanation: unknown kind")
	}
	catalog, err := loadDashboardSetupExplanationText()
	if err != nil {
		return "", err
	}
	return catalog.Render(id, language, nil)
}

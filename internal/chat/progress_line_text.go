package chat

import (
	"embed"
	"io/fs"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/activity.json
var progressLineTextFiles embed.FS

var loadProgressLineText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(progressLineTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// progressLineText composes a quiet-gap notice in the explicit language.
// Tool names are ordered by start time; the last name is used literally,
// even when empty. Language selection and delivery belong to the caller.
func progressLineText(language string, elapsed time.Duration, tools []string) (string, error) {
	catalog, err := loadProgressLineText()
	if err != nil {
		return "", err
	}
	id := "activity.progress"
	params := map[string]string{"elapsed": duration(elapsed.Truncate(time.Second))}
	if len(tools) > 0 {
		id = "activity.progress_running"
		params["tool"] = tools[len(tools)-1]
	}
	return catalog.Render(id, language, params)
}

package chat

import (
	"strconv"
	"strings"

	"github.com/yousan/hataori/internal/control"
)

// conversationWaitReference contains only a thread number and an optional
// link that the caller has already approved for the receiving channel.
type conversationWaitReference struct {
	Thread control.ThreadID
	Link   string
}

// conversationWaitText composes a wait line in the explicit catalog language.
// It preserves reference order and link bytes, and never looks up a link.
func conversationWaitText(language string, running []conversationWaitReference) (string, error) {
	catalog, err := loadSupervisionText()
	if err != nil {
		return "", err
	}
	threads := make([]string, 0, len(running))
	for _, reference := range running {
		id := "supervision.wait_thread"
		params := map[string]string{"thread": strconv.FormatInt(int64(reference.Thread), 10)}
		if reference.Link != "" {
			id = "supervision.wait_thread_link"
			params["link"] = reference.Link
		}
		thread, err := catalog.Render(id, language, params)
		if err != nil {
			return "", err
		}
		threads = append(threads, thread)
	}
	return catalog.Render("supervision.capacity_wait", language, map[string]string{"threads": strings.Join(threads, ", ")})
}

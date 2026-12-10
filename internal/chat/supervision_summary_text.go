package chat

import (
	"errors"
	"strconv"
	"strings"
)

// heldReport is one report held for a digest: the time it was held,
// already formatted, and its text as the agent wrote it.
type heldReport struct {
	at   string
	text string
}

// namedCount is one person named during quiet hours: the display name
// that follows "@", and how many times they were named.
type namedCount struct {
	name  string
	times int64
}

// digestText composes one digest of reports, in the order given, in
// language (en or ja). The heading says how many there are; each report is
// its time and text on their own lines, and reports are separated by a
// blank line. Only the heading is translated: times and texts are kept as
// given. It reads nothing and decides nothing about delivery.
func digestText(language string, reports []heldReport) (string, error) {
	if len(reports) == 0 {
		return "", errors.New("supervision digest: no reports")
	}
	c, err := loadSupervisionText()
	if err != nil {
		return "", err
	}
	var head string
	if len(reports) == 1 {
		head, err = c.Render("supervision.digest_one", language, nil)
	} else {
		head, err = c.Render("supervision.digest_many", language, map[string]string{"count": strconv.Itoa(len(reports))})
	}
	if err != nil {
		return "", err
	}
	parts := make([]string, len(reports))
	for i, r := range reports {
		parts[i] = r.at + "\n" + r.text
	}
	return head + "\n\n" + strings.Join(parts, "\n\n"), nil
}

// quietEndedText composes the line that ends quiet hours from the people
// named during them, in the order given and without merging or dropping
// any, in language (en or ja). It only composes text: whom to notify is
// decided by its caller.
func quietEndedText(language string, named []namedCount) (string, error) {
	if len(named) == 0 {
		return "", errors.New("supervision quiet hours: no one named")
	}
	c, err := loadSupervisionText()
	if err != nil {
		return "", err
	}
	parts := make([]string, len(named))
	for i, n := range named {
		var times string
		if n.times > 1 {
			times, err = c.Render("supervision.times", language, map[string]string{"count": strconv.FormatInt(n.times, 10)})
		} else {
			times, err = c.Render("supervision.once", language, nil)
		}
		if err != nil {
			return "", err
		}
		parts[i], err = c.Render("supervision.named", language, map[string]string{"name": n.name, "times": times})
		if err != nil {
			return "", err
		}
	}
	return c.Render("supervision.quiet_ended", language, map[string]string{"names": strings.Join(parts, ", ")})
}

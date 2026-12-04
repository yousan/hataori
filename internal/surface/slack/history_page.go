package slack

import (
	"errors"
	"reflect"
	"sort"
	"strings"

	"github.com/yousan/hataori/internal/surface"
)

// reduceHistoryPages selects normalized messages for one explicit conversation.
// An empty cursor starts at the beginning; otherwise cursors are unsigned decimal
// timestamps with digits on both sides of a dot. No precision is discarded.
// Pages may overlap or arrive in either order. Conflicting copies of a timestamp
// refuse the whole reduction, as do invalid inputs, including before the cursor.
// It neither changes message fields nor advances any durable cursor. Returned
// messages retain their input fields (including slices and pointers).
func reduceHistoryPages(conv surface.Conversation, cursor string, pages [][]surface.Inbound) ([]surface.Inbound, error) {
	if conv.Channel == "" {
		return nil, errors.New("slack: history requires an explicit conversation")
	}
	var after historyTimestamp
	if cursor != "" {
		var ok bool
		after, ok = parseHistoryTimestamp(cursor)
		if !ok {
			return nil, errors.New("slack: invalid history cursor")
		}
	}
	type entry struct {
		stamp historyTimestamp
		msg   surface.Inbound
	}
	seen := make(map[historyTimestamp]surface.Inbound)
	var selected []entry
	for _, page := range pages {
		for _, msg := range page {
			stamp, ok := parseHistoryTimestamp(msg.Cursor)
			if !ok || msg.Ref.Conv != conv || msg.Ref.ID == "" {
				return nil, errors.New("slack: invalid normalized history message")
			}
			if prior, exists := seen[stamp]; exists {
				if !reflect.DeepEqual(prior, msg) {
					return nil, errors.New("slack: conflicting normalized history messages")
				}
				continue
			}
			seen[stamp] = msg
			if cursor == "" || stamp.compare(after) > 0 {
				selected = append(selected, entry{stamp, msg})
			}
		}
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].stamp.compare(selected[j].stamp) < 0 })
	var result []surface.Inbound
	for _, item := range selected {
		result = append(result, item.msg)
	}
	return result, nil
}

// Canonical digit strings permit exact comparison without bounded integers,
// floating point, or time.Time's nanosecond precision limit.
type historyTimestamp struct{ seconds, fraction string }

func parseHistoryTimestamp(raw string) (historyTimestamp, bool) {
	seconds, fraction, dot := strings.Cut(raw, ".")
	if !dot || seconds == "" || fraction == "" {
		return historyTimestamp{}, false
	}
	for _, part := range []string{seconds, fraction} {
		for i := range len(part) {
			if part[i] < '0' || part[i] > '9' {
				return historyTimestamp{}, false
			}
		}
	}
	return historyTimestamp{strings.TrimLeft(seconds, "0"), strings.TrimRight(fraction, "0")}, true
}

func (a historyTimestamp) compare(b historyTimestamp) int {
	if len(a.seconds) < len(b.seconds) {
		return -1
	}
	if len(a.seconds) > len(b.seconds) {
		return 1
	}
	if cmp := strings.Compare(a.seconds, b.seconds); cmp != 0 {
		return cmp
	}
	// Trailing zeroes were removed, so lexicographic fractional comparison is
	// equivalent to comparing right-zero-padded decimal fractions.
	return strings.Compare(a.fraction, b.fraction)
}

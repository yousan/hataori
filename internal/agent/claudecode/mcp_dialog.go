package claudecode

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// Server names containing spaces, terminal marks or control characters
// cannot be compared unambiguously on these screens. Refuse them.
var mcpName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

type mcpNavigation struct {
	names    []string
	cursor   int
	waiting  bool // a move was handed over; wait for its one-line result
	accepted bool // Enter was handed over; never confirm the old screen again
}

// mcpChoices validates the whole captured dialog, not just its header.
// It returns the named servers and cursor/target indexes among choices.
// The multi-server target follows a fully checked, unique list of names.
func mcpChoices(screen []screenLine) (names []string, cursor, target int, ok bool) {
	raw, valid := belowNotice(trimBlank(screen))
	if !valid {
		return nil, 0, 0, false
	}
	lines := slices.DeleteFunc(trimLines(lineTexts(raw)), func(s string) bool { return s == "" })
	if len(lines) < 7 || !isRule(lines[0]) {
		return nil, 0, 0, false
	}
	one, single := strings.CutPrefix(lines[1], "New MCP server found in this project: ")
	var choices []string
	var warning []string
	if single {
		if !mcpName.MatchString(one) || lines[len(lines)-1] != mcpFooters[0] {
			return nil, 0, 0, false
		}
		names, target = []string{one}, 0
		choices = lines[len(lines)-4 : len(lines)-1]
		warning = lines[2 : len(lines)-4]
	} else {
		count, found := strings.CutSuffix(lines[1], " new MCP servers found in this project")
		n, err := strconv.Atoi(count)
		if !found || err != nil || n < 2 || strconv.Itoa(n) != count || n > len(lines)-5 ||
			lines[2] != "Select any you wish to enable." || lines[len(lines)-1] != mcpFooters[1] {
			return nil, 0, 0, false
		}
		target = n
		choices = lines[len(lines)-n-2 : len(lines)-1]
		warning = lines[3 : len(lines)-n-2]
	}
	if joined(warning) != mcpWarning+" Learn more in the MCP documentation." {
		return nil, 0, 0, false
	}
	cursor = -1
	for i, line := range choices {
		if rest, marked := strings.CutPrefix(line, cursorMark+" "); marked {
			if cursor != -1 {
				return nil, 0, 0, false
			}
			cursor, line = i, rest
		}
		if single {
			if line != []string{"Use this MCP server", "Use this and all future MCP servers in this project", "Continue without using this MCP server"}[i] {
				return nil, 0, 0, false
			}
		} else if i == target {
			if line != "Enable selected" {
				return nil, 0, 0, false
			}
		} else {
			name, checked := strings.CutPrefix(line, "[✔] ")
			if !checked || !mcpName.MatchString(name) || slices.Contains(names, name) {
				return nil, 0, 0, false
			}
			names = append(names, name)
		}
	}
	return names, cursor, target, cursor >= 0
}

func (c *codec) refuseMCP(screen []screenLine, reason string) Actions {
	c.scr.done, c.scr.over = true, true
	return c.events(agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart,
		Text: mcpBlockedText(lineTexts(screen), c.cliVersion.Load(), reason)})
}

func (c *codec) answerMCP(screen []screenLine) Actions {
	s := &c.scr
	names, cursor, target, ok := mcpChoices(screen)
	if !ok {
		return c.refuseMCP(screen, "the MCP dialog has an unsupported shape or server name")
	}
	if c.checkMCP == nil {
		return c.refuseMCP(screen, ".mcp.json is not trusted for this start")
	}
	if reason := c.checkMCP(names); reason != "" {
		return c.refuseMCP(screen, reason)
	}
	nav := &s.mcp
	if nav.names != nil && !slices.Equal(nav.names, names) {
		return c.refuseMCP(screen, "the servers changed while answering the MCP dialog")
	}
	if nav.accepted {
		return Actions{}
	}
	if nav.waiting {
		if cursor == nav.cursor {
			return Actions{} // an old cursor is not evidence that the move arrived
		}
		want := nav.cursor + 1
		if target < nav.cursor {
			want = nav.cursor - 1
		}
		if cursor != want {
			return c.refuseMCP(screen, "the MCP cursor moved unexpectedly")
		}
	}
	previous, quiet, looked := *nav, s.quiet, s.looked
	nav.names, nav.cursor, nav.waiting = names, cursor, cursor != target
	nav.accepted = cursor == target
	s.quiet = time.Time{} // every next key needs a new, settled screen
	key := keyDown
	if cursor == target {
		key = keyEnter
	} else if cursor > target {
		key = keyUp
	}
	return c.press(key, func(nothing bool) {
		if nothing {
			*nav, s.quiet, s.looked = previous, quiet, false
		} else {
			// An uncertain delivery never retries against the same screen.
			s.looked = looked
		}
	})
}

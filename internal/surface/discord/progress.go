package discord

import "strings"

// ProgressText keeps code fences intact and makes each prose line subtext.
// Formatting belongs to this driver; other services keep their own text.
func (*Driver) ProgressText(text string) string {
	lines := strings.Split(text, "\n")
	fence := ""
	width := 0
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		marker := ""
		n := 0
		if len(trimmed) > 0 && (trimmed[0] == '`' || trimmed[0] == '~') {
			for n < len(trimmed) && trimmed[n] == trimmed[0] {
				n++
			}
			if n >= 3 {
				marker = trimmed[:1]
			}
		}
		if fence != "" {
			if marker == fence && n >= width && strings.TrimSpace(trimmed[n:]) == "" {
				fence = ""
				width = 0
			}
			continue
		}
		if marker != "" {
			fence = marker
			width = n
			continue
		}
		if strings.TrimSpace(line) != "" {
			lines[i] = "-# " + line
		}
	}
	return strings.Join(lines, "\n")
}

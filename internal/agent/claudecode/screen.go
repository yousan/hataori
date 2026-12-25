package claudecode

import (
	"bytes"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/width"

	"github.com/yousan/hataori/internal/agent"
)

// The codec reads the screen from Open until the first input is reported,
// for two things no hook tells, and again for each later input of a
// session it opened, for the second.
//
// The folder-trust dialog (design, section 3.5): the first start in a
// repository shows it, and no hook runs until it is answered. The codec
// knows only this dialog, by its text as captured, and answers it by keys
// before the session starts: once the screen has settled, it moves the
// cursor one line at a time toward the line that says yes, found by its
// text, and confirms once the cursor is on it. Any other screen gets no
// key, and the start fails on its timeout.
//
// The MCP server dialog (#2254): when trusting the folder loads .mcp.json,
// 2.1.341 asks next which of its servers to use. Whether hataori answers it,
// and how, is not decided (#852): the codec knows it only by its text as
// captured, sends no key, and the start fails at once, naming it.
//
// When the folder holds files that trusting it loads, such as a project
// settings file, the dialog names them on one more line (2.1.328, #423),
// and 2.1.329 draws a warning above it when they declare hooks (#592).
// A confined session gets the dialog answered whatever it names: its
// launch ignores those files. An ordinary session gets it answered only
// when Spec.TrustFiles lists every file it names; otherwise no key is
// sent, and the start fails at once as blocked at start, naming them.
// Hooks declared in .claude/skills or .claude/agents (2.1.341, #2284)
// require exact trust entries for every named directory and settings file,
// including for confined sessions or launches omitting project settings.
// The warning 2.1.347 adds of skills, agents, plugins, MCP servers and memory
// (capabilities, #2535) is read but changes no answer.
// Since 2.1.353 the dialog names nothing (#3037): the codec answers it by
// what the launch found in the workspace (Spec.Found, found.go), by the same
// rules, and not at all when the launch did not look.
//
// The first input (#178): SessionStart is reported before the CLI reads its
// terminal as keys. Input written in between reaches the terminal's line
// discipline: the paste lands in the input box later, but its Enter turns
// into a new line (seen with 2.1.327, under the user's own settings). So
// the first paste waits until the screen shows the CLI switching bracketed
// paste on after the dialog, as its input box does; Enter follows on a
// Tick after pasteSettle; and while the box still shows the text, Enter is
// pressed again.
//
// A later input (#2051): the CLI holds a paste with an invisible character,
// such as a bidi mark, in the box with a warning until a second Enter. Each
// later input of a session the codec opened asks for the screen again
// (resume), from where the terminal stands, and gets that Enter only from a
// full redraw drawn after its Enter. A session the runner cannot give its
// terminal from then on (on another machine), one taken in, and one whose
// codec was rebuilt after a restart get no screen: such an input waits in
// the box until its timeout, and the input after it is refused rather than
// appended to it.

// trustHeader is the start of the dialog's text, with the workspace's path in
// place of %s, its lines joined by single spaces. Warnings and the line
// naming files, if any, come between it and the guide (one of trustGuides),
// the last line above the choices.
const trustHeader = "Accessing workspace: %s Quick safety check: Is this a project you created or one you trust? " +
	"(Like your own code, a well-known open source project, or work from your team). If not, " +
	"take a moment to review what's in this folder first. " +
	"Claude Code'll be able to read, edit, and execute files here."

const trustGuide = "Security guide"

// trustFilesRun is the sentence 2.1.347 put in front of the guide.
const trustFilesRun = "Files here can run code and change settings without asking."

// trustGuides are the guide as the CLI writes it: alone up to 2.1.346, since
// 2.1.347 behind a sentence on the same line (#2535, testdata/2.1.347/
// trust_*), and since 2.1.348 on a line of its own below that sentence, with
// its link written out (#2597, testdata/2.1.348/trust_*). With a hook
// warning above it, the guide and its link stand without the sentence
// (testdata/2.1.348/trust_home_settings). The longer ones come first, so
// that cutting one off leaves no part of the sentence behind.
var trustGuides = []string{
	trustFilesRun + " " + trustGuide + ": https://code.claude.com/docs/en/security",
	trustGuide + ": https://code.claude.com/docs/en/security",
	trustFilesRun + " " + trustGuide,
	trustGuide,
}

// cutGuide cuts the guide off the end of the dialog's last passage above the
// choices: before is what stands in front of it, "" when the passage is the
// guide alone. ok is false when the passage does not end with the guide.
func cutGuide(text string) (before string, ok bool) {
	for _, g := range trustGuides {
		if text == g {
			return "", true
		}
		if before, ok = strings.CutSuffix(text, " "+g); ok {
			return before, true
		}
	}
	return "", false
}

// The line of the dialog that names the files trusting the folder loads,
// as 2.1.328 writes it: "Trusting this folder loads .claude/settings.json.",
// "... loads .claude/settings.json and .claude/settings.local.json (runs
// commands and sets environment variables).", "... loads .mcp.json here or
// above (MCP servers)." (testdata/2.1.328/trust_*).
const loadsPrefix = "Trusting this folder loads "

// loadsNotes is what that line is known to say of a file, right behind its
// name (testdata/2.1.328/trust_files_*, 2.1.329/trust_hooks_*, 2.1.332/
// trust_files_env, trust_line_*). Only these are read (#730): the dialog's
// words are joined, so any other text there may as well be something the
// dialog draws below the line.
var loadsNotes = []string{
	" (runs commands and sets environment variables)",
	" (runs commands)",
	" (sets environment variables)",
	" here or above (MCP servers)",
}

// A list of files as the CLI writes one, "a", "a and b" or "a, b, and c", in
// a warning and, with at most one of loadsNotes behind each file, in the line
// about them (#758, testdata/2.1.332/trust_line_*). A name does not end with
// a full stop: that ends the line.
var (
	warningList = listOf("")
	loadsList   = listOf("(?:" + strings.Join(quoted(loadsNotes), "|") + ")?")
)

// listOf is the shape of a list of files with note behind each name.
func listOf(note string) *regexp.Regexp {
	file := "([^ ,()]*[^ ,().])" + note
	return regexp.MustCompile("^" + file + "(?:(?:, " + file + ",)? and " + file + ")?$")
}

func quoted(texts []string) []string {
	var out []string
	for _, t := range texts {
		out = append(out, regexp.QuoteMeta(t))
	}
	return out
}

// The warnings the dialog draws above the line naming the files, in this
// order, and permissionsEnd below the first two (#592, #596, #752,
// testdata/2.1.329/trust_hooks_*, 2.1.331/trust_permissions_*, 2.1.332/
// trust_warnings_*):
//
//	⚠ This folder pre-approves 1 tool permission in .claude/settings.json:
//	  Bash(ls:*)
//	⚠ This folder adds 1 directory to the workspace in .claude/settings.json:
//	  /etc
//	These will apply without asking. Only proceed if you trust this configuration.
//	⚠ This folder configures hooks that can run commands without asking, declared in .claude/settings.json
//
// Each names the files that declare what it warns of. The rules and the
// directories are the repository's own text, which the codec does not read.
// The CLI writes a warning in bold, and not the rules, the directories, the
// sentence and the line naming the files: that tells its next warning from a
// rule that looks like one. The indent does not: a wrapped rule goes on at
// the margin. Any other warning or order is a dialog the codec does not know.
const (
	hooksWarning   = "⚠ This folder configures hooks that can run commands without asking, declared in "
	permissionsEnd = "These will apply without asking. Only proceed if you trust this configuration."
)

// The warning 2.1.347 draws in bold right below the hooks warning, or where
// that would be, naming what else trusting the folder turns on (#2535,
// testdata/2.1.347/trust_adds_*, trust_dir_hooks_*): one or more of
// capabilities, in this order, as a list "a", "a and b" or "a, b, ..., and
// e". The first two come from .claude/skills, .claude/commands and
// .claude/agents, which the dialog of 2.1.346 did not mention and the codec
// answered all the same; the others come from a settings file that the line
// naming the files names, and that Spec.TrustFiles decides on as before. So
// the warning changes no answer: it is only read, and any other text there is
// a dialog the codec does not know.
const capabilitiesPrefix = "⚠ This folder "

var capabilities = []string{
	"adds skills or plugins",
	"adds agents",
	"configures plugins",
	"pre-approves MCP servers",
	"changes where memory is saved",
}

// settingsCapabilities are the capabilities that come from a settings file,
// not from a directory: a dialog that warns of one must name a settings file
// in its line about the files it loads, or the codec does not know it.
var settingsCapabilities = []string{
	"configures plugins",
	"pre-approves MCP servers",
	"changes where memory is saved",
}

// capabilityItems reads text as that warning and returns the capabilities it
// lists, or nil when text is not that warning.
func capabilityItems(text string) []string {
	list, ok := strings.CutPrefix(text, capabilitiesPrefix)
	if !ok {
		return nil
	}
	items := strings.Split(list, ", ")
	if n := len(items); n == 1 {
		items = strings.Split(list, " and ")
		if len(items) > 2 {
			return nil
		}
	} else if last, ok := strings.CutPrefix(items[n-1], "and "); n < 3 || !ok {
		return nil
	} else {
		items[n-1] = last
	}
	next := 0 // the index in capabilities the next item may have at the least
	for _, item := range items {
		i := slices.Index(capabilities, item)
		if i < next {
			return nil // unknown, repeated or out of order
		}
		next = i + 1
	}
	return items
}

// cutCapabilities cuts the capabilities warning off the end of a passage in
// bold, which holds the hooks warning before it, if any: rest is what stands
// in front of it, and items are the capabilities the warning lists.
func cutCapabilities(text string) (rest string, items []string) {
	if items = capabilityItems(text); items != nil {
		return "", items
	}
	if i := strings.LastIndex(text, " ⚠ "); i >= 0 {
		if items = capabilityItems(text[i+1:]); items != nil {
			return text[:i], items
		}
	}
	return text, nil
}

// backedBySettings reports whether every capability in items that comes from
// a settings file has one named in files, the files the dialog loads: the
// warning alone never decides, Spec.TrustFiles decides on the file.
func backedBySettings(items, files []string) bool {
	for _, item := range items {
		if slices.Contains(settingsCapabilities, item) && !slices.ContainsFunc(files, func(f string) bool {
			return slices.Contains(settingsFiles, f)
		}) {
			return false
		}
	}
	return true
}

var (
	permissionsWarning = regexp.MustCompile(`^⚠ This folder pre-approves (?:1 tool permission|[0-9]+ tool permissions) in ([^:]+):$`)
	dirsWarning        = regexp.MustCompile(`^⚠ This folder adds (?:1 directory|[0-9]+ directories) to the workspace in ([^:]+):$`)
)

// fullscreenNotices are the lines 2.1.331 prints above the dialog, before it
// draws anything, when a start with the full-screen interface did not
// finish: after the first that its last start did not and this one uses the
// other interface (#707, testdata/2.1.331/trust_notice_*), after the second,
// that it turned the interface off (#728, testdata/2.1.332/
// trust_notice_off_*). One start prints at most one of them. Only these lines
// are known above the dialog's top rule.
var fullscreenNotices = []string{
	"Claude Code's fullscreen renderer didn't finish starting last time on this machine, " +
		"so this launch is using the classic renderer. It will try fullscreen again next launch; /tui classic keeps the classic renderer.",
	"Claude Code's fullscreen renderer has repeatedly failed to start on this machine, " +
		"so it has been turned off here. Run /tui fullscreen to try it again (this also resets after an update).",
}

const (
	trustYes   = "Yes, I trust this folder"
	trustNo    = "No, exit"
	cursorMark = "❯"
)

// trustFooters are the dialog's last line as the CLI is known to write it:
// up to 2.1.340 (testdata/2.1.322/trust and later), and in lower case since
// 2.1.341 (#2177, testdata/2.1.341/trust). Only these are read.
var trustFooters = []string{
	"Enter to confirm · Esc to cancel",
	"enter to confirm · esc to cancel",
}

// The keys the codec sends: one move toward the line that says yes at a
// time, then Enter once the cursor is on it.
var (
	keyUp    = agent.Part{Key: agent.Up}
	keyDown  = agent.Part{Key: agent.Down}
	keyEnter = agent.Part{Key: agent.Enter}
)

// maxScreen bounds what the codec keeps of the screen; past it, it stops
// looking.
const maxScreen = 256 << 10

// Bracketed paste switched on and off, as the CLI tells the terminal.
var (
	pasteOn  = []byte("\x1b[?2004h")
	pasteOff = []byte("\x1b[?2004l")
)

// pasteWait is how long the first input waits for the screen to show the
// CLI takes pastes. After it the input is pasted all the same, as it was
// before the codec waited.
const pasteWait = 10 * time.Second

// againWait is how long after Enter the input box may still show the text
// before Enter is pressed again; maxAgain bounds how often.
const (
	againWait = 2 * time.Second
	maxAgain  = 2
)

// trustDialog reads the screen as the trust dialog for the workspace dir:
// the line the cursor is on and the line that says yes, counted among the
// choices, and the files the dialog says trusting the folder loads, if it
// names any. ok is false when the screen is anything else.
func trustDialog(screen []screenLine, dir string) (cursor, yes int, files []string, ok bool) {
	return readTrustDialog(screen, dir, dialogFiles)
}

// readTrustDialog validates the whole dialog before reading its declarations.
// Each declaration reader must validate every passage before allowing a key.
func readTrustDialog(screen []screenLine, dir string, declarations func([]screenLine, string) ([]string, bool)) (cursor, yes int, files []string, ok bool) {
	raw, ok := belowNotice(trimBlank(screen))
	if !ok {
		return 0, 0, nil, false
	}
	lines := trimLines(lineTexts(raw)) // the same lines: raw has no blank ones at its ends
	footer := -1
	for i, l := range lines {
		if slices.Contains(trustFooters, l) {
			footer = i
		}
	}
	if footer < 0 || !folderBelow(lines[footer+1:], dir) {
		return 0, 0, nil, false // the footer is the dialog's last line, but for folderPrefix
	}
	// The choices: the lines just above the blank line above the footer.
	end := footer - 1
	if end < 0 || lines[end] != "" {
		return 0, 0, nil, false
	}
	start := end
	for start > 0 && lines[start-1] != "" {
		start--
	}
	var choices []string
	cursor, yes = -1, -1
	for i, l := range lines[start:end] {
		if rest, found := strings.CutPrefix(l, cursorMark); found {
			if cursor >= 0 {
				return 0, 0, nil, false
			}
			cursor = i
			l = rest
		}
		choices = append(choices, strings.TrimSpace(l))
	}
	if cursor < 0 || len(choices) != 2 {
		return 0, 0, nil, false
	}
	for i, c := range choices {
		switch c {
		case trustYes:
			yes = i
		case trustNo:
		default:
			return 0, 0, nil, false
		}
	}
	if yes < 0 || choices[0] == choices[1] {
		return 0, 0, nil, false
	}
	// The text above the choices: a top rule, then the header and what it
	// says of the folder.
	top := raw[:start]
	if len(top) > 0 && isRule(lines[0]) {
		top = top[1:]
	}
	files, ok = declarations(top, dir)
	if !ok {
		return 0, 0, nil, false
	}
	return cursor, yes, files, true
}

// folderPrefix starts the line 2.1.347 draws below the footer of a dialog
// taller than the terminal, whose header has scrolled out of sight: "Folder:
// " and the workspace's path, in bold (#2535, testdata/2.1.347/
// trust_warnings_all_*).
const folderPrefix = "Folder:"

// folderBelow reports whether the lines below the footer are none, or that
// line for the workspace dir. The path may be wrapped, so it is compared
// without spaces, as in the header.
func folderBelow(lines []string, dir string) bool {
	if len(lines) == 0 {
		return true
	}
	return dir != "" && withoutSpaces(strings.Join(lines, " ")) == folderPrefix+withoutSpaces(dir)
}

// withoutSpaces is s without its white space.
func withoutSpaces(s string) string { return strings.Join(strings.Fields(s), "") }

// isRule reports whether a line is a rule, as the dialog draws one at its
// top.
func isRule(line string) bool {
	return line != "" && strings.Trim(line, "─") == ""
}

// belowNotice drops one of fullscreenNotices from the top of the screen's
// lines. ok is false when anything but the dialog's top rule follows it.
func belowNotice(lines []screenLine) (below []screenLine, ok bool) {
	if len(lines) == 0 || !slices.Contains(fullscreenNotices, strings.TrimSpace(lines[0].text)) {
		return lines, true
	}
	below = trimBlank(lines[1:])
	return below, len(below) > 0 && isRule(strings.TrimSpace(below[0].text))
}

// dialogFiles reads the dialog's lines between its top rule and its
// choices, and returns the files its line about them names, if any. ok is
// false when they are not the dialog for the workspace dir.
func dialogFiles(lines []screenLine, dir string) (files []string, ok bool) {
	passages, ok := dialogPassages(lines, dir)
	if !ok {
		return nil, false
	}
	return filesFromPassages(passages)
}

func filesFromPassages(passages []passage) (files []string, ok bool) {
	declared, items, passages, ok := warnings(passages)
	if !ok || len(passages) != 1 {
		return nil, false
	}
	line, ok := cutGuide(passages[0].text)
	if !ok {
		return nil, false
	}
	if line == "" {
		return nil, len(declared) == 0 && backedBySettings(items, nil)
	}
	files = loadedFiles(line)
	for _, f := range declared {
		if !slices.Contains(files, f) {
			return nil, false // a warning about a file the dialog does not load
		}
	}
	if !backedBySettings(items, files) {
		return nil, false // a warning about settings the dialog does not load
	}
	return files, files != nil
}

// dialogPassages validates the workspace header and reads the passages below it.
func dialogPassages(lines []screenLine, dir string) ([]passage, bool) {
	return dialogPassagesWithHeader(lines, dir, trustHeader)
}

func dialogPassagesWithHeader(lines []screenLine, dir, header string) ([]passage, bool) {
	about := 0
	for i := range lines {
		if headerMatchesTemplate(joined(lineTexts(lines[:i+1])), dir, header) {
			about = i + 1
			break
		}
	}
	if about == 0 {
		return nil, false
	}
	return passagesOf(lines[about:])
}

// directoryHookFiles reads one known directory, alone or with settings.json:
// skills/agents in 2.1.341 and 2.1.347, and commands in 2.1.348. The latter
// versions may draw the capabilities warning below the hooks warning.
// Other declarations or surrounding text retain the unknown-screen behavior.
func directoryHookFiles(lines []screenLine, dir string) ([]string, bool) {
	passages, ok := dialogPassages(lines, dir)
	if !ok {
		return nil, false
	}
	return directoryHookDeclarations(passages)
}

func directoryHookDeclarations(passages []passage) ([]string, bool) {
	if len(passages) != 2 || !passages[0].bold || passages[1].bold {
		return nil, false
	}
	hooks, items := cutCapabilities(passages[0].text)
	line, ok := cutGuide(passages[1].text)
	if !ok {
		return nil, false
	}
	for _, directory := range []string{".claude/skills", ".claude/agents", ".claude/commands"} {
		if hooks == hooksWarning+directory && line == "" && backedBySettings(items, nil) {
			return []string{directory}, true
		}
		const settings = ".claude/settings.json"
		if hooks == hooksWarning+settings+" and "+directory && line == loadsPrefix+settings+" (runs commands)." {
			return []string{settings, directory}, true
		}
	}
	return nil, false
}

// homeDialogFiles recognizes the captured home-folder sentence only within a
// complete known folder-trust dialog. It is used exclusively for refusal.
func homeDialogFiles(lines []screenLine, dir string) ([]string, bool) {
	const homeSentence = "This is your home folder, so Yes lasts for this session only."
	passages, ok := dialogPassagesWithHeader(lines, dir, trustHeader+" "+homeSentence)
	if !ok {
		return nil, false
	}
	if files, ok := filesFromPassages(passages); ok {
		return files, true
	}
	return directoryHookDeclarations(passages)
}

// The folder-trust dialog as 2.1.353 draws it (#3023, #3037, testdata/
// 2.1.354/trust_*): below its top rule, in bold, its header and the
// workspace's path; then, not in bold, for the home folder a sentence on
// that, and a sentence and a link the same for any folder; the choices and
// the footer as before. It names no files: the codec answers it by what the
// launch found in the workspace (found.go).
const (
	terseHeader = "Trust this folder?"
	terseHome   = "This is your home folder, so Yes lasts for this session only."
	terseText   = "Files here can run code without asking."
	terseLink   = "Learn more: https://code.claude.com/docs/en/permissions"
)

// terseDialog reads the screen as that dialog for the workspace dir: the
// line the cursor is on and the line that says yes, counted among the
// choices, and whether it says the folder is the home folder. ok is false
// when the screen is anything else.
func terseDialog(screen []screenLine, dir string) (cursor, yes int, home, ok bool) {
	cursor, yes, _, ok = readTrustDialog(screen, dir, func(lines []screenLine, dir string) ([]string, bool) {
		passages, ok := passagesOf(lines)
		if !ok || len(passages) != 2 || !passages[0].bold || passages[1].bold || dir == "" {
			return nil, false
		}
		path, found := strings.CutPrefix(passages[0].text, terseHeader+" ")
		if !found || withoutSpaces(path) != withoutSpaces(dir) {
			return nil, false
		}
		text := passages[1].text
		text, home = strings.CutPrefix(text, terseHome+" ")
		return nil, text == terseText+" "+terseLink
	})
	return cursor, yes, home, ok
}

// headerMatches reports whether text is the dialog's header for the
// workspace dir. The path may be wrapped, so it is compared without spaces.
func headerMatches(text, dir string) bool {
	return headerMatchesTemplate(text, dir, trustHeader)
}

func headerMatchesTemplate(text, dir, header string) bool {
	parts := strings.Split(header, "%s")
	if len(parts) != 2 || dir == "" {
		return false
	}
	path, ok := strings.CutPrefix(text, parts[0])
	if !ok {
		return false
	}
	path, ok = strings.CutSuffix(path, parts[1])
	return ok && withoutSpaces(path) == withoutSpaces(dir)
}

// A passage is what stands between two changes of weight below the dialog's
// header: lines in bold or not, their words joined by single spaces.
type passage struct {
	bold bool
	text string
}

// passagesOf joins lines into passages. ok is false when a line is bold in part.
func passagesOf(lines []screenLine) (passages []passage, ok bool) {
	for _, l := range lines {
		text := joined([]string{l.text})
		switch n := len(passages); {
		case text == "":
		case l.weight == mixed:
			return nil, false
		case n > 0 && passages[n-1].bold == (l.weight == bold):
			passages[n-1].text += " " + text
		default:
			passages = append(passages, passage{l.weight == bold, text})
		}
	}
	return passages, true
}

// warnings reads the warnings the passages below the dialog's header start
// with, in the CLI's order: the files they name, the capabilities the
// capabilities warning lists, and the passages below them.
// A rule or a directory that holds a warning sign is not read: the dialog
// quoted to a person is not in bold, and would not tell it from a warning.
func warnings(passages []passage) (declared, items []string, below []passage, ok bool) {
	ended := false // permissionsEnd was read
	for _, w := range []*regexp.Regexp{permissionsWarning, dirsWarning} {
		if ended || len(passages) < 2 || !passages[0].bold {
			continue
		}
		m := w.FindStringSubmatch(passages[0].text)
		if m == nil {
			continue
		}
		files := fileList(warningList, m[1])
		list, rest, found := strings.Cut(passages[1].text, permissionsEnd)
		if files == nil || strings.TrimSpace(list) == "" || strings.Contains(list, "⚠") {
			return nil, nil, nil, false
		}
		declared, passages, ended = append(declared, files...), passages[2:], found
		if rest = strings.TrimSpace(rest); rest != "" {
			passages = append([]passage{{text: rest}}, passages...)
		}
	}
	if ended != (len(declared) > 0) {
		return nil, nil, nil, false
	}
	if len(passages) > 0 && passages[0].bold {
		// The hooks warning, the capabilities warning or both: their lines
		// are all in bold, so they make one passage.
		var hooks string
		if hooks, items = cutCapabilities(passages[0].text); hooks != "" {
			list, found := strings.CutPrefix(hooks, hooksWarning)
			files := fileList(warningList, list)
			if !found || files == nil || slices.ContainsFunc(files, func(f string) bool { return !slices.Contains(settingsFiles, f) }) {
				// Directory hooks must go through their own complete-dialog
				// parser and exact-trust policy, never the file-only bypasses.
				return nil, nil, nil, false
			}
			declared = append(declared, files...)
		}
		passages = passages[1:]
	}
	return declared, items, passages, true
}

// joined joins the words of lines by single spaces.
func joined(lines []string) string {
	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}

// loadedFiles reads the dialog's line about the files trusting the folder
// loads: the files it names, or nil when the line is not of that shape.
func loadedFiles(line string) []string {
	list, ok := strings.CutPrefix(line, loadsPrefix)
	if !ok {
		return nil
	}
	list, ok = strings.CutSuffix(list, ".")
	if !ok {
		return nil
	}
	return fileList(loadsList, list)
}

// fileList reads a list as of one of the shapes above as its files, or nil
// when it is not of that shape.
func fileList(shape *regexp.Regexp, list string) []string {
	m := shape.FindStringSubmatch(list)
	if m == nil {
		return nil
	}
	return slices.DeleteFunc(m[1:], func(f string) bool { return f == "" })
}

// trimLines trims the spaces around each line and drops the blank lines
// at the start and the end.
func trimLines(screen []string) []string {
	var out []string
	for _, l := range screen {
		out = append(out, strings.TrimSpace(l))
	}
	for len(out) > 0 && out[0] == "" {
		out = out[1:]
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// trimBlank drops the blank lines at the start and the end.
func trimBlank(lines []screenLine) []screenLine {
	for len(lines) > 0 && strings.TrimSpace(lines[0].text) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1].text) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// inertModes are the private modes the CLI sets that change nothing shown:
// the cursor's visibility and blinking, mouse and focus reports, bracketed
// paste and theme reports (seen: 25, 1000, 1002, 1003, 1004, 1006, 1016,
// 2004, 2031).
var inertModes = map[string]bool{"12": true, "25": true, "1000": true, "1002": true, "1003": true, "1004": true,
	"1005": true, "1006": true, "1015": true, "1016": true, "2004": true, "2031": true}

// autoWrap is the private mode of wrapping at the line's end. Terminals begin
// with it on, and the CLI turns it on when it puts the terminal back between
// the trust dialog and its first-run setup (seen, #3054).
const autoWrap = "7"

// altScreen is the private mode of the alternate screen that saves the
// cursor and clears the screen: xterm's 1049.
const altScreen = "1049"

// inertOSC are the operating system commands that change nothing shown: a
// title (0, 1, 2), a link around text (8), and a query (7501, seen).
var inertOSC = map[string]bool{"0": true, "1": true, "2": true, "8": true, "7501": true}

// colorOSC are the operating system commands for the text's, the
// background's and the cursor's colour. With "?" in place of a colour they
// only ask for it, as the CLI does at each start under the theme "Auto
// (match terminal)", the one its first run offers first (11, seen, #3054);
// with a colour they could hide text.
var colorOSC = map[string]bool{"10": true, "11": true, "12": true}

// rendition reads a graphic rendition: whether text is bold after it, given
// whether it was before. ok is false for one that may leave the text
// unreadable or its weight unclear: concealing (8) does, and 21, which ends
// bold on some terminals; colours and the other weights do not.
func rendition(was bool, params string) (bold, ok bool) {
	ps := strings.Split(params, ";")
	for i := 0; i < len(ps); i++ {
		first, _, parts := strings.Cut(ps[i], ":")
		n, err := strconv.Atoi(first)
		if first == "" {
			n, err = 0, nil
		}
		if err != nil {
			return false, false
		}
		switch n {
		case 8, 21:
			return false, false
		case 38, 48, 58: // an extended colour: its arguments follow
			if parts {
				break // in the same parameter
			}
			if i+1 < len(ps) && ps[i+1] == "5" {
				i += 2
			} else if i+1 < len(ps) && ps[i+1] == "2" {
				i += 4
			} else {
				return false, false // which arguments follow is not clear
			}
		case 0, 1, 22:
			if parts {
				return false, false
			}
			was = n == 1
		}
	}
	return was, true
}

// A screenLine is a line of the screen, and whether what it shows is bold.
type screenLine struct {
	text   string
	weight weight
}

type weight int

const (
	plain weight = iota
	bold
	mixed // bold in part
)

// lineTexts returns the lines' text.
func lineTexts(lines []screenLine) []string {
	var out []string
	for _, l := range lines {
		out = append(out, l.text)
	}
	return out
}

// A cell is one place of the grid renderScreen draws on.
type cell struct {
	r            rune
	marks        []rune // the combining marks drawn on r
	bold         bool
	wide         bool // the leading cell of a two-column character
	continuation bool // the second column, which contributes no text
}

// blank reports whether nothing shows at c.
func (c cell) blank() bool { return c.r == ' ' && len(c.marks) == 0 }

// renderScreen plays terminal output onto a grid of lines and returns them.
// It knows only what the CLI uses to draw: text, tab, carriage return, line
// feed, backspace, saving and restoring the cursor, and the cursor
// movements and erasures of ECMA-48. Colours, cursor shape, terminal
// queries, titles, links and the modes that do not change what is shown
// are skipped. The alternate screen (1049, as the CLI's full-screen
// interface uses it) is a grid of its own. Anything else that could change
// the screen (a reset, scrolling, inserting or deleting lines or
// characters) makes ok false: such a screen is not read. A character takes
// one or two columns according to its Unicode width; a combining mark
// goes with the leading cell of the character left of it. A partial write
// or erasure of a wide character is not read. The grid has no height: it
// grows as the cursor goes down, and a cursor position counts from its top.
func renderScreen(b []byte) (screen []screenLine, ok bool) {
	var grid, mainGrid [][]cell
	// The cursor, and whether what is written there is bold; the saved one;
	// and, on the alternate screen, the main screen's. Where a saved cursor
	// comes back in another weight, terminals differ: not readable.
	type cursor struct {
		row, col int
		bold     bool
	}
	var at, saved, main cursor
	alt := false
	put := func(r rune) bool {
		cols := 1
		switch width.LookupRune(r).Kind() {
		case width.EastAsianWide, width.EastAsianFullwidth:
			cols = 2
		}
		for len(grid) <= at.row {
			grid = append(grid, nil)
		}
		for len(grid[at.row]) < at.col+cols {
			grid[at.row] = append(grid[at.row], cell{r: ' '})
		}
		l := grid[at.row]
		if l[at.col].continuation || l[at.col].wide && cols != 2 ||
			cols == 2 && l[at.col+1].wide {
			return false // a partial overwrite could hide text
		}
		l[at.col] = cell{r: r, bold: at.bold, wide: cols == 2}
		if cols == 2 {
			l[at.col+1] = cell{continuation: true}
		}
		at.col += cols
		return true
	}
	// Marks follow the character, not its continuation cell. An emoji
	// selector widens a narrow base, but never gives a wide base a third
	// column. At a line's start there is no character to mark.
	mark := func(r rune) bool {
		if at.col == 0 {
			return false
		}
		for len(grid) <= at.row {
			grid = append(grid, nil)
		}
		for len(grid[at.row]) < at.col {
			grid[at.row] = append(grid[at.row], cell{r: ' '})
		}
		l := grid[at.row]
		i := at.col - 1
		if l[i].continuation {
			i--
			if i < 0 || !l[i].wide {
				return false
			}
		} else if l[i].wide {
			return false // the cursor is inside a wide character
		}
		c := &l[i]
		widen := r == '\ufe0f' && !c.wide
		if widen && at.col < len(l) && !l[at.col].blank() {
			return false // widening must not cover another character
		}
		if c.blank() {
			c.bold = at.bold
		}
		c.marks = append(c.marks, r)
		if widen {
			c.wide = true
			if at.col == len(l) {
				l = append(l, cell{continuation: true})
			} else {
				l[at.col] = cell{continuation: true}
			}
			grid[at.row] = l
			at.col++
		}
		return true
	}
	line := func() []cell {
		for len(grid) <= at.row {
			grid = append(grid, nil)
		}
		return grid[at.row]
	}
	for i := 0; i < len(b); {
		c := b[i]
		switch {
		case c == 0x1b && i+1 < len(b) && b[i+1] == '[':
			j := i + 2
			for j < len(b) && b[j] >= 0x30 && b[j] <= 0x3f {
				j++
			}
			params := string(b[i+2 : j])
			k := j
			for k < len(b) && b[k] >= 0x20 && b[k] <= 0x2f {
				k++
			}
			inter := string(b[j:k])
			if k >= len(b) {
				return gridLines(grid), true // the rest of the sequence is still to come
			}
			final := b[k]
			i = k + 1
			if inter != "" {
				if final == 'q' {
					continue // cursor shape
				}
				return nil, false
			}
			if p, private := strings.CutPrefix(params, "?"); private {
				switch final {
				case 'h', 'l':
					for _, m := range strings.Split(p, ";") {
						switch {
						case inertModes[m] || m == autoWrap && final == 'h':
						case m == altScreen && final == 'h' && !alt:
							// The cursor saved, a blank screen of its own.
							alt, mainGrid, main = true, grid, at
							grid = nil
						case m == altScreen && final == 'l' && alt && at.bold == main.bold:
							alt, grid, at = false, mainGrid, main
						default:
							return nil, false // a clear, or a mode not known
						}
					}
					continue
				case 'u':
					continue // a query of the keyboard protocol
				}
				return nil, false
			}
			if strings.ContainsAny(params, "<=>") {
				if final == 'q' || final == 'c' || final == 'm' || final == 'u' {
					continue // queries of the terminal and keyboard modes
				}
				return nil, false
			}
			n := func(k, def int) int {
				ps := strings.Split(params, ";")
				if k < len(ps) {
					if v, err := strconv.Atoi(ps[k]); err == nil && v > 0 {
						return v
					}
				}
				return def
			}
			switch final {
			case 'm':
				if at.bold, ok = rendition(at.bold, params); !ok {
					return nil, false
				}
			case 'c', 'n':
				// queries of the terminal
			case 'r':
				if params != "" {
					return nil, false // a scrolling region
				}
				at.row, at.col = 0, 0 // resetting the margins homes the cursor
			case 's':
				saved = at
			case 'u':
				if saved.bold != at.bold {
					return nil, false // whether the weight comes back is the terminal's choice
				}
				at = saved
			case 'A':
				at.row = max(0, at.row-n(0, 1))
			case 'B':
				at.row += n(0, 1)
			case 'C':
				at.col += n(0, 1)
			case 'D':
				at.col = max(0, at.col-n(0, 1))
			case 'G':
				at.col = n(0, 1) - 1
			case 'H', 'f':
				at.row, at.col = n(0, 1)-1, n(1, 1)-1
			case 'K':
				l := line()
				switch params {
				case "", "0":
					if at.col < len(l) && l[at.col].continuation {
						return nil, false
					}
					if at.col < len(l) {
						grid[at.row] = l[:at.col]
					}
				case "1":
					if at.col < len(l) && l[at.col].wide {
						return nil, false
					}
					for k := 0; k <= at.col && k < len(l); k++ {
						l[k] = cell{r: ' '}
					}
				case "2":
					grid[at.row] = nil
				default:
					return nil, false
				}
			case 'J':
				switch params {
				case "", "0":
					l := line()
					if at.col < len(l) && l[at.col].continuation {
						return nil, false
					}
					if at.col < len(l) {
						grid[at.row] = l[:at.col]
					}
					grid = grid[:at.row+1]
				case "2", "3":
					grid = nil
				default:
					return nil, false
				}
			default:
				return nil, false
			}
		case c == 0x1b && i+1 < len(b) && b[i+1] == ']':
			// An operating system command, ended by BEL or ST.
			num := i + 2
			for num < len(b) && b[num] >= '0' && b[num] <= '9' {
				num++
			}
			color := colorOSC[string(b[i+2:num])]
			if num < len(b) && !inertOSC[string(b[i+2:num])] && !color {
				return nil, false // an image, a palette change, or one not known
			}
			j := i + 2
			for j < len(b) && b[j] != 0x07 && !(b[j] == 0x1b && j+1 < len(b) && b[j+1] == '\\') {
				j++
			}
			if j >= len(b) {
				return gridLines(grid), true
			}
			if color && string(b[num:j]) != ";?" {
				return nil, false // a colour is set, not asked for
			}
			if b[j] == 0x07 {
				i = j + 1
			} else {
				i = j + 2
			}
		case c == 0x1b:
			if i+1 >= len(b) {
				return gridLines(grid), true
			}
			switch b[i+1] {
			case '7':
				saved = at
				i += 2
			case '8':
				if saved.bold != at.bold {
					return nil, false
				}
				at = saved
				i += 2
			case '=', '>':
				i += 2 // keypad modes
			case '(', ')':
				if i+2 >= len(b) {
					return gridLines(grid), true
				}
				if b[i+2] != 'B' {
					return nil, false // a character set other than ASCII
				}
				i += 3
			default:
				return nil, false // a reset, an index, or anything else
			}
		case c == '\r':
			at.col = 0
			i++
		case c == '\n':
			at.row++
			i++
		case c == '\b':
			at.col = max(0, at.col-1)
			i++
		case c == '\t':
			at.col = (at.col/8 + 1) * 8
			i++
		case c == 0x0f:
			i++ // SI selects G0, which is ASCII: other character sets are refused above
		case c == 0x07:
			i++ // the bell
		case c < 0x20 || c == 0x7f:
			return nil, false
		default:
			r, size := utf8.DecodeRune(b[i:])
			if r == utf8.RuneError && size <= 1 {
				if !utf8.FullRune(b[i:]) {
					return gridLines(grid), true
				}
				return nil, false
			}
			if r == '\u200d' || r >= '\U0001f3fb' && r <= '\U0001f3ff' {
				return nil, false // joined/modifier emoji need cluster widths
			}
			if unicode.In(r, unicode.Mn, unicode.Me) {
				if !mark(r) {
					return nil, false
				}
			} else if !put(r) {
				return nil, false
			}
			i += size
		}
	}
	return gridLines(grid), true
}

func gridLines(grid [][]cell) []screenLine {
	out := make([]screenLine, len(grid))
	for i, l := range grid {
		var text strings.Builder
		inBold, inPlain := false, false
		for _, c := range l {
			if c.continuation {
				continue
			}
			text.WriteRune(c.r)
			text.WriteString(string(c.marks))
			if !c.blank() {
				inBold, inPlain = inBold || c.bold, inPlain || !c.bold
			}
		}
		out[i].text = text.String()
		switch {
		case inBold && inPlain:
			out[i].weight = mixed
		case inBold:
			out[i].weight = bold
		}
	}
	return out
}

// screenSettle is how long the screen must stay as it is before a key is
// sent. Right after drawing the dialog the CLI asks the terminal what it
// supports and waits for answers that a bare terminal never gives; a key
// sent meanwhile was taken late, twice, and the Enter after it was lost
// (seen with 2.1.326).
const screenSettle = 2 * time.Second

// screenState is what the codec keeps of the screen while it watches.
type screenState struct {
	seen    []byte    // the terminal's output so far
	changed bool      // output came since the last tick
	still   time.Time // the tick that last saw the screen change
	quiet   time.Time // since when the screen has not changed; zero until it changed after the last key
	done    bool      // the dialog was confirmed, or the codec stopped looking for it
	moved   int       // moves sent
	from    int       // the cursor line the last move was sent from
	mark    int       // how much of seen came before the dialog was confirmed
	held    time.Time // the first tick that held the first input back
	anyway  bool      // pasteWait passed: the first input goes without the screen's word
	resumed bool      // watched again for a later input (resume): seen starts mid-stream
	fence   int       // how much of seen came before the last Enter
	looked  bool      // the screen as it stands was read for the MCP server dialog
	over    bool      // the codec stopped reading the screen of this start: unreadable, or the start failed
}

// fullClear erases the whole screen. The CLI sends it, then the cursor
// home and the whole screen, when it redraws everything.
var fullClear = []byte("\x1b[2J")

// screen keeps more of the terminal's output, and writes the first input
// if the screen now shows the CLI takes it. Keys for the dialog are sent by
// Tick, once the screen has settled.
func (c *codec) screen(b []byte) Actions {
	s := &c.scr
	if !c.watch {
		return Actions{}
	}
	s.seen = append(s.seen, b...)
	s.changed = true
	if len(s.seen) > maxScreen {
		return c.endWatch(true)
	}
	return c.flush()
}

// resume watches the screen again for a later input (#2051), so that the
// invisible-character warning gets its confirming Enter after the first
// watch has ended. Only a codec that Open let watch asks: a codec rebuilt
// after a restart or taken in has no terminal output to read, and a runner
// that cannot give it from now on (a session on another machine) ignores
// the request: no Enter is pressed again then, as before. The output comes
// from where the runner stands, not from the start, so stillInBox reads it
// only from a full redraw (fence). The CLI is past its start: no dialog and
// no wait for paste are looked for.
func (c *codec) resume() Actions {
	if c.watch || !c.opened || c.closed {
		return Actions{}
	}
	// The codec cannot tell whether the runner honours the request: when it
	// does not, c.watch stays set, no output comes, and stillInBox stays false.
	c.watch, c.scr = true, screenState{resumed: true, done: true, anyway: true}
	return Actions{WatchScreen: true}
}

// endWatch ends the watch of the screen once the input it was for is
// reported or has failed, or the session ended; with force, now. Input held
// for the screen is written then.
func (c *codec) endWatch(force bool) Actions {
	if !c.watch || !(force || c.closed || (c.wrote && c.sent == nil)) {
		return Actions{}
	}
	c.watch, c.scr = false, screenState{}
	return merge(Actions{StopScreen: true}, c.flush())
}

// pasteReady reports whether input may be pasted, as far as the screen
// goes: when the screen is not watched, when it shows bracketed paste
// switched on since the dialog was confirmed and not off since, or after
// pasteWait.
func (c *codec) pasteReady() bool {
	s := &c.scr
	if !c.watch || s.anyway {
		return true
	}
	on := bytes.LastIndex(s.seen, pasteOn)
	return on >= s.mark && on > bytes.LastIndex(s.seen, pasteOff)
}

// holdPaste counts pasteWait for input that only the screen holds back,
// and writes it once that has passed.
func (c *codec) holdPaste(now time.Time) Actions {
	s := &c.scr
	if !c.watch || !c.ready || c.running || len(c.queue) == 0 || c.pasteReady() {
		return Actions{}
	}
	if s.held.IsZero() {
		s.held = now
		return Actions{}
	}
	if now.Sub(s.held) < pasteWait {
		return Actions{}
	}
	s.anyway = true
	return c.flush()
}

// stillInBox reports whether Enter should be pressed again for the input
// just sent: the screen is watched, has not changed for screenSettle, Enter
// was pressed at least againWait ago and fewer than maxAgain times again,
// and the input box still holds the text. A resumed watch reads the screen
// only from a full redraw that came after the last Enter: what came before
// it was drawn over a screen the codec never saw.
func (c *codec) stillInBox(now time.Time) bool {
	s := &c.scr
	if !c.watch || c.sent.again >= maxAgain || now.Sub(c.sent.entered) < againWait ||
		s.changed || s.still.IsZero() || now.Sub(s.still) < screenSettle {
		return false
	}
	seen := s.seen
	if s.resumed {
		i := bytes.LastIndex(seen, fullClear)
		if i < s.fence {
			return false
		}
		seen = seen[i:]
	}
	screen, ok := renderScreen(seen)
	// The invisible-character warning displays the cleaned paste before
	// its confirming Enter; the original paste remains unchanged.
	return ok && (boxHolds(lineTexts(screen), c.sent.typed) || boxHolds(lineTexts(screen), shown(c.sent.typed)))
}

// boxHolds reports whether the screen's input box, the last line that
// starts with the prompt mark and the lines below it up to a rule, with a
// rule above it, shows text: the same words, or the CLI's placeholder for
// a long paste.
func boxHolds(screen []string, text string) bool {
	rule := func(l string) bool {
		l = strings.TrimSpace(l)
		return l != "" && strings.Trim(l, "─") == ""
	}
	for i := len(screen) - 1; i >= 0; i-- {
		rest, ok := strings.CutPrefix(strings.TrimSpace(screen[i]), cursorMark)
		if !ok {
			continue
		}
		if i == 0 || !rule(screen[i-1]) {
			return false
		}
		words := strings.Fields(rest)
		j := i + 1
		for ; j < len(screen) && !rule(screen[j]); j++ {
			words = append(words, strings.Fields(screen[j])...)
		}
		if j == len(screen) {
			return false // no rule below: not the box
		}
		got := strings.Join(words, " ")
		return got != "" && (got == strings.Join(strings.Fields(text), " ") || strings.HasPrefix(got, "[Pasted text #"))
	}
	return false
}

// tickScreen notes when the screen last changed, and returns the key the
// trust dialog needs now, if the screen shows it and has not changed for
// screenSettle. A move is sent only once the screen shows where the last
// one took the cursor. Until the CLI starts, also after the trust dialog
// was confirmed, a settled screen that shows the MCP server dialog, or the
// first screen of the CLI's first-run setup, ends the start.
func (c *codec) tickScreen(now time.Time) Actions {
	s := &c.scr
	if !c.watch || len(s.seen) == 0 {
		return Actions{}
	}
	if s.changed {
		s.changed, s.quiet, s.still, s.looked = false, now, now, false
		return Actions{}
	}
	if c.started || s.over || (s.done && s.looked) {
		return Actions{}
	}
	if s.quiet.IsZero() || now.Sub(s.quiet) < screenSettle {
		return Actions{}
	}
	screen, ok := renderScreen(s.seen)
	if !ok {
		s.done, s.over = true, true // a screen it cannot read: no key, ever
		return Actions{}
	}
	s.looked = true
	if mcpServerDialog(screen) {
		// Not answered (#852): the start fails now, naming the dialog.
		s.done, s.over = true, true
		return c.events(agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart,
			Text: mcpBlockedText(lineTexts(screen), c.cliVersion.Load())})
	}
	if firstRunScreen(screen) {
		// Not answered: what follows it is a login, which only a person can do.
		s.done, s.over = true, true
		return c.events(agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart,
			Text: firstRunText(c.cliVersion.Load())})
	}
	if s.done {
		return Actions{}
	}
	if cursor, yes, home, terse := terseDialog(screen, c.spec.Dir); terse {
		if e, refused := c.terseRefusal(home, lineTexts(screen)); refused {
			s.done, s.over = true, true
			return c.events(e)
		}
		return c.answerTrust(cursor, yes)
	}
	if _, _, declared, homeDialog := readTrustDialog(screen, c.spec.Dir, homeDialogFiles); homeDialog {
		s.done, s.over = true, true
		return c.events(homeRefusal(declared, c.spec.TrustFiles, lineTexts(screen), c.cliVersion.Load()))
	}
	cursor, yes, declared, directoryDialog := readTrustDialog(screen, c.spec.Dir, directoryHookFiles)
	if directoryDialog {
		eligible, untrusted := directoryTrustPolicy(directoryTrustInput{Declarations: declared, Complete: true}, c.spec.TrustFiles)
		if !eligible {
			s.done, s.over = true, true
			return c.events(directoryRefusal(untrusted, lineTexts(screen), c.cliVersion.Load()))
		}
	} else {
		var files []string
		cursor, yes, files, ok = trustDialog(screen, c.spec.Dir)
		if !ok {
			return Actions{}
		}
		if refused := c.untrusted(files); len(refused) > 0 {
			// Not answered: the start fails now, naming what the dialog loads.
			s.done, s.over = true, true
			return c.events(agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart, Trust: files,
				Text: blockedText(lineTexts(screen), c.cliVersion.Load())})
		}
	}
	return c.answerTrust(cursor, yes)
}

// answerTrust returns the key that takes the trust dialog's cursor toward
// the line that says yes, or Enter once it is on it.
func (c *codec) answerTrust(cursor, yes int) Actions {
	s := &c.scr
	if s.moved > 0 && cursor == s.from {
		return Actions{}
	}
	// A key that was not handed over is pressed on a later Tick.
	quiet, moved, from, mark := s.quiet, s.moved, s.from, s.mark
	failed := func(nothing bool) {
		if nothing && c.watch {
			s.quiet, s.moved, s.from, s.mark, s.done = quiet, moved, from, mark, false
		}
	}
	s.quiet = time.Time{} // the next key waits for the screen to change and settle again
	switch {
	case cursor == yes:
		s.done, s.mark = true, len(s.seen)
		return c.press(keyEnter, failed)
	case s.moved >= 2: // two choices: never more than one move is needed
		s.done = true
		return Actions{}
	case cursor < yes:
		s.moved, s.from = s.moved+1, cursor
		return c.press(keyDown, failed)
	default:
		s.moved, s.from = s.moved+1, cursor
		return c.press(keyUp, failed)
	}
}

// homeRefusal ends a start at the home folder's trust dialog: the home
// folder is never trusted automatically. declared are the files and
// directories the dialog, or the launch, found that trusting it loads.
func homeRefusal(declared, trustFiles, screen []string, version string) agent.Event {
	_, untrusted := directoryTrustPolicy(directoryTrustInput{Declarations: declared, Complete: true, HomeDialog: true}, trustFiles)
	reason := "hataori did not answer Claude Code's home-folder trust dialog: the home folder is never trusted automatically."
	if len(untrusted) > 0 {
		reason += " Untrusted hooks or settings: " + strings.Join(untrusted, ", ") + "."
	}
	return agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart, Text: blockedDialogText(reason, screen, version)}
}

// directoryRefusal ends a start at a trust dialog for a folder whose
// directories declare hooks, some of which, or of the settings files with
// them, trust_files does not list exactly (#855).
func directoryRefusal(untrusted, screen []string, version string) agent.Event {
	return agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart,
		Text: blockedDialogText("hataori did not answer Claude Code's folder-trust dialog because hooks declared in "+
			strings.Join(untrusted, ", ")+" can run commands without asking. List each untrusted directory or settings file exactly in trust_files to allow it.",
			screen, version)}
}

// terseRefusal returns the end of a start at the dialog of 2.1.353 (see
// terseDialog), and true, when the codec may not answer it yes: the home
// folder's; any, when the launch did not look at the workspace (a session on
// another machine, Spec.Found); and else by what the launch found, as the
// dialog would have named it before: directories that declare hooks need
// exact trust entries, as their dialog did (#855), and files those of an
// older dialog (untrusted).
func (c *codec) terseRefusal(home bool, screen []string) (agent.Event, bool) {
	version := c.cliVersion.Load()
	var loads []string
	if c.spec.Found != nil {
		loads = c.spec.Found.Loads
	}
	if home {
		return homeRefusal(loads, c.spec.TrustFiles, screen, version), true
	}
	if c.spec.Found == nil {
		return agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart,
			Text: blockedDialogText("hataori did not answer Claude Code's folder-trust dialog: this dialog no longer names the files "+
				"that trusting the folder loads, and hataori could not look at the workspace for them where this session runs.", screen, version)}, true
	}
	if slices.ContainsFunc(loads, func(f string) bool { return slices.Contains(directoryHooks, f) }) {
		eligible, untrusted := directoryTrustPolicy(directoryTrustInput{Declarations: loads, Complete: true}, c.spec.TrustFiles)
		if !eligible {
			return directoryRefusal(untrusted, screen, version), true
		}
		return agent.Event{}, false
	}
	if len(c.untrusted(loads)) > 0 {
		return agent.Event{Kind: agent.SessionEnded, Reason: agent.BlockedAtStart, Trust: loads,
			Text: blockedDialogText("hataori did not answer Claude Code's folder-trust dialog for you, because the workspace holds files "+
				"that trusting the folder loads: "+strings.Join(loads, ", ")+". Trusting the folder lets the repository's own settings run commands without asking. "+
				"hataori stops for any such file, whatever it holds; it has not judged this repository dangerous.", screen, version)}, true
	}
	return agent.Event{}, false
}

// blockedText is what a person reads of a start blocked at the trust
// dialog (#589): why hataori stopped, in plain words, and the dialog as the
// CLI drew it, from its warning on, one quoted line each. What to do next
// is the front end's to say: it knows its choices (the state event's
// trust names the files, #590). Then the CLI's version, when it was read.
func blockedText(screen []string, version string) string {
	return blockedDialogText("hataori did not answer Claude Code's folder-trust dialog for you, because the dialog names files of the repository: "+
		"trusting the folder lets the repository's own settings run commands without asking. "+
		"hataori stops for any such file, whatever it holds; it has not judged this repository dangerous.", screen, version)
}

// blockedDialogText quotes the trust dialog after the specific refusal reason.
func blockedDialogText(reason string, screen []string, version string) string {
	var b strings.Builder
	b.WriteString(reason)
	if lines := dialogBody(screen); len(lines) > 0 {
		b.WriteString("\nClaude Code showed:")
		for _, l := range lines {
			b.WriteString("\n> " + l)
		}
	}
	if version != "" {
		b.WriteString("\nClaude Code version: " + version)
	}
	return b.String()
}

// dialogBody is the trust dialog's text from its warning on, as the screen
// shows it, without the blank lines: "Claude Code'll be able to read,
// edit, and execute files here.", the lines naming the files, the guide's
// link and the choices, up to the footer: the workspace's path that 2.1.347
// may draw below it is left out, as the header is. The warning is found by
// the start of its first line, so a sentence the terminal wrapped is kept
// whole; without it, the text from the line naming the files on; and of the
// dialog of 2.1.353, which has neither, from its sentence on the home folder
// or the one below it on.
func dialogBody(screen []string) []string {
	lines := trimLines(screen)
	from := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "Claude Code'll") {
			from = i
			break
		}
	}
	for _, prefix := range []string{loadsPrefix, terseHome, terseText} {
		for i, l := range lines {
			if from < 0 && strings.HasPrefix(l, prefix) {
				from = i
			}
		}
	}
	if from < 0 {
		return nil
	}
	var out []string
	for _, l := range lines[from:] {
		if l != "" {
			out = append(out, l)
		}
	}
	for i := len(out) - 1; i >= 0; i-- {
		if slices.Contains(trustFooters, out[i]) {
			return out[:i+1]
		}
	}
	return out
}

// The MCP server dialog as 2.1.341 draws it (testdata/2.1.341/trust_mcp_one,
// trust_mcp_three): below a top rule, a header for one server, which names
// it, or for several; a passage about what servers may do; the choices; and
// a footer. With one server the choices are to use it, to use it and all
// future ones, or to go on without it; with several, a checked list of them.
var (
	mcpHeaderOne  = regexp.MustCompile(`^New MCP server found in this project: \S.*$`)
	mcpHeaderMany = regexp.MustCompile(`^[0-9]+ new MCP servers found in this project$`)
)

const mcpWarning = "MCP servers may execute code or access system resources. All tool calls require approval."

// mcpFooters are the dialog's last line, for one server and for several.
var mcpFooters = []string{
	"enter to confirm · esc to reject",
	"space to select · esc to reject all",
}

// mcpServerDialog reports whether the screen shows the MCP server dialog:
// its top rule, then its header, its warning and, last, its footer.
func mcpServerDialog(screen []screenLine) bool {
	raw, ok := belowNotice(trimBlank(screen))
	if !ok {
		return false
	}
	lines := trimLines(lineTexts(raw))
	if len(lines) < 4 || !isRule(lines[0]) || !slices.Contains(mcpFooters, lines[len(lines)-1]) {
		return false
	}
	if !mcpHeaderOne.MatchString(lines[1]) && !mcpHeaderMany.MatchString(lines[1]) {
		return false
	}
	return strings.Contains(joined(lines[2:len(lines)-1]), mcpWarning)
}

// mcpBlockedText is what a person reads of a start blocked at the MCP
// server dialog: why hataori stopped, the dialog as the CLI drew it, one
// quoted line each, and the CLI's version, when it was read.
func mcpBlockedText(screen []string, version string) string {
	var b strings.Builder
	b.WriteString("hataori stopped at Claude Code's MCP server dialog and did not answer it: " +
		"trusting the folder loaded .mcp.json, and Claude Code asks which of the MCP servers it declares to use. " +
		"hataori does not answer this dialog yet, so the session did not start.")
	var lines []string
	for _, l := range trimLines(screen) {
		if l != "" && !isRule(l) {
			lines = append(lines, l)
		}
	}
	if len(lines) > 0 {
		b.WriteString("\nClaude Code showed:")
		for _, l := range lines {
			b.WriteString("\n> " + l)
		}
	}
	if version != "" {
		b.WriteString("\nClaude Code version: " + version)
	}
	return b.String()
}

// firstRunLines are lines of the first screen of the CLI's first-run setup,
// in their order: the choice of a theme.
var firstRunLines = []string{
	"Let's get started.",
	"Choose the text style that looks best with your terminal",
}

// firstRunScreen reports whether the screen shows the first screen of the
// first-run setup, which the CLI draws until somebody has finished it on
// this machine (#3054).
func firstRunScreen(screen []screenLine) bool {
	raw, ok := belowNotice(trimBlank(screen))
	if !ok {
		return false
	}
	lines := trimLines(lineTexts(raw))
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "Welcome to Claude Code") {
		return false
	}
	want := firstRunLines
	for _, l := range lines {
		if len(want) > 0 && l == want[0] {
			want = want[1:]
		}
	}
	return len(want) == 0
}

// firstRunText is what a person reads of a start blocked at the first-run
// setup: what to do, and the CLI's version, when it was read.
func firstRunText(version string) string {
	t := "Claude Code has not been set up on this machine yet: it is waiting at its first-run setup, which only a person can finish. " +
		"Open claude once in a terminal on the machine that runs hataori, as the same user, and finish the setup (theme and login). " +
		"Then start a new thread."
	if version != "" {
		t += "\nClaude Code version: " + version
	}
	return t
}

// settingsFiles are the files --setting-sources user leaves out: a launch
// without the project's settings (Spec.NoProjectSettings) may answer a
// dialog that names them.
var settingsFiles = []string{".claude/settings.json", ".claude/settings.local.json"}

// untrusted returns the files of the trust dialog's list that the codec may
// not answer yes for: none in a confined session, whose launch ignores the
// project's files (design, section 7.1), and those Spec.TrustFiles does not
// list in an ordinary one, but for the settings files when the launch
// leaves them out (Spec.NoProjectSettings).
func (c *codec) untrusted(files []string) []string {
	if c.spec.Confine != nil {
		return nil
	}
	var out []string
	for _, f := range files {
		if c.spec.NoProjectSettings && slices.Contains(settingsFiles, f) {
			continue
		}
		if !slices.Contains(c.spec.TrustFiles, f) {
			out = append(out, f)
		}
	}
	return out
}

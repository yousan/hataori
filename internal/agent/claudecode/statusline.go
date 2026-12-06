package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/host"
)

// The status line. Claude Code gives the command of the statusLine setting
// its session's state as JSON on stdin, rate_limits among it (design,
// section 7.2; docs/notes/agent-usage-limits.md). hataori's settings set
// that command to `hataori statusline`, which replaces the user's status
// line, so the command runs the user's own one with the same input and
// prints what it printed: the user's line still shows in hataori's panes.
// It hands rate_limits to the session host as a hook call of the event
// statusLineEvent, only when they change. A repeated value may be cached
// by an idle CLI and is no evidence of a new observation (#923).
const (
	statusLineEvent = "hataori:statusline"
	// limitsEvery is how long a reported snapshot is treated as current
	// without a changed observation, and so the Every of its Limits events.
	limitsEvery = 5 * time.Minute
	// statusLineRefresh is the refreshInterval hataori sets, in seconds,
	// unless the user's status line asks for a shorter one: the command runs
	// at least that often, so a changed snapshot is noticed promptly.
	statusLineRefresh = 60
	// statusLineLast is the file in the state directory that holds what
	// was last handed on, and when.
	statusLineLast = "claude-statusline-last.json"
)

// userLineTimeout bounds the user's status line command. Its process group
// is killed when the command finishes or reaches this deadline.
var userLineTimeout = 10 * time.Second

// statusLine is the statusLine setting.
type statusLine struct {
	Type            string `json:"type"`
	Command         string `json:"command"`
	Padding         *int   `json:"padding,omitempty"`
	RefreshInterval int    `json:"refreshInterval,omitempty"` // seconds
}

// userStatusLine returns the status line the user would have without
// hataori's --settings: from the settings files Claude Code reads below the
// command line, highest first (the project's local and shared settings in
// the workspace, then the user's own), the first that sets one. It only
// reads them. Managed settings rank above --settings, so a status line set
// there replaces hataori's and needs nothing here.
func (a *Adapter) userStatusLine(dir string) (statusLine, bool) {
	var files []string
	if dir != "" {
		files = append(files, filepath.Join(dir, ".claude", "settings.local.json"), filepath.Join(dir, ".claude", "settings.json"))
	}
	if d := a.configDir(); d != "" {
		files = append(files, filepath.Join(d, "settings.json"))
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var s struct {
			StatusLine *statusLine `json:"statusLine"`
		}
		if json.Unmarshal(b, &s) != nil || s.StatusLine == nil {
			continue
		}
		if s.StatusLine.Type == "command" && s.StatusLine.Command != "" {
			return *s.StatusLine, true
		}
		return statusLine{}, false // set there, but to no command: nothing shows
	}
	return statusLine{}, false
}

// configDir is Claude Code's configuration directory in the CLI's
// environment.
func (a *Adapter) configDir() string {
	var home string
	for _, kv := range a.environ() {
		k, v, _ := bytes.Cut([]byte(kv), []byte("="))
		switch string(k) {
		case "CLAUDE_CONFIG_DIR":
			if len(v) > 0 {
				return string(v)
			}
		case "HOME":
			home = string(v)
		}
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".claude")
}

// statusLineSetting is hataori's statusLine for a session in dir whose
// state directory is stateDir; with user, it shows the user's own too.
func (a *Adapter) statusLineSetting(dir, stateDir string, user bool) statusLine {
	cmd := shellQuote(a.hataori) + " statusline --last " + shellQuote(filepath.Join(stateDir, statusLineLast))
	s := statusLine{Type: "command", RefreshInterval: statusLineRefresh}
	if u, ok := a.userStatusLine(dir); ok && user {
		cmd += " --run " + shellQuote(u.Command)
		s.Padding = u.Padding
		if u.RefreshInterval > 0 && u.RefreshInterval < s.RefreshInterval {
			s.RefreshInterval = u.RefreshInterval
		}
	}
	s.Command = cmd
	return s
}

// StatusLineUsageText documents `hataori statusline`.
const StatusLineUsageText = `usage: hataori statusline --last FILE [--run COMMAND]

Claude Code's status line in a hataori session. Reads the status line's
input on stdin, hands its rate_limits to the session host named by
$` + host.HookEnvVar + ` when they change (FILE keeps what was handed on
last). Unchanged cached values do not renew the report's age. Runs COMMAND
with sh and the same input, and prints what it printed. Descendants remaining
in its process group are killed when COMMAND ends or times out. Exit status
0, or 64 for bad arguments.
`

// StatusLineMain is `hataori statusline`. Nothing it fails to do stops
// the user's line from showing.
func StatusLineMain(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	fs := flag.NewFlagSet("statusline", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	last := fs.String("last", "", "")
	run := fs.String("run", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *last == "" {
		fmt.Fprint(stderr, StatusLineUsageText)
		return 64
	}
	input, _ := io.ReadAll(io.LimitReader(stdin, 1<<20))
	line := make(chan []byte, 1)
	go func() { line <- userLine(*run, input) }()
	if socket := getenv(host.HookEnvVar); socket != "" {
		handOn(socket, *last, input, time.Now())
	}
	stdout.Write(<-line)
	return 0
}

// userLine runs the user's status line command with input, cleans up its
// process group on completion or timeout, and returns what it printed.
func userLine(command string, input []byte) []byte {
	if command == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), userLineTimeout)
	defer cancel()
	finishedR, finishedW, err := os.Pipe()
	if err != nil {
		return nil
	}
	defer finishedR.Close()
	defer finishedW.Close()
	// The outer shell reports command completion separately from stdout, which
	// descendants may keep open. Only it inherits the completion descriptor.
	cmd := exec.Command("sh", "-c", `sh -c "$1" 3>&-; printf . >&3`, "statusline", command)
	cmd.ExtraFiles = []*os.File{finishedW}
	cmd.Stdin = bytes.NewReader(input)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second // bound pipes even if a command leaves its group
	if err := cmd.Start(); err != nil {
		return nil
	}
	finishedW.Close()
	finished := make(chan struct{})
	go func() {
		var b [1]byte
		finishedR.Read(b[:])
		close(finished)
	}()
	select {
	case <-finished:
	case <-ctx.Done():
	}
	// Never Wait before this kill: the unreaped group leader reserves its PID
	// even if it has already exited. No cancellation callback or delayed signal
	// may target the group after Wait makes that identity reusable.
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	finishedR.Close()
	<-finished
	cmd.Wait()
	return out.Bytes()
}

// lastHandedOn is the content of the --last file.
type lastHandedOn struct {
	At      int64           `json:"at"` // Unix ms
	Payload json.RawMessage `json:"payload"`
}

// handOn hands the input's rate_limits to the host, unless the same was
// already handed on. An unchanged CLI snapshot may be arbitrarily old, so
// even a periodic refresh must not give it a new observation time.
// An input without rate_limits hands on nothing: the account reports none
// (or none yet).
func handOn(socket, last string, input []byte, now time.Time) {
	var in struct {
		RateLimits json.RawMessage `json:"rate_limits"`
	}
	if json.Unmarshal(input, &in) != nil || len(in.RateLimits) == 0 || string(in.RateLimits) == "null" {
		return
	}
	var compact bytes.Buffer
	if json.Compact(&compact, in.RateLimits) != nil {
		return
	}
	payload, _ := json.Marshal(map[string]any{"hook_event_name": statusLineEvent, "rate_limits": json.RawMessage(compact.Bytes())})
	var prev lastHandedOn
	if b, err := os.ReadFile(last); err == nil && json.Unmarshal(b, &prev) == nil &&
		sameStatusLinePayload(prev.Payload, payload) {
		return
	}
	if _, err := host.Call(socket, payload, false, 5*time.Second); err != nil {
		return
	}
	// Two runs at once may both hand on the same value: one more line in
	// the host's log, read as the same report. Each writes a file of its
	// own and renames it, so the file is always one whole record.
	b, _ := json.Marshal(lastHandedOn{At: now.UnixMilli(), Payload: payload})
	f, err := os.CreateTemp(filepath.Dir(last), filepath.Base(last)+".*")
	if err != nil {
		return
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil && cerr == nil {
		err = os.Rename(f.Name(), last)
	}
	if err != nil {
		os.Remove(f.Name())
	}
}

// sameStatusLinePayload compares values rather than JSON spelling: object
// order, whitespace and numeric formatting do not make a new observation.
// The previous file may have been written by an older version.
func sameStatusLinePayload(a, b []byte) bool {
	var av, bv any
	return json.Unmarshal(a, &av) == nil && json.Unmarshal(b, &bv) == nil && reflect.DeepEqual(av, bv)
}

// windowMinutes are the lengths of the windows Claude Code names.
var windowMinutes = map[string]int64{"five_hour": 300, "seven_day": 10080}

// decodeLimits reads the rate_limits a status line call handed on, taken
// by the host at at. Windows come in the order five_hour, seven_day, then
// any other by name; one without used_percentage is left out.
func decodeLimits(raw json.RawMessage, at time.Time) *agent.LimitReport {
	var ws map[string]struct {
		Used   *float64 `json:"used_percentage"`
		Resets *float64 `json:"resets_at"`
	}
	if json.Unmarshal(raw, &ws) != nil {
		return nil
	}
	names := make([]string, 0, len(ws))
	for n := range ws {
		names = append(names, n)
	}
	rank := func(n string) int {
		switch n {
		case "five_hour":
			return 0
		case "seven_day":
			return 1
		}
		return 2
	}
	slices.SortFunc(names, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	r := &agent.LimitReport{At: at, Every: limitsEvery, Windows: []agent.LimitWindow{}, Cached: true}
	for _, n := range names {
		w := ws[n]
		if w.Used == nil {
			continue
		}
		lw := agent.LimitWindow{Name: n, Minutes: windowMinutes[n], Used: int(math.Round(*w.Used))}
		if w.Resets != nil && *w.Resets > 0 {
			lw.Resets = time.Unix(int64(*w.Resets), 0)
		}
		r.Windows = append(r.Windows, lw)
	}
	return r
}

package wire

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/wire/golden"
)

var update = flag.Bool("update", false, "write the golden files of a new protocol version")

// goldenFile holds all golden messages of the current version.
var goldenFile = filepath.Join("testdata", "protocol", Version+".jsonl")

const sumsFile = "testdata/protocol/SUMS"

var (
	exampleTime = time.Date(2026, 1, 2, 3, 4, 5, 678000000, time.UTC)
	exampleID   = control.ThreadID(7)
	// A text a file holds, and its version.
	written         = "Plan: then land it\n"
	exampleVersion  = "527eed0ee7bad274b51cb93299ac76645fdb7be3afa6b1e4589f8ebeb87dc9da"
	exampleLink     = control.LinkRef{Client: "discord", Channel: "C0123", Thread: "T0456"}
	exampleAttached = control.LinkRef{Client: "discord", Channel: "C0123", Thread: "T0400"}
	exampleInfo     = control.ThreadInfo{Machine: "build", PlacementPending: true, PlacementReason: "waiting for room", Availability: &control.MachineAvailability{State: "ready", At: exampleTime}, ID: exampleID, Scope: "C0123", Links: []control.ThreadLink{{LinkRef: exampleLink, Opened: true}, {LinkRef: exampleAttached}}, Title: "Fix the build", Name: "Build fix, take two", Repo: "https://example.com/repo.git",
		State: control.Running, StartedBy: "webhook:W1", Created: exampleTime, Updated: exampleTime,
		Agent: "claude-code", Model: "opus", Effort: "high", Turns: 12, Last: "Running the tests...", Background: 1,
		Context: &control.Context{Used: 45000, Size: 200000}, Tokens: &control.TokenCount{Turn: 2450, Today: 98000}, LastTurn: &control.TurnCost{Tools: 7, Input: 150, CacheRead: 2000, CacheWrite: 200, Output: 100}, Terminal: "/dev/pts/3", Kind: control.KindOrdinary}
	exampleConfined = control.ThreadInfo{ID: 2, Scope: "C0123", Links: []control.ThreadLink{{LinkRef: control.LinkRef{Client: "discord", Channel: "C0123", Thread: "T0455"}, Opened: true}}, Title: "Supervisor of this channel",
		State: control.Idle, StartedBy: "owner", Created: exampleTime, Updated: exampleTime, Confined: true, Kind: control.KindSupervisor, Outside: []control.OutsideText{{Kind: "message", ID: "message-outside"}}, LastOutside: []control.OutsideText{{Kind: "file", ID: "file-outside"}}, TitleOutside: []control.OutsideText{{Kind: "message", ID: "message-outside"}}, LastTextOutside: []control.OutsideText{{Kind: "file", ID: "file-outside"}}}
)

// eventData is an example of every event kind's data.
var eventData = map[control.EventKind]string{
	"approval_asked":       `{"request":"approval-1","action":"interrupt","target":8,"turn":12,"reason":"urgent","principal":"sv1","from":"supervisor:C0123","outside":[{"kind":"message","id":"message-outside"}]}`,
	"approval_answered":    `{"request":"approval-1","allow":true,"outcome":"not_interrupted","target":8,"principal":"alice","from":"discord:W1","link":{"client":"discord","channel":"C0123","thread":"T0456"},"via":"dashboard"}`,
	"proposal_made":        `{"deferred":9,"action":"send","machine":"build","agent":"claude-code","effort":"high","from":"supervisor:C0123","model":"opus","number":3,"principal":"sv1","question":"request-1","repo":"https://example.com/repo.git","research":true,"request":"proposal-1","target":8,"text":"Run the tests.","outside":[{"kind":"file","id":"file-outside"}]}`,
	"proposal_answered":    `{"deferred":9,"action":"send","allow":true,"from":"discord:W1","link":{"client":"discord","channel":"C0123","thread":"T0456"},"number":3,"outcome":"failed","principal":"alice","reason":"the plugin guard stopped it at before_agent_run","reason_code":"plugin_stopped","reason_params":{"plugin":"guard","point":"before_agent_run"},"request":"proposal-1","target":8,"via":"dashboard"}`,
	"thread_created":       `{"effort":"high","from":"discord:W1","kind":"ordinary","model":"opus","principal":"dispatch","repo":"https://example.com/repo.git","research":true,"session":3,"thread":7,"via":"proposal"}`,
	"state":                `{"detail":"the folder-trust dialog names .mcp.json","from":"creating","reason":"blocked at start","session":3,"to":"failed","trust":[".mcp.json"]}`,
	"turn_started":         `{"by":"caller","from":"discord:W1","key":"M0789","principal":"dispatch","session":3,"turn":12}`,
	"turn_ended":           `{"background":1,"by":"caller","detail":"Provider rejected access; check account settings.","from":"discord:W1","outcome":"failure","principal":"dispatch","reason":"unavailable","session":3,"subagents":["agent_1"],"turn":12}`,
	"post_sent":            `{"event":41,"link":{"channel":"C0123","client":"discord","thread":"T0456"},"message":"M0999","part":0,"text":"All tests pass."}`,
	"post_cancelled":       `{"edit":true,"event":41,"failed":true,"link":{"channel":"C0123","client":"discord","thread":"T0456"},"part":0,"plugin":"secret-scan","reason":"it did not answer within 5s"}`,
	"post_refused":         `{"event":41,"link":{"channel":"C0123","client":"discord","thread":"T0456"},"message":"M0999","part":0,"reason":"discord: post: 403 Missing Access (code 50001)"}`,
	"input":                `{"files":[{"name":"picture.png","path":"m-message-0-picture.png","size":123,"sha256":"527eed0ee7bad274b51cb93299ac76645fdb7be3afa6b1e4589f8ebeb87dc9da"},{"name":"archive.zip","reason":"unsupported file type","reason_code":"attachmentreason.skip.unsupported_type"}],"after":"Say which tests failed.","before":"Answer in English.","from":"discord:W1","link":{"channel":"C0123","client":"discord","thread":"T0456"},"principal":"dispatch","session":3,"text":"Run the tests.","turn":12,"via":"dashboard"}`,
	"input_waiting":        `{"session":3,"input":"42","reason":"Enter could not be handed to the agent's window"}`,
	"input_waits":          `{"running":[12,15],"session":3}`,
	"input_failed":         `{"from":"discord:W1","input":"42","key":"M0789","link":{"channel":"C0123","client":"discord","thread":"T0456"},"principal":"dispatch","reason":"not delivered","session":3,"text":"Run the tests.","via":"dashboard"}`,
	"answer":               `{"files":[{"name":"picture.png","path":"m-message-0-picture.png","size":123,"sha256":"527eed0ee7bad274b51cb93299ac76645fdb7be3afa6b1e4589f8ebeb87dc9da"},{"name":"archive.zip","reason":"unsupported file type","reason_code":"attachmentreason.skip.unsupported_type"}],"from":"discord:W1","link":{"channel":"C0123","client":"discord","thread":"T0456"},"principal":"dispatch","request":"3:toolu_2","session":3,"text":"blue","turn":13,"via":"dashboard"}`,
	"stop":                 `{"from":"discord:W1","principal":"alice","session":3,"turn":12,"via":"dashboard"}`,
	"text":                 `{"final":true,"session":3,"text":"All tests pass."}`,
	"plan_updated":         `{"session":3,"text":"- [x] Inspect\n- [~] Implement\n- [ ] Verify"}`,
	"tool_started":         `{"activity":"arguments: echo hello","id":"toolu_1","parent":"agent_1","session":3,"summary":"Bash: echo hello","tool":"Bash"}`,
	"tool_ended":           `{"activity":"result: hello; exit 0","id":"toolu_1","session":3,"tool":"Bash"}`,
	"subagent_started":     `{"id":"agent_1","name":"general-purpose","session":3}`,
	"subagent_ended":       `{"id":"agent_1","session":3}`,
	"request":              `{"approval":false,"choices":["red","blue"],"multi":true,"request":"3:toolu_2","session":3,"text":"Which colours?"}`,
	"request_withdrawn":    `{"request":"3:toolu_2","session":3}`,
	"file_out":             `{"caption":"The report and its data.","file":"/srv/hataori/state/sessions/3/out/report.pdf","more":["/srv/hataori/state/sessions/3/out/data.csv"],"session":3}`,
	"usage":                `{"cache_read":1200,"cache_write":300,"context_size":200000,"context_used":45000,"input":800,"model":"opus","output":150,"session":3,"turn":12}`,
	"login_lost":           `{"agent":"claude-code","outage":1,"thread":7}`,
	"machine_availability": `{"machine":"build","state":"away","since":1700000000000,"reason":"transport"}`,
	"machine_action":       `{"action":"stop","state":"refused","reason":"the original request is no longer open","reason_code":"not_open"}`,
	"placement":            `{"machine":"build","pending":false,"reason":""}`,
	"login_restored":       `{"agent":"claude-code","outage":1,"scopes":["C0123"],"threads":[7]}`,
	"agent_switch":         `{"agent":"codex","state":"not_applied","reason":"agent_not_configured"}`,
	"session_replaced":     `{"agent":"codex","new_session":4,"reason":"agent switched","session":3}`,
	"start_chosen":         `{"choice":"trusted","event":41,"from":"discord:U0123","new_session":4,"principal":"alice","session":3,"via":"dashboard"}`,
	"reopened":             `{"conversation":"resume","principal":"alice","session":3,"workspace":"restored"}`,
	"named":                `{"channel":"C0123","client":"discord","name":"Fix the build","thread":"T0456"}`,
	"layout":               `{"client":"discord"}`,
	"removal_refused":      `{"detail":"commit 9fceb02 on refs/heads/fix-build","kind":"submodule","principal":"dispatch","reason":"unpushed commit on a branch","repo":"vendor/lib","session":3,"trigger":"command"}`,
	control.CaughtUp:       ``,
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// examples is one encoded example of every message, of every operation's
// request and response, and of every event kind, by golden file name.
func examples(t *testing.T) map[string]any {
	t.Helper()
	ex := map[string]any{
		"hello.json":         hello{Version: Version},
		"hello-token.json":   hello{Version: Version, Token: "example-token-never-issued"},
		"hello-refusal.json": hello{Version: Version, Error: versionError("2.0", Version).Error()},
		"response-error.json": response{ID: 5, Error: &wireError{Code: "not_supported",
			Message: `wire: operation "Unheard": not supported`}},
	}
	args := map[string]any{
		"PluginViews":  struct{}{},
		"PluginView":   control.PluginViewRequest{Plugin: "metrics", View: "status", Query: exampleViewQuery},
		"DeferredSend": control.DeferredSendRequest{Action: "queue", Number: 9, Target: exampleID, Key: "stable-instruction", Text: "Run focused checks after the turn."},
		"Threads":      threadsArgs{Filter: control.Filter{Scope: "C0123", Link: &exampleLink}},
		"Thread":       threadArgs{ID: exampleID, Recent: 2000, Events: 5},
		"ThreadEvents": threadEventsArgs{ID: exampleID, Before: 42, Limit: 100},
		"HostStatus":   struct{}{},
		"Scopes":       scopesArgs{},
		"SetName":      setNameArgs{Link: control.LinkRef{Client: "discord", Channel: "C0123"}, Name: "#builds"},
		"Layout":       layoutArgs{},
		"SetLayout": setLayoutArgs{Client: "discord", Groups: []control.LayoutGroup{
			{Channels: []control.LayoutChannel{{ID: "C0100", Name: "#welcome", URL: "https://chat.example.com/C0100", Threads: []control.LayoutThread{}}}},
			{ID: "G0200", Name: "Work", Channels: []control.LayoutChannel{{ID: "C0123", Name: "#builds", URL: "https://chat.example.com/C0123",
				Threads: []control.LayoutThread{{ID: "T0456", Name: "Fix the build", URL: "https://chat.example.com/T0456"}}}}},
		}},
		"Start": control.StartRequest{Machine: "build", Agent: "codex", Key: "M0789", Scope: "C0123", Repo: "https://example.com/repo.git",
			Input: control.Input{Text: "Fix the build.", ScopeFiles: []string{"notes/brief.md"}}, Model: "opus", Effort: "high", Research: true},
		"Send":                 sendArgs{ID: exampleID, Key: "M0790", Input: control.Input{Text: "And the docs.", ScopeFiles: []string{"notes/brief.md"}, Link: &exampleLink}, Busy: control.Deliver},
		"AskInterrupt":         askInterruptArgs{ID: exampleID, Key: "ask-1", Reason: "urgent"},
		"Answer":               answerArgs{Request: "3:toolu_2", Answer: control.Answer{Text: "blue", Choices: []string{"blue"}, Link: &exampleLink}},
		"Stop":                 stopArgs{ID: exampleID, Turn: 12},
		"Close":                closeArgs{ID: exampleID},
		"Link":                 linkArgs{ID: exampleID, Link: control.LinkRef{Client: "discord", Channel: "C0999", Thread: ""}},
		"Remove":               removeArgs{ID: exampleID},
		"Reopen":               reopenArgs{ID: exampleID},
		"SwitchAgent":          control.SwitchAgentRequest{ID: exampleID, Key: "M0791", Agent: "codex", Model: "gpt-5.5", Effort: "medium"},
		"TakeIn":               control.TakeInRequest{Window: "tmux:/tmp/tmux-1000/default,4242,%4", Scope: "C0123", Key: "take-1"},
		"Release":              releaseArgs{ID: exampleID},
		"Trust":                trustArgs{ID: exampleID, Session: 3, Files: []string{".mcp.json"}},
		"Trusts":               trustsArgs{},
		"StartWithoutSettings": startWithoutSettingsArgs{ID: exampleID, Session: 3},
		"Untrust":              untrustArgs{ID: 2},
		"Events":               eventsArgs{Filter: control.Filter{}, After: 41},
		"Workspace":            workspaceArgs{ID: exampleID},
		"SignInLink":           signInLinkArgs{Way: control.WayWeb},
		"DashboardSetup":       control.DashboardSetupRequest{Action: "plan", Key: "request-fixture", Listen: "127.0.0.1:7466"},
		"Terminal":             terminalArgs{ID: exampleID, Run: "5f0c9a1e7b3d4c2a8e6f1b0d9c7a5e3f", After: 1024},
		"HostTerminals":        hostTerminalsArgs{},
		"HostScreen":           hostScreenArgs{Pane: "%3"},
		"HostView":             hostScreenArgs{Pane: "%3"},
		"Limits":               limitsArgs{},
		"Clients":              clientsArgs{},
		"Forge":                control.ForgeRequest{Repo: "acme/widgets", Read: control.ForgeReadPull, Number: 42},
		"Remind":               control.RemindRequest{At: &exampleTime, Note: "Has thread 7 ended?"},
		"Files":                control.FilesRequest{Op: control.FilesWrite, Path: "notes/plan.md", Text: &written, Version: exampleVersion},
		"AttachTerminal":       attachTerminalArgs{ID: exampleID},
		"AttachWorker":         attachTerminalArgs{ID: exampleID},
		"OperateHost":          operateHostArgs{Pane: "%3"},
		"HostKeys": hostKeysArgs{Keys: []control.HostKey{{Key: "C-c"}, {Text: "make test"}, {Key: "Enter"},
			{Text: "line one\nline two", Paste: true}}},
		"End": endArgs{},
	}
	results := map[string]any{
		"DeferredSend": control.DeferredSend{Number: 9, State: "proposed", Target: exampleID, Session: 3, Text: "Run focused checks after the turn.", Reason: "awaiting a person", Proposal: 3, Created: exampleTime, Updated: exampleTime},
		"Threads":      []control.ThreadInfo{exampleInfo, exampleConfined, {ID: 9, Kind: control.KindConversation, State: control.Waiting, Restricted: true, Links: []control.ThreadLink{}}},
		"Thread": control.ThreadDetail{ThreadInfo: exampleInfo, Recent: "Reading the code.\n\nRunning the tests...",
			Cancelled: []control.CancelledPost{{Time: exampleTime, Link: exampleLink, Event: 41, Part: 0, Plugin: "secret-scan",
				Failed: true, Edit: true, Reason: "The post holds a secret."}},
			Refused: []control.RefusedPost{{Time: exampleTime, Link: exampleLink, Event: 41, Part: 0, Message: "M0999",
				Reason: "discord: post: 403 Missing Access (code 50001)"}},
			FailedStart: &control.FailedStart{Session: 3, Event: 41, Reason: "blocked at start", Detail: "The start-up dialog names .mcp.json.",
				Trust: []string{".mcp.json"}, Text: "Fix the build.", Supervisor: 2},
			Requests: []control.Request{{ID: "3:toolu_2", Kind: control.Question, Text: "Which colour?",
				Choices: []control.Choice{{Label: "red", Token: "red"}, {Label: "blue", Token: "blue"}}}},
			Events: []control.Event{{Pos: 42, Thread: exampleID, Scope: "C0123", Time: exampleTime, Kind: "text",
				Data: raw(`{"final":false,"session":3,"text":"Running the tests..."}`)}}},
		"ThreadEvents": []control.Event{{Pos: 41, Thread: exampleID, Scope: "C0123", Time: exampleTime, Kind: "input",
			Data: raw(`{"from":"discord:U0456","principal":"alice","session":3,"text":"Fix the build.","turn":1}`)}},
		"HostStatus": control.HostStatus{ObservedAt: exampleTime, Load1: new(1.25), Load5: new(2.5), Load15: new(3.75), CPUs: new(8), MemoryAvailableBytes: new(uint64(4096)), MemoryTotalBytes: new(uint64(8192)), DiskAvailableBytes: new(uint64(16384))},
		"Scopes":     []control.ScopeInfo{{Key: "C0123", Name: "#builds"}, {Key: "C0456", Unlisted: true}},
		"Layout": []control.ChatLayout{{Client: "discord", Groups: []control.LayoutGroup{
			{Channels: []control.LayoutChannel{{ID: "C0100", Name: "#welcome", URL: "https://chat.example.com/C0100", Threads: []control.LayoutThread{}}}},
			{ID: "G0200", Name: "Work", Channels: []control.LayoutChannel{{ID: "C0123", Name: "#builds", URL: "https://chat.example.com/C0123", Scope: "C0123",
				Threads: []control.LayoutThread{{ID: "T0456", Name: "Fix the build", URL: "https://chat.example.com/T0456", Thread: exampleID},
					{ID: "T0457", Name: "A question", URL: "https://chat.example.com/T0457"}}}}},
		}}},
		"Start":  exampleID,
		"TakeIn": exampleID,
		"Reopen": control.Reopened{Workspace: control.ReopenRestored, Conversation: control.ReopenResume},
		"Trusts": []control.TrustedFile{{ID: 2, Scope: "C0123", Repo: "https://example.com/repo.git", File: ".mcp.json",
			By: "alice", At: exampleTime}},
		"AskInterrupt": control.RequestID("approval-1"),
		"Link":         control.LinkRef{Client: "discord", Channel: "C0999", Thread: "T0999"},
		"Workspace": control.WorkspaceState{Branch: "fix-build", Base: "9fceb02d0ae598e95dc970b74767f19372d61af8",
			Added: 12, Removed: 3, Uncommitted: 2, Unpushed: 1, Fetched: &exampleTime, FiltersDisabled: true},
		"SignInLink":     "https://dashboard.example.com/signin#t=Q2hhbmdlIG1lIGV2ZXJ5IHRpbWU",
		"DashboardSetup": control.DashboardSetupStatus{Reference: "intent-fixture", Version: exampleVersion, State: "requested", Listen: "127.0.0.1:7466", Change: true, Message: "Inspect the exact plan before applying."},
		"HostTerminals": []control.HostTerminal{
			{Device: "/dev/pts/3", Process: "vim", Activity: &exampleTime, Tmux: &control.TmuxPane{Pane: "%3",
				Session: "work", Window: "1", WindowName: "editor", Index: "0", Dir: "/home/alice/src", Attached: true}},
			{Device: "/dev/pts/4", Process: "claude", Activity: &exampleTime, Tmux: &control.TmuxPane{Pane: "%4",
				Session: "work", Window: "2", Index: "0", Dir: "/home/alice/src/api", Attached: true},
				Reported: &control.ReportedSession{Window: "tmux:/tmp/tmux-1000/default,4242,%4", Agent: "claude-code",
					Session: "00000000-0000-4000-8000-000000000001", Dir: "/home/alice/src/api", Event: "UserPromptSubmit",
					At: exampleTime, Thread: &exampleID}},
			{Device: "/dev/pts/5", Process: "bash"},
		},
		"HostScreen":     "$ make\nok\n",
		"HostView":       control.HostView{Screen: "$ make\nok\n$ ", CursorX: 2, CursorY: 2},
		"OperateHost":    hostOperation{Idle: 300},
		"AttachTerminal": control.Attachment{Socket: "/srv/hataori/state/sessions/7/host.sock", Number: 7},
		"AttachWorker":   control.WorkerAttachment{Number: 7, Destination: "worker-alias", Root: "/srv/worker", Main: "main-A", Installation: "worker-A", Thread: 7, Session: "s-7", Run: "run-A"},
		"Clients":        []control.ClientState{{Client: "discord", Connected: false, Since: exampleTime}},
		"Forge": control.ForgeAnswer{Repo: "acme/widgets", Pull: &control.ForgePullDetail{
			ForgePull: control.ForgePull{Number: 42, Title: "Fix the build", State: "open", Branch: "fix-build", Base: "main",
				Author: control.ForgeAuthor{Login: "alice", Write: true}, Updated: exampleTime, URL: "https://forge.example.com/acme/widgets/pull/42"},
			Body: "Closes #41.", Head: "9fceb02d0ae598e95dc970b74767f19372d61af8", MergeState: "clean",
			Reviews: control.ForgeReviewList{Items: []control.ForgeReview{
				{Author: control.ForgeAuthor{Login: "bob", Write: true}, State: "APPROVED", Body: "Looks good.", Submitted: exampleTime,
					URL: "https://forge.example.com/acme/widgets/pull/42#review-1"},
				{Author: control.ForgeAuthor{Login: "stranger"}, State: "COMMENTED", Submitted: exampleTime,
					URL: "https://forge.example.com/acme/widgets/pull/42#review-2", Withheld: true}}},
			Comments: control.ForgeCommentList{Items: []control.ForgeComment{}},
			ReviewComments: control.ForgeCommentList{Items: []control.ForgeComment{{Author: control.ForgeAuthor{Login: "bob", Write: true},
				Body: "Why this change?", Path: "build.sh", Created: exampleTime, URL: "https://forge.example.com/acme/widgets/pull/42#comment-3"}}},
			Files: control.ForgeFileList{Items: []control.ForgeFile{{Path: "build.sh", Status: "modified", Additions: 3, Deletions: 1}}, More: true},
			Checks: control.ForgeChecks{Commit: "9fceb02d0ae598e95dc970b74767f19372d61af8", State: "pending", Items: []control.ForgeCheck{
				{Kind: "check_run", Name: "test", State: "completed", Conclusion: "success", URL: "https://forge.example.com/acme/widgets/runs/5"},
				{Kind: "status", Name: "deploy/preview", State: "pending"}}}}},
		"Remind":      control.RemindAnswer{Number: 3, At: exampleTime},
		"SwitchAgent": int64(8),
		"Files":       control.FilesAnswer{File: &control.ScopeFile{Path: "notes/plan.md", Size: 19, Version: exampleVersion}},
		"Limits": []control.AgentLimits{{Agent: "claude-code", At: exampleTime, Every: 300, Windows: []control.LimitWindow{
			{Name: "five_hour", Minutes: 300, Used: 4, Resets: &exampleTime},
			{Name: "seven_day", Minutes: 10080, Used: 21, Resets: &exampleTime}}}},
	}
	results["PluginViews"] = []control.PluginView{exampleView}
	results["PluginView"] = exampleViewData
	ex["terminal.json"] = response{ID: 1, Terminal: &control.TerminalChunk{Run: "5f0c9a1e7b3d4c2a8e6f1b0d9c7a5e3f",
		Pos: 1046, Reset: false, Cols: 120, Rows: 40, Data: []byte("\x1b[32mok\x1b[0m tests pass\r\n")}}
	ex["operate-ended.json"] = response{ID: 1, Ended: control.HostIdle}
	// A Forge read of whether a pull request is in the running build.
	// Since 3.29.
	in, merged := true, true
	ex["request-Forge-deployed.json"] = request{ID: 1, Op: "Forge", Args: mustJSON(control.ForgeRequest{Repo: "acme/widgets", Read: control.ForgeReadDeployed, Number: 42})}
	ex["response-Forge-deployed.json"] = response{ID: 1, Result: mustJSON(control.ForgeAnswer{Repo: "acme/widgets", Deployed: &control.ForgeDeployed{
		Build: "1f2e3d4c5b6a79880706f5e4d3c2b1a098765432", Pull: 42, Merged: &merged, Commit: "9fceb02d0ae598e95dc970b74767f19372d61af8", In: &in}})}
	ex["response-HostStatus-unknown.json"] = response{ID: 1, Result: mustJSON(control.HostStatus{ObservedAt: exampleTime})}

	// Files listed, one read, a passage replaced, and a write that did not
	// fit. Since 3.41.
	ex["request-Files-list.json"] = request{ID: 1, Op: "Files", Args: mustJSON(control.FilesRequest{Op: control.FilesList})}
	ex["response-Files-list.json"] = response{ID: 1, Result: mustJSON(control.FilesAnswer{Files: []control.ScopeFile{
		{Path: "AGENTS.md", Size: 19, Version: exampleVersion}, {Path: "notes/photo.png", Size: 48213}}})}
	ex["request-Files-read.json"] = request{ID: 1, Op: "Files", Args: mustJSON(control.FilesRequest{Op: control.FilesRead, Path: "notes/plan.md"})}
	ex["response-Files-read.json"] = response{ID: 1, Result: mustJSON(control.FilesAnswer{File: &control.ScopeFile{Path: "notes/plan.md", Size: 19, Version: exampleVersion, Text: written}})}
	out := ""
	ex["request-Files-edit.json"] = request{ID: 1, Op: "Files", Args: mustJSON(control.FilesRequest{Op: control.FilesEdit, Path: "notes/plan.md", Old: "then land it", New: &out})}
	ex["response-Files-refused.json"] = response{ID: 1, Result: mustJSON(control.FilesAnswer{
		File: &control.ScopeFile{Path: "notes/plan.md", Size: 19, Version: exampleVersion, Text: written}, Refused: "the file has changed since that version"})}
	// Exact private owner decisions and a non-bearer scoped approval; since 4.4.
	for _, action := range []string{"request-review", "approve", "deny", "revoke"} {
		r := control.DashboardSetupRequest{Action: action, Reference: "member-intent-fixture", Scope: "scope-fixture"}
		if action != "request-review" {
			r.Version = exampleVersion
		}
		ex["request-DashboardSetup-decision-"+action+".json"] = request{ID: 1, Op: "DashboardSetup", Args: mustJSON(r)}
	}
	g := control.DashboardGrant{Instance: "instance-fixture", Reference: "member-intent-fixture", Version: exampleVersion, Requester: "member", Identity: "chat:member-fixture", Scope: "scope-fixture", Route: "local"}
	for _, state := range []string{"approved", "denied", "revoked"} {
		out := control.DashboardSetupStatus{Reference: g.Reference, Version: g.Version, State: state, Requester: g.Requester, Identity: g.Identity, Scope: g.Scope, Route: g.Route, Message: "Exact owner decision; listener readiness is separate."}
		if state == "approved" {
			out.Granted = true
			out.Grant = &g
			out.Ready = true
		}
		ex["response-DashboardSetup-decision-"+state+".json"] = response{ID: 1, Result: mustJSON(out)}
	}
	// Notification-only member requests share pending/status routing, not owner permissions.
	for _, action := range []string{"request", "request-status", "request-resume"} {
		r := control.DashboardSetupRequest{Action: action, Scope: "scope-fixture"}
		if action == "request" {
			r.Key = "member-request-fixture"
			r.Route = "local"
		} else {
			r.Reference = "member-intent-fixture"
		}
		ex["request-DashboardSetup-member-"+action+".json"] = request{ID: 1, Op: "DashboardSetup", Args: mustJSON(r)}
	}
	for _, notice := range []string{"queued", "deferred", "delivered", "delivery_unknown", "retry_exhausted"} {
		out := control.DashboardSetupStatus{Reference: "member-intent-fixture", Version: exampleVersion, State: "pending", Scope: "scope-fixture", Route: "local", Notification: notice, Message: "Request only; no permission granted."}
		if notice != "queued" {
			out.Attempts = 1
			out.NotificationOutcome = "not_delivered"
		}
		if notice == "retry_exhausted" {
			out.Attempts = 3
		}
		if notice == "delivered" {
			out.NotificationOutcome = "delivered"
		}
		if notice == "delivery_unknown" {
			out.NotificationOutcome = "sending"
		}
		if notice == "deferred" {
			out.RetryAt = exampleTime.Add(10 * time.Minute).Unix()
		}
		ex["response-DashboardSetup-member-"+notice+".json"] = response{ID: 1, Result: mustJSON(out)}
	}
	// Setup examples contain non-bearer intent only, never sign-in material.
	for _, action := range []string{"help", "apply", "status", "resume", "cancel"} {
		r := control.DashboardSetupRequest{Action: action}
		if action != "help" {
			r.Reference = "intent-fixture"
		}
		if action == "apply" || action == "cancel" {
			r.Version = exampleVersion
		}
		ex["request-DashboardSetup-"+action+".json"] = request{ID: 1, Op: "DashboardSetup", Args: mustJSON(r)}
	}
	for _, state := range []string{"instructions_shown", "restart_required", "ready", "conflict", "cancelled"} {
		s := control.DashboardSetupStatus{State: state, Message: "Private setup status."}
		if state != "instructions_shown" {
			s.Reference = "intent-fixture"
			s.Version = exampleVersion
			s.Listen = "127.0.0.1:7466"
		}
		s.Applied = state == "restart_required" || state == "ready"
		s.RestartRequired = state == "restart_required"
		s.Ready = state == "ready"
		ex["response-DashboardSetup-"+state+".json"] = response{ID: 1, Result: mustJSON(s)}
	}
	// A reminder set with a delay, and one cancelled.
	ex["request-Remind-delay.json"] = request{ID: 1, Op: "Remind", Args: mustJSON(control.RemindRequest{Delay: 7200, Note: "Has thread 7 ended?"})}
	ex["request-Remind-cancel.json"] = request{ID: 1, Op: "Remind", Args: mustJSON(control.RemindRequest{Cancel: 3})}
	for op := range operations {
		a, ok := args[op]
		if !ok {
			t.Fatalf("no example of %s's arguments", op)
		}
		ex["request-"+op+".json"] = request{ID: 1, Op: op, Args: mustJSON(a)}
		resp := response{ID: 1}
		if r, ok := results[op]; ok {
			resp.Result = mustJSON(r)
		}
		ex["response-"+op+".json"] = resp
	}
	// The requests the daemon sends a client, and their answers. Since 3.16.
	changed := "Run the tests, then fix the build."
	daemonArgs := map[string]any{
		control.OpPluginView: control.PluginViewCall{View: "status", Query: exampleViewQuery, Left: 15000},
		control.OpHook:       control.HookRequest{Point: "before_agent_run", Thread: exampleID, Scope: "C0123", Text: "Run the tests.", Left: 15000},
		control.OpPluginStarted: control.PluginStarted{Plugin: "secret-scan", Scopes: []string{"C0123"}, Operations: []string{"Threads"},
			Events: []string{"turn_ended"}, Hooks: []control.GrantedHook{{Point: "message_sending", Priority: 100, Timeout: 5000, OnFailure: "block"}},
			Conversation: true},
		control.OpPluginStopping: control.PluginStopping{Plugin: "secret-scan", Left: 10000},
	}
	daemonResults := map[string]any{
		control.OpPluginView: exampleViewData,
		control.OpHook:       control.HookAnswer{Action: control.HookContinue, Text: &changed},
	}
	for op := range requests {
		a, ok := daemonArgs[op]
		if !ok {
			t.Fatalf("no example of the arguments of the request %s", op)
		}
		ex["request-"+op+".json"] = request{ID: 1, Op: op, Args: mustJSON(a)}
		resp := response{ID: 1}
		if r, ok := daemonResults[op]; ok {
			resp.Result = mustJSON(r)
		}
		ex["response-"+op+".json"] = resp
	}
	ex["response-hook-stop.json"] = response{ID: 2, Result: mustJSON(control.HookAnswer{Action: control.HookStop, Reason: "The input holds a secret."})}
	ex["response-hook-add.json"] = response{ID: 3, Result: mustJSON(control.HookAnswer{Action: control.HookContinue,
		Before: "Answer in English.", After: "Say which tests failed."})}
	ex["response-error-stopped.json"] = response{ID: 6, Error: encodeError(fmt.Errorf("core: Send in %q: %w", "C0123",
		&control.Stopped{Point: "before_agent_run", Plugin: "secret-scan", Reason: "The input holds a secret."}))}
	ex["response-error-proposed.json"] = response{ID: 7, Error: encodeError(fmt.Errorf("core: Send in %q: %w", "C0123", &control.Proposed{Number: 3}))}
	ex["response-error-reopen_refused.json"] = response{ID: 8, Error: encodeError(fmt.Errorf("core: reopen 7: %w",
		&control.ReopenRefused{Reason: "thread 9, another supervisor thread of this scope, is open: only one is open at a time"}))}
	ex["response-error-action_held.json"] = response{ID: 9, Error: encodeError(control.ErrActionHeld)}
	for kind := range control.EventKinds {
		d, ok := eventData[kind]
		if !ok {
			t.Fatalf("no example of the event %s", kind)
		}
		e := control.Event{Pos: 42, Thread: exampleID, Scope: "C0123", Time: exampleTime, Kind: kind}
		if d != "" {
			e.Data = raw(d)
		}
		if kind == control.CaughtUp {
			e.Thread, e.Scope = 0, ""
		} else if err := control.CheckEvent(e); err != nil {
			t.Fatalf("the example of %s: %v", kind, err)
		}
		// Every field of the kind is in its example, optional ones too, so
		// that a change to any field changes a golden file.
		var m map[string]any
		json.Unmarshal(e.Data, &m)
		for _, f := range control.EventKinds[kind] {
			if _, ok := m[f.Name]; !ok {
				t.Fatalf("the example of %s has no field %s", kind, f.Name)
			}
		}
		ex["event-"+string(kind)+".json"] = response{ID: 1, Event: &e}
	}
	// Preserve the refused-action example and cover the pending extension.
	ex["event-machine_action-pending.json"] = response{ID: 1, Event: &control.Event{
		Pos: 42, Thread: exampleID, Scope: "C0123", Time: exampleTime, Kind: "machine_action",
		Data: raw(`{"action":"held","state":"pending","reason":"The machine is unavailable; accepted actions wait for reconciliation. No pending stop has stopped anything.","reason_code":"machine_unavailable"}`),
	}}
	// A withdrawn queued input carries its code since 4.23.
	ex["event-machine_action-withdrawn.json"] = response{ID: 1, Event: &control.Event{
		Pos: 42, Thread: exampleID, Scope: "C0123", Time: exampleTime, Kind: "machine_action",
		Data: raw(`{"action":"pending input","reason":"authorization or scope changed; queued delivery was withdrawn","reason_code":"pending_withdrawn","state":"refused"}`),
	}}
	return ex
}

// encode is a message as it goes over the socket.
func encode(v any) []byte {
	var b bytes.Buffer
	json.NewEncoder(&b).Encode(v)
	return b.Bytes()
}

// messageSum preserves the original directory checksum: sorted names, lengths
// and exact message bytes, independent of their archive representation.
func messageSum(messages map[string][]byte) string {
	names := make([]string, 0, len(messages))
	for name := range messages {
		names = append(names, name)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		b := messages[name]
		fmt.Fprintf(h, "%s\n%d\n", name, len(b))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func readGolden(t *testing.T, path string) map[string][]byte {
	t.Helper()
	messages, err := golden.Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return messages
}

// writeGolden creates a new archive in name order. Only this call's newly
// created, incomplete file is removed on failure; existing files stay untouched.
func writeGolden(path string, messages map[string][]byte) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		f.Close()
		if err != nil {
			if removeErr := os.Remove(path); removeErr != nil {
				err = fmt.Errorf("%w; remove incomplete archive: %v", err, removeErr)
			}
		}
	}()
	names := make([]string, 0, len(messages))
	for name := range messages {
		names = append(names, name)
	}
	sort.Strings(names)
	e := json.NewEncoder(f)
	e.SetEscapeHTML(false)
	for _, name := range names {
		if err := e.Encode(struct {
			Name string `json:"name"`
			Data string `json:"data"`
		}{Name: name, Data: string(messages[name])}); err != nil {
			return err
		}
	}
	return f.Close()
}

func readSums(t *testing.T) (map[string]string, []byte) {
	t.Helper()
	sums := map[string]string{}
	b, err := os.ReadFile(sumsFile)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if v, s, ok := strings.Cut(l, " "); ok {
			sums[v] = s
		}
	}
	return sums, b
}

// The encodings are those of the golden files of this version, and no
// version's golden files changed since its checksum was recorded.
func TestGolden(t *testing.T) {
	checkGolden(t, Version)
}

// version is explicit so the growth regression can freeze today's messages
// under future versions using the same updater and checksum verification.
func checkGolden(t *testing.T, version string) {
	t.Helper()
	goldenFile := filepath.Join("testdata", "protocol", version+".jsonl")
	ex := examples(t)
	sums, manifest := readSums(t)
	if *update {
		if _, recorded := sums[version]; recorded {
			t.Fatalf("version %s is recorded in %s: change the version before writing new golden files", version, sumsFile)
		}
		messages := make(map[string][]byte, len(ex))
		for name, v := range ex {
			messages[name] = encode(v)
		}
		f, err := os.CreateTemp(filepath.Dir(sumsFile), ".SUMS-*")
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(f.Name())
		defer f.Close()
		sum := messageSum(messages)
		if err := writeGolden(goldenFile, messages); os.IsExist(err) {
			// A previous attempt may have written the archive but failed to
			// append SUMS. Register it only if every name and byte matches.
			if messageSum(readGolden(t, goldenFile)) != sum {
				t.Fatalf("unrecorded archive %s differs from the new examples", goldenFile)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		manifest = append(manifest, []byte(fmt.Sprintf("%s %s\n", version, sum))...)
		if _, err := f.Write(manifest); err != nil {
			t.Fatal(err)
		}
		if err := f.Chmod(0o644); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		// Publish only the complete manifest. A failed write must leave all
		// frozen checksums intact and the new version safe to retry.
		if err := os.Rename(f.Name(), sumsFile); err != nil {
			t.Fatal(err)
		}
		sums[version] = sum
	}
	messages := readGolden(t, goldenFile)
	if len(messages) != len(ex) {
		t.Errorf("%d golden messages in %s, %d examples", len(messages), goldenFile, len(ex))
	}
	for name, v := range ex {
		want, ok := messages[name]
		if !ok {
			t.Errorf("%s: missing from %s", name, goldenFile)
			continue
		}
		if got := encode(v); !bytes.Equal(got, want) {
			t.Errorf("%s: the encoding changed in version %s:\n got %s\nwant %s", name, version, got, want)
		}
	}
	// Check both directions: no recorded version may disappear, and no
	// archive may bypass SUMS. The unchanged digests prove that every old
	// message name and byte is still present, with no extra messages.
	files, err := filepath.Glob(filepath.Join("testdata", "protocol", "*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(sums) {
		t.Errorf("%d archives, %d recorded versions", len(files), len(sums))
	}
	for version, want := range sums {
		t.Run(version, func(t *testing.T) {
			path := filepath.Join("testdata", "protocol", version+".jsonl")
			if got := messageSum(readGolden(t, path)); got != want {
				t.Errorf("the golden messages of version %s differ from their checksum in %s: a version's encodings never change; change the version", version, sumsFile)
			}
		})
	}
	for _, path := range files {
		version := strings.TrimSuffix(filepath.Base(path), ".jsonl")
		if _, ok := sums[version]; !ok {
			t.Errorf("version %s has no checksum in %s", version, sumsFile)
		}
	}
	if _, ok := sums[version]; !ok {
		t.Errorf("version %s has no checksum in %s", version, sumsFile)
	}
}

// Every golden message decodes and encodes again to the same bytes: the
// file is what the code reads as well as what it writes.
func TestGoldenRoundTrip(t *testing.T) {
	for name, b := range readGolden(t, goldenFile) {
		var v any = &response{}
		switch {
		case strings.HasPrefix(name, "hello"):
			v = &hello{}
		case strings.HasPrefix(name, "request-"):
			v = &request{}
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := encode(v); !bytes.Equal(got, b) {
			t.Errorf("%s: decoded and encoded again:\n got %s\nwant %s", name, got, b)
		}
	}
}

// Small messages must not each occupy a filesystem block in every checkout.
// Scale the budget with recorded versions, rather than cap protocol history.
func TestGoldenStorageBudget(t *testing.T) {
	entries, err := os.ReadDir("testdata/protocol")
	if err != nil {
		t.Fatal(err)
	}
	sums, manifest := readSums(t)
	if limit := len(sums) + 1; len(entries) > limit {
		t.Errorf("%d protocol fixture files, want at most %d (one per version plus SUMS)", len(entries), limit)
	}
	const blockSize = 4096
	allocated := int64(blockSize) // Include the directory itself.
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			t.Fatal(err)
		}
		if !info.Mode().IsRegular() {
			t.Errorf("%s: want archives and SUMS to be regular files", entry.Name())
			continue
		}
		allocated += (info.Size() + blockSize - 1) / blockSize * blockSize
	}
	// Allow 64 KiB per recorded version, plus SUMS and the directory. The
	// original 100-file/3-MiB goal measured the one-time compaction; a fixed
	// global limit would prevent following the documented version procedure.
	budget := int64(len(sums))*64*1024 + int64((len(manifest)+blockSize-1)/blockSize+1)*blockSize
	if allocated > budget {
		t.Errorf("protocol fixtures occupy %d bytes in 4 KiB blocks, want at most %d for %d versions", allocated, budget, len(sums))
	}
}

// Exercise 50 successive freezes of today's messages, including the actual
// -update path, all frozen SUMS checks, round trips and the storage budget.
func TestGoldenVersionGrowth(t *testing.T) {
	const versionEnv = "HATAORI_TEST_GOLDEN_VERSION"
	if version := os.Getenv(versionEnv); version != "" {
		checkGolden(t, version)
		TestGoldenRoundTrip(t)
		TestGoldenStorageBudget(t)
		return
	}
	root := t.TempDir()
	if err := os.CopyFS(filepath.Join(root, "testdata", "protocol"), os.DirFS("testdata/protocol")); err != nil {
		t.Fatal(err)
	}
	_, originalManifest := readSums(t)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	major, minorText, ok := strings.Cut(Version, ".")
	minor, err := strconv.Atoi(minorText)
	if !ok || err != nil {
		t.Fatalf("invalid protocol version %q", Version)
	}
	for i := 1; i <= 50; i++ {
		version := fmt.Sprintf("%s.%d", major, minor+i)
		cmd := exec.Command(binary, "-test.run=^TestGoldenVersionGrowth$", "-update")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), versionEnv+"="+version)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("freeze future version %s: %v\n%s", version, err, out)
		}
	}
	manifest, err := os.ReadFile(filepath.Join(root, sumsFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(manifest, originalManifest) || bytes.Count(manifest, []byte("\n")) != bytes.Count(originalManifest, []byte("\n"))+50 {
		t.Fatal("growth did not preserve the original SUMS and append 50 versions")
	}
}

// Exercise the actual -update command in an isolated fixture directory where
// the current version has not yet been frozen.
func TestGoldenUpdate(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "testdata", "protocol")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sums, _ := readSums(t)
	var manifest bytes.Buffer
	for version, sum := range sums {
		if version == Version {
			continue
		}
		name := version + ".jsonl"
		b, err := os.ReadFile(filepath.Join("testdata", "protocol", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&manifest, "%s %s\n", version, sum)
	}
	if err := os.WriteFile(filepath.Join(root, sumsFile), manifest.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func() ([]byte, error) {
		cmd := exec.Command(binary, "-test.run=^TestGolden$", "-update")
		cmd.Dir = root
		return cmd.CombinedOutput()
	}
	path := filepath.Join(dir, Version+".jsonl")
	if os.Geteuid() != 0 {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		if out, err := run(); err == nil {
			t.Fatalf("update in a read-only fixture directory succeeded:\n%s", out)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("failed update left an archive: %v", err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := run(); err != nil {
		t.Fatalf("freeze new version: %v\n%s", err, out)
	}
	if got := messageSum(readGolden(t, path)); got != sums[Version] {
		t.Fatal("new archive does not contain the original messages")
	}
	// Simulate an interrupted attempt after the archive was written but
	// before SUMS was updated. An identical archive must permit a retry.
	if err := os.WriteFile(filepath.Join(root, sumsFile), manifest.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err != nil {
		t.Fatalf("retry with a complete unrecorded archive: %v\n%s", err, out)
	}
	before, err := os.ReadFile(filepath.Join(root, sumsFile))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := run(); err == nil || !bytes.Contains(out, []byte("change the version")) {
		t.Fatalf("rewriting a recorded version was not refused: %v\n%s", err, out)
	}
	after, err := os.ReadFile(filepath.Join(root, sumsFile))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("refused update changed SUMS: %v", err)
	}
}

func TestGoldenArchiveWritePreservesMessages(t *testing.T) {
	messages, err := golden.Read(goldenFile)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "new.jsonl")
	if err := writeGolden(path, messages); err != nil {
		t.Fatal(err)
	}
	got, err := golden.Read(path)
	if err != nil || !reflect.DeepEqual(got, messages) {
		t.Fatalf("message names or bytes changed: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeGolden(path, nil); !os.IsExist(err) {
		t.Fatalf("overwriting a frozen archive: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("frozen archive was changed: %v", err)
	}
	other := filepath.Join(t.TempDir(), "same.jsonl")
	if err := writeGolden(other, messages); err != nil {
		t.Fatal(err)
	}
	repeated, err := os.ReadFile(other)
	if err != nil || !bytes.Equal(before, repeated) {
		t.Fatalf("archive writing is not deterministic: %v", err)
	}
}

package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Synthetic procfs metadata and lsof records exercise policy, not parsing
// claims about a new capture. The helper also emits held-FD/thread markers.
func TestUnreadableLinuxProcessPolicy(t *testing.T) {
	uid := os.Geteuid()
	if uid == 0 || uid != os.Getuid() {
		t.Skip("policy applies only to ordinary users")
	}
	for _, tc := range []struct {
		name, metadata, scenario string
		state                    string // the task's stat state; "" is S
		owner                    int
		mode                     os.FileMode
		ignore, thread, nofd     bool
		fd, pid, tid             string // fd: a descriptor instead of cwd; pid, tid: replace 12345, 23456
		uids                     string // replaces the four owner fields
		want                     Reason
		// gone leaves out the thread's procfs entry: only its leader's
		// remains. calls are the lsof calls that report the fault.
		gone      bool
		calls     string
		wantCalls int
		// scenarioCalls are the lsof calls that report the scenario's
		// records; by default, those that report the fault.
		scenarioCalls string
	}{
		{name: "own fd 0 ignored", owner: uid, mode: 0700, fd: "0", ignore: true},
		{name: "own fd 0", owner: uid, mode: 0700, fd: "0", want: UnknownUse},
		{name: "other user fd 0 private", owner: uid + 1, mode: 0700, fd: "0"},
		{name: "other user fd 0 shared", owner: uid + 1, mode: 0755, fd: "0", want: UnknownUse},
		{name: "other user rtd", mode: 0700, fd: "rtd"},
		{name: "own txt", owner: uid, mode: 0700, fd: "txt", want: UnknownUse},
		{name: "own fd 7 ignored", owner: uid, mode: 0700, fd: "7", ignore: true},
		{name: "noncanonical fd", mode: 0700, fd: "00", want: UnknownUse},
		{name: "zero PID", mode: 0700, fd: "0", pid: "0", want: UnknownUse},
		{name: "zero PID ignored", owner: uid, mode: 0700, pid: "0", ignore: true, want: UnknownUse},
		{name: "zero thread", mode: 0700, thread: true, tid: "0", want: UnknownUse},
		{name: "zero thread ignored", owner: uid, mode: 0700, thread: true, tid: "0", ignore: true, want: UnknownUse},
		{name: "root private", mode: 0700},
		{name: "other user private", owner: uid + 1, mode: 0700},
		{name: "group accessible", mode: 0750, want: UnknownUse},
		{name: "world accessible", mode: 0755, want: UnknownUse},
		{name: "own user", owner: uid, mode: 0700, want: UnknownUse},
		{name: "own user ignored", owner: uid, mode: 0700, ignore: true},
		{name: "own user ignored shared parent", owner: uid, mode: 0755, ignore: true},
		{name: "other user shared even if ignored", mode: 0755, ignore: true, want: UnknownUse},
		{name: "own NOFD", owner: uid, mode: 0700, nofd: true, want: UnknownUse},
		{name: "ignored NOFD", owner: uid, mode: 0700, nofd: true, ignore: true},
		{name: "other user NOFD", mode: 0700, nofd: true},
		{name: "other user thread", mode: 0700, thread: true},
		{name: "own thread", owner: uid, mode: 0700, thread: true, want: UnknownUse},
		{name: "ignored thread", owner: uid, mode: 0700, thread: true, ignore: true},
		{name: "missing status", mode: 0700, metadata: "missing status", want: UnknownUse},
		// A stat that no longer reads is an entry whose process exited
		// after it was pinned: retried, then decided like an exited process.
		{name: "missing stat retried", mode: 0700, metadata: "missing stat", wantCalls: 4},
		{name: "missing stat last attempt", owner: uid, mode: 0700, metadata: "missing stat", calls: "1,3,5", wantCalls: 6},
		{name: "bad stat", mode: 0700, metadata: "bad stat", want: UnknownUse},
		{name: "bad UID", mode: 0700, metadata: "bad UID", want: UnknownUse},
		{name: "missing UID", mode: 0700, metadata: "missing UID", want: UnknownUse},
		{name: "mixed UID", mode: 0700, metadata: "mixed UID", want: UnknownUse},
		{name: "mixed UID ignored", mode: 0700, metadata: "mixed UID", ignore: true, want: UnknownUse},
		// uids: the four Uid: fields; "self" is this user, "other" another.
		{name: "other user setuid root", mode: 0700, uids: "other 0 0 0"},
		{name: "root setuid other user", mode: 0700, uids: "0 other other other"},
		{name: "other user setuid root thread", mode: 0700, thread: true, uids: "other 0 other 0"},
		{name: "other user setuid root shared", mode: 0755, uids: "other 0 0 0", want: UnknownUse},
		{name: "own setuid root", mode: 0700, uids: "self 0 0 0", want: UnknownUse},
		{name: "own setuid root ignored", mode: 0700, uids: "self 0 0 0", ignore: true, want: UnknownUse},
		{name: "root setuid own ignored", mode: 0700, uids: "0 self self self", ignore: true, want: UnknownUse},
		{name: "own saved ID ignored", mode: 0700, uids: "other other self other", ignore: true, want: UnknownUse},
		{name: "symlink boundary", mode: 0700, metadata: "symlink boundary", want: UnknownUse},
		{name: "mirror probe without root", mode: 0700, metadata: "no root", want: UnknownUse},
		{name: "mirror probe outside boundary", mode: 0700, metadata: "outside boundary", want: UnknownUse},
		{name: "non-workspace own command", owner: uid, mode: 0700, metadata: "no root", ignore: true, want: UnknownUse},
		{name: "cwd still used by ignored command", owner: uid, mode: 0700, ignore: true, scenario: "in use", want: InUse},
		{name: "cwd still used by other user", mode: 0700, scenario: "in use", want: InUse},
		{name: "file still used by ignored command", owner: uid, mode: 0700, ignore: true, scenario: "in use file", want: InUse},
		{name: "own zombie NOFD", owner: uid, mode: 0700, nofd: true, state: "Z"},
		{name: "own dead NOFD", owner: uid, mode: 0700, nofd: true, state: "X"},
		{name: "own zombie cwd", owner: uid, mode: 0700, state: "Z"},
		{name: "own zombie fd 3", owner: uid, mode: 0700, fd: "3", state: "Z"},
		{name: "own zombie thread", owner: uid, mode: 0700, thread: true, nofd: true, state: "Z"},
		{name: "other user zombie NOFD private", owner: uid + 1, mode: 0700, nofd: true, state: "Z"},
		{name: "other user zombie NOFD shared", owner: uid + 1, mode: 0755, nofd: true, state: "Z"},
		{name: "root zombie NOFD shared", mode: 0755, nofd: true, state: "Z"},
		{name: "zombie without status", mode: 0755, nofd: true, state: "Z", metadata: "missing status"},
		{name: "own running NOFD", owner: uid, mode: 0700, nofd: true, state: "R", want: UnknownUse},
		{name: "own disk sleep NOFD", owner: uid, mode: 0700, nofd: true, state: "D", want: UnknownUse},
		{name: "own stopped NOFD", owner: uid, mode: 0700, nofd: true, state: "T", want: UnknownUse},
		{name: "other user running NOFD shared", owner: uid + 1, mode: 0755, nofd: true, state: "R", want: UnknownUse},
		{name: "live thread of zombie leader", owner: uid, mode: 0700, thread: true, nofd: true, metadata: "zombie leader", want: UnknownUse},
		{name: "zombie stat with a mismatched pid", owner: uid, mode: 0700, nofd: true, metadata: "mismatched zombie stat", want: UnknownUse},
		{name: "exited thread retried", owner: uid, mode: 0700, thread: true, gone: true, wantCalls: 4},
		{name: "exited thread other user leader", mode: 0700, thread: true, gone: true, calls: "1,3,5", wantCalls: 6},
		{name: "exited thread other user leader after", mode: 0700, thread: true, gone: true, calls: "2,4,6", wantCalls: 6},
		{name: "exited thread own leader", owner: uid, mode: 0700, thread: true, gone: true, calls: "1,3,5", want: UnknownUse, wantCalls: 6},
		{name: "exited thread ignored leader", owner: uid, mode: 0700, thread: true, gone: true, calls: "1,3,5", ignore: true, wantCalls: 6},
		{name: "exited thread shared parent", mode: 0755, thread: true, gone: true, calls: "1,3,5", want: UnknownUse, wantCalls: 6},
		{name: "exited thread zombie leader", owner: uid, mode: 0700, thread: true, gone: true, calls: "1,3,5", state: "Z", wantCalls: 6},
		{name: "exited thread running leader", owner: uid, mode: 0700, thread: true, gone: true, calls: "1,3,5", state: "R", want: UnknownUse, wantCalls: 6},
		{name: "exited thread and leader", mode: 0700, thread: true, gone: true, calls: "1,3,5", metadata: "no leader", wantCalls: 6},
		{name: "exited thread and leader after", owner: uid, mode: 0700, thread: true, gone: true, calls: "2,4,6", metadata: "no leader", wantCalls: 6},
		{name: "exited thread and leader NOFD", mode: 0700, thread: true, nofd: true, gone: true, calls: "1,3,5", metadata: "no leader", wantCalls: 6},
		{name: "exited thread and leader rtd", mode: 0700, thread: true, fd: "rtd", gone: true, calls: "1,3,5", metadata: "no leader", wantCalls: 6},
		{name: "exited thread and leader txt", mode: 0700, thread: true, fd: "txt", gone: true, calls: "1,3,5", metadata: "no leader", wantCalls: 6},
		{name: "exited thread and leader fd 3", mode: 0700, thread: true, fd: "3", gone: true, calls: "1,3,5", metadata: "no leader", wantCalls: 6},
		{name: "exited thread and leader cwd in use", mode: 0700, thread: true, gone: true, calls: "1,3,5", metadata: "no leader", scenario: "in use", scenarioCalls: "5", want: InUse, wantCalls: 6},
		{name: "exited thread and leader without procfs", mode: 0700, thread: true, gone: true, calls: "1,3,5", metadata: "no procfs", want: UnknownUse, wantCalls: 6},
		{name: "exited thread and leader procfs not a directory", mode: 0700, thread: true, gone: true, calls: "1,3,5", metadata: "procfs file", want: UnknownUse, wantCalls: 2},
		{name: "exited thread leader stat gone", owner: uid, mode: 0700, thread: true, gone: true, calls: "1,3,5", metadata: "missing stat", wantCalls: 6},
		// "thread left" keeps the exited thread's entry, without its stat.
		{name: "thread stat gone own leader", owner: uid, mode: 0700, thread: true, gone: true, calls: "1,3,5", metadata: "thread left", want: UnknownUse, wantCalls: 6},
		{name: "thread stat gone other user leader", mode: 0700, thread: true, gone: true, calls: "1,3,5", metadata: "thread left", wantCalls: 6},
		{name: "thread stat gone shared parent", mode: 0755, thread: true, gone: true, calls: "1,3,5", metadata: "thread left", want: UnknownUse, wantCalls: 6},
		{name: "thread still there", owner: uid, mode: 0700, thread: true, calls: "1,3,5", want: UnknownUse, wantCalls: 2},
		// "exited process" leaves out the process's procfs entry, but not procfs.
		{name: "exited process retried", mode: 0700, metadata: "exited process", wantCalls: 4},
		{name: "exited process own user retried", owner: uid, mode: 0700, metadata: "exited process", wantCalls: 4},
		{name: "exited process NOFD retried", mode: 0700, nofd: true, metadata: "exited process", wantCalls: 4},
		{name: "exited process last attempt", mode: 0700, metadata: "exited process", calls: "1,3,5", wantCalls: 6},
		{name: "exited process last attempt after", mode: 0700, metadata: "exited process", calls: "2,4,6", wantCalls: 6},
		{name: "exited process shared parent", mode: 0755, metadata: "exited process", calls: "1,3,5", wantCalls: 6},
		{name: "exited process cwd in use", mode: 0700, metadata: "exited process", calls: "1,3,5", scenario: "in use", scenarioCalls: "5", want: InUse, wantCalls: 6},
		{name: "exited process cwd in use after", mode: 0700, metadata: "exited process", calls: "2,4,6", scenario: "in use", scenarioCalls: "6", want: InUse, wantCalls: 6},
		{name: "exited process unidentified file", mode: 0700, metadata: "exited process", calls: "1,3,5", scenario: "unidentified file", scenarioCalls: "5", want: UnknownUse, wantCalls: 6},
		{name: "exited process without procfs", mode: 0700, metadata: "no procfs", calls: "1,3,5", want: UnknownUse, wantCalls: 6},
		{name: "exited process procfs not a directory", mode: 0700, metadata: "procfs file", calls: "1,3,5", want: UnknownUse, wantCalls: 2},
		{name: "process still there", owner: uid, mode: 0700, calls: "1,3,5", want: UnknownUse, wantCalls: 2},
		{name: "process still there shared parent", mode: 0755, calls: "1,3,5", want: UnknownUse, wantCalls: 2},
		{name: "missing thread marker", mode: 0700, scenario: "missing thread", want: UnknownUse},
		{name: "missing held marker", mode: 0700, scenario: "missing held FD", want: UnknownUse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			ws := filepath.Join(root, Dir)
			top := filepath.Join(ws, "7")
			proc := filepath.Join(root, "proc")
			pid, tid := "12345", "23456"
			if tc.pid != "" {
				pid = tc.pid
			}
			if tc.tid != "" {
				tid = tc.tid
			}
			id, rel := pid, pid
			thread := ""
			if tc.thread {
				thread, id, rel = tid, tid, pid+"/task/"+tid
			}
			pd := filepath.Join(proc, rel)
			if tc.gone {
				id, pd = pid, filepath.Join(proc, pid)
			}
			bin := filepath.Join(root, "bin")
			absent := []string{"no leader", "exited process", "no procfs", "procfs file"}
			for _, dir := range []string{top, proc, pd, bin} {
				if dir == pd && slices.Contains(absent, tc.metadata) ||
					dir == proc && (tc.metadata == "no procfs" || tc.metadata == "procfs file") {
					continue
				}
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.metadata {
			case "procfs file":
				if err := os.WriteFile(proc, nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "thread left":
				if err := os.MkdirAll(filepath.Join(proc, pid, "task", tid), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(ws, tc.mode); err != nil {
				t.Fatal(err)
			}
			if tc.metadata == "symlink boundary" {
				private := filepath.Join(root, "private")
				if err := os.Rename(ws, private); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(private, ws); err != nil {
					t.Fatal(err)
				}
			}
			const command = "gpg (agent)"
			state := "S"
			if tc.state != "" {
				state = tc.state
			}
			stat := id + " (" + command + ") " + state + " 1 2 3\n"
			status := fmt.Sprintf("Name:\tignored\nUid:\t%d\t%d\t%d\t%d\n", tc.owner, tc.owner, tc.owner, tc.owner)
			if tc.uids != "" {
				r := strings.NewReplacer("self", strconv.Itoa(uid), "other", strconv.Itoa(uid+1), " ", "\t")
				status = "Name:\tignored\nUid:\t" + r.Replace(tc.uids) + "\n"
			}
			switch tc.metadata {
			case "bad stat":
				stat = "99999 (wrong process) S 1\n"
			case "mismatched zombie stat":
				// A stat whose pid field is not the entry's is rejected
				// before its state is read, even when that state is Z.
				stat = "99999 (" + command + ") Z 1\n"
			case "zombie leader":
				// The leader's state never stands in for a live thread's.
				if err := os.WriteFile(filepath.Join(proc, pid, "stat"), []byte(pid+" ("+command+") Z 1 2 3\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "bad UID":
				status = "Uid:\tinvalid\t0\t0\t0\n"
			case "missing UID":
				status = "Name:\tignored\n"
			case "mixed UID":
				status = "Uid:\t0\t" + strconv.Itoa(uid) + "\t0\t0\n"
			}
			for name, data := range map[string]string{"stat": stat, "status": status} {
				if tc.metadata != "missing "+name && !slices.Contains(absent, tc.metadata) {
					if err := os.WriteFile(filepath.Join(pd, name), []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			fd, kind, failure := "cwd", "unknown", "cwd (readlink: Permission denied)"
			if tc.nofd {
				fd, kind, failure = "NOFD", "", "fd (opendir: Permission denied)"
			}
			switch tc.fd {
			case "":
			case "rtd":
				fd, failure = tc.fd, "root (readlink: Permission denied)"
			case "txt":
				fd, failure = tc.fd, "exe (readlink: Permission denied)"
			default:
				fd, failure = tc.fd, "fd/"+tc.fd+" (readlink: Permission denied)"
			}
			calls := tc.calls
			if calls == "" {
				calls = "1,2"
			}
			cfg := syntheticProcessProof{Top: top, Calls: filepath.Join(root, "calls"), FaultCalls: calls, Scenario: tc.scenario, ScenarioCalls: tc.scenarioCalls,
				PID: pid, Thread: thread, FD: fd, Kind: kind, Name: "/proc/" + rel + "/" + failure}
			data, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(root, "synthetic-policy.json")
			if err := os.WriteFile(config, data, 0600); err != nil {
				t.Fatal(err)
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			quoted := "'" + strings.ReplaceAll(exe, "'", "'\\''") + "'"
			if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte("#!/bin/sh\nexec "+quoted+" -test.run=^TestSyntheticProcessProofLsofHelper$ -- \"$@\"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
			t.Setenv("HATAORI_SYNTHETIC_PROCESS_PROOF", config)
			c := &checker{ctx: context.Background(), root: root, top: top, procRoot: proc}
			switch tc.metadata {
			case "no root":
				c.root = ""
				t.Chdir(root) // A relative "workspaces" here would pass the mode check.
			case "outside boundary":
				c.root = filepath.Join(root, "unrelated")
			}
			if tc.ignore {
				c.r.UnreadableIgnore = []string{command}
			}
			err = c.processes()
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				wantRefusal(t, err, tc.want, "")
				if tc.want == UnknownUse && (tc.name == "own user" || tc.name == "own thread" || tc.name == "exited thread own leader" || tc.name == "thread stat gone own leader") {
					if !strings.Contains(err.Error(), pid) || !strings.Contains(err.Error(), command) {
						t.Fatalf("refusal lacks PID/command: %v", err)
					}
				}
			}
			if tc.wantCalls != 0 {
				b, err := os.ReadFile(cfg.Calls)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Count(string(b), "\n"); got != tc.wantCalls {
					t.Fatalf("lsof calls %d, want %d", got, tc.wantCalls)
				}
			}
		})
	}
}

// A descriptor that lsof finds closed in each of the three attempts is read
// again from a fake procfs on the last. lsof finds it closed when readlink
// finds nothing, or when readlink finds a target and the stat after it finds
// nothing. Every lsof record is synthetic; the stat forms name a file of the
// workspace, so that only reading again decides.
func TestClosedDescriptorReadAgain(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	forms := []struct {
		form string
		name func(top, rel, fd string) string
	}{
		{"readlink", func(top, rel, fd string) string {
			return "/proc/" + rel + "/fd/" + fd + " (readlink: No such file or directory)"
		}},
		{"stat", func(top, rel, fd string) string {
			return filepath.Join(top, "file") + " (stat: No such file or directory)"
		}},
		{"lstat and stat", func(top, rel, fd string) string {
			return filepath.Join(top, "file") + " lstat: No such file or directory) (stat: No such file or directory)"
		}},
	}
	for _, form := range forms {
		for _, tc := range []struct {
			name   string
			thread bool
			fd     string // "{call}" makes a different descriptor in each call
			// entry is what the fake procfs has for the descriptor of the last
			// before-call, "" for nothing: "inside", "deleted", "outside",
			// "alias", "unreadable", "leader inside" (the thread is gone).
			entry string
			want  Reason
		}{
			{name: "process different each attempt", fd: "4{call}"},
			{name: "thread different each attempt", thread: true, fd: "4{call}"},
			{name: "process closed", fd: "7"},
			{name: "thread closed", thread: true, fd: "7"},
			{name: "process inside", fd: "7", entry: "inside", want: InUse},
			{name: "thread inside", thread: true, fd: "7", entry: "inside", want: InUse},
			{name: "process deleted inside", fd: "7", entry: "deleted", want: InUse},
			{name: "process outside", fd: "7", entry: "outside"},
			{name: "thread outside", thread: true, fd: "7", entry: "outside"},
			{name: "process inside by identity", fd: "7", entry: "alias", want: InUse},
			{name: "process unreadable", fd: "7", entry: "unreadable", want: UnknownUse},
			{name: "thread unreadable", thread: true, fd: "7", entry: "unreadable", want: UnknownUse},
			{name: "exited thread leader inside", thread: true, fd: "7", entry: "leader inside", want: InUse},
		} {
			t.Run(form.form+"/"+tc.name, func(t *testing.T) {
				tmp := t.TempDir()
				top := filepath.Join(tmp, "workspace")
				bin := filepath.Join(tmp, "bin")
				proc := filepath.Join(tmp, "proc")
				for _, d := range []string{top, bin, proc} {
					if err := os.Mkdir(d, 0700); err != nil {
						t.Fatal(err)
					}
				}
				for _, f := range []string{filepath.Join(top, "file"), filepath.Join(tmp, "outside")} {
					if err := os.WriteFile(f, nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
				pid, rel, thread := "12345", "12345", ""
				if tc.thread {
					thread, rel = "23456", "12345/task/23456"
				}
				if tc.entry != "" {
					dir := filepath.Join(proc, rel, "fd")
					if tc.entry == "leader inside" {
						dir = filepath.Join(proc, pid, "fd")
					}
					if err := os.MkdirAll(dir, 0700); err != nil {
						t.Fatal(err)
					}
					fd := filepath.Join(dir, tc.fd)
					switch tc.entry {
					case "inside", "leader inside":
						err = os.Symlink(filepath.Join(top, "file"), fd)
					case "deleted":
						err = os.Symlink(filepath.Join(top, "gone")+" (deleted)", fd)
					case "outside":
						err = os.Symlink(filepath.Join(tmp, "outside"), fd)
					case "alias":
						alias := filepath.Join(tmp, "alias")
						if err = os.Symlink(filepath.Join(top, "file"), alias); err == nil {
							err = os.Symlink(alias, fd)
						}
					case "unreadable":
						err = os.WriteFile(fd, nil, 0600) // readlink: invalid argument
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				cfg := syntheticProcessProof{Top: top, Calls: filepath.Join(tmp, "calls"), FaultCalls: "1,2,3,4,5,6",
					PID: pid, Thread: thread, FD: tc.fd, Kind: "unknown", Name: form.name(top, rel, tc.fd)}
				data, err := json.Marshal(cfg)
				if err != nil {
					t.Fatal(err)
				}
				config := filepath.Join(tmp, "synthetic-policy.json")
				if err := os.WriteFile(config, data, 0600); err != nil {
					t.Fatal(err)
				}
				quoted := "'" + strings.ReplaceAll(exe, "'", "'\\''") + "'"
				if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte("#!/bin/sh\nexec "+quoted+" -test.run=^TestSyntheticProcessProofLsofHelper$ -- \"$@\"\n"), 0700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))
				t.Setenv("HATAORI_SYNTHETIC_PROCESS_PROOF", config)
				err = (&checker{ctx: context.Background(), top: top, procRoot: proc}).processes()
				if tc.want == "" {
					if err != nil {
						t.Fatal(err)
					}
				} else {
					wantRefusal(t, err, tc.want, "")
					if !strings.Contains(err.Error(), "read again") {
						t.Fatalf("refusal does not come from reading again: %v", err)
					}
				}
				b, err := os.ReadFile(cfg.Calls)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Count(string(b), "\n"); got != 6 {
					t.Fatalf("lsof calls %d, want 6", got)
				}
			})
		}
	}
}

// A real process that exits after its procfs entry is pinned: reading its
// stat through the pinned entry fails in a way procExited recognizes.
func TestProcExitedAfterPin(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	dir, err := os.OpenRoot(filepath.Join("/proc", strconv.Itoa(cmd.Process.Pid)))
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatal(err)
	}
	defer dir.Close()
	if _, err := fs.ReadFile(dir.FS(), "stat"); err != nil {
		t.Fatalf("live process: %v", err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	_, err = fs.ReadFile(dir.FS(), "stat")
	if err == nil || !procExited(err) {
		t.Fatalf("exited process: %v, want ESRCH or ENOENT", err)
	}
}

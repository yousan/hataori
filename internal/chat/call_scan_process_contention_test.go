package chat

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

// These tests run commitCallScan in separate processes that share one
// disposable store. Each child reads the same old revision, then waits on its
// stdin, so both scans of one channel are taken before either commits. The
// parent drives every step through pipes and checks the store after reopening.

const (
	contendScanRootEnv    = "HATAORI_TEST_CALL_SCAN_CONTEND_ROOT"
	contendScanModeEnv    = "HATAORI_TEST_CALL_SCAN_CONTEND_MODE"
	contendScanChannelEnv = "HATAORI_TEST_CALL_SCAN_CONTEND_CHANNEL"
	contendScanCursorEnv  = "HATAORI_TEST_CALL_SCAN_CONTEND_CURSOR"

	// Child stdout lines that start with this prefix are protocol; the rest
	// is test output kept for diagnostics.
	contendScanPrefix = "call-scan-contend: "
	contendScanClient = "client"
	contendScanServed = "served"
	contendScanOther  = "other"

	contendScanDeadline = 60 * time.Second
	// How long the parent holds one child inside its transaction, so that a
	// second writer entering its own transaction meanwhile would be seen.
	contendScanHold = 100 * time.Millisecond
)

type contendScanCommitFunc func(context.Context, *store.Store, callScanCommitOptions, callScanResult,
	func(context.Context, *store.Tx, callTraversalDelta) error) error

// The controls compile against the same callback contract. "split" commits the
// work and the checkpoint in two transactions; "unguarded" keeps one
// transaction but advances without comparing the revision. Each must fail the
// behavioral assertions below.
var contendScanCommits = map[string]contendScanCommitFunc{
	"real": commitCallScan,
	"split": func(ctx context.Context, s *store.Store, o callScanCommitOptions, scan callScanResult,
		apply func(context.Context, *store.Tx, callTraversalDelta) error) error {
		if err := s.Update(ctx, func(tx *store.Tx) error { return apply(ctx, tx, scan.References) }); err != nil {
			return err
		}
		return s.Update(ctx, func(tx *store.Tx) error {
			return tx.AdvanceCallScan(ctx, o.Client, o.Channel, o.Revision, o.NextCursor)
		})
	},
	"unguarded": func(ctx context.Context, s *store.Store, o callScanCommitOptions, scan callScanResult,
		apply func(context.Context, *store.Tx, callTraversalDelta) error) error {
		return s.Update(ctx, func(tx *store.Tx) error {
			if err := apply(ctx, tx, scan.References); err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, `UPDATE chat_call_scans SET cursor = ?, revision = revision + 1 WHERE client = ? AND channel = ?`,
				o.NextCursor, o.Client, o.Channel)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return fmt.Errorf("unguarded advance: %d rows, %v", n, err)
			}
			return nil
		})
	},
}

// contendScanFor is a completed scan of one channel. Its references are
// normalized facts, not service bytes.
func contendScanFor(channel string) callScanResult {
	conv := surface.Conversation{Channel: channel, Thread: "thread"}
	return callScanResult{
		Status: callTraversalStatus{Exhausted: true, Reason: "exhausted"},
		References: callTraversalDelta{
			Candidates: []surface.Conversation{conv},
			Messages:   []surface.MessageRef{{Conv: conv, ID: "message"}},
		},
	}
}

// contendScanWitness is the inbox key of one writer's authorized work.
func contendScanWitness(cursor string) string { return "contend-witness/" + cursor }

// TestCallScanProcessContentionChildHelper is the child half; it does nothing
// unless TestCallScanProcessContention starts it. It talks only to its parent
// through stdin and stdout, and its callback writes only to the store.
func TestCallScanProcessContentionChildHelper(t *testing.T) {
	root := os.Getenv(contendScanRootEnv)
	if root == "" {
		t.Skip("child half of TestCallScanProcessContention")
	}
	mode, channel, cursor := os.Getenv(contendScanModeEnv), os.Getenv(contendScanChannelEnv), os.Getenv(contendScanCursorEnv)
	commit := contendScanCommits[mode]
	if commit == nil || channel == "" || cursor == "" {
		t.Fatalf("unknown commit %q, channel %q or cursor %q", mode, channel, cursor)
	}
	in := bufio.NewScanner(os.Stdin)
	send := func(format string, args ...any) { fmt.Printf(contendScanPrefix+format+"\n", args...) }
	await := func(want string) error {
		if !in.Scan() {
			return fmt.Errorf("parent closed before %q: %v", want, in.Err())
		}
		if got := in.Text(); got != want {
			return fmt.Errorf("parent sent %q, want %q", got, want)
		}
		return nil
	}

	ctx := context.Background()
	s, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	old, err := s.CallScan(ctx, contendScanClient, channel)
	if err != nil {
		t.Fatal(err)
	}
	send("ready %d", old.Revision)
	if err := await("go"); err != nil {
		t.Fatal(err)
	}
	key := contendScanWitness(cursor)
	options := callScanCommitOptions{Client: contendScanClient, Channel: channel, Revision: old.Revision, NextCursor: cursor}
	err = commit(ctx, s, options, contendScanFor(channel), func(ctx context.Context, tx *store.Tx, refs callTraversalDelta) error {
		accepted, err := tx.Accept(ctx, key, []byte(cursor))
		if err != nil || !accepted {
			return fmt.Errorf("accept: %v, %w", accepted, err)
		}
		// The witness is visible inside this transaction before the parent
		// lets it go on.
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM inbox WHERE key = ?`, key).Scan(&n); err != nil || n != 1 {
			return fmt.Errorf("witness not written in transaction: %d, %w", n, err)
		}
		send("applied")
		return await("commit")
	})
	switch {
	case err == nil:
		send("result ok")
	case errors.Is(err, store.ErrCallScanStale):
		send("result stale")
	default:
		t.Fatal(err)
	}
}

type contendScanChild struct {
	cursor, channel string
	cmd             *exec.Cmd
	stdin           io.WriteCloser
	output          *strings.Builder // non-protocol output, for diagnostics
	mu              sync.Mutex
	revision        int64 // read before the scan
	result          string
}

type contendScanMessage struct {
	child *contendScanChild
	line  string // "" once its stdout has closed
}

func (c *contendScanChild) tell(t *testing.T, line string) {
	t.Helper()
	if _, err := io.WriteString(c.stdin, line+"\n"); err != nil {
		t.Fatalf("tell %s %q: %v", c.cursor, line, err)
	}
}

func (c *contendScanChild) out() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.output.String()
}

func startContendScanChild(t *testing.T, ctx context.Context, root, mode, channel, cursor string, messages chan<- contendScanMessage) *contendScanChild {
	t.Helper()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCallScanProcessContentionChildHelper$",
		"-test.count=1", fmt.Sprintf("-test.timeout=%s", contendScanDeadline))
	cmd.Env = append(os.Environ(), contendScanRootEnv+"="+root, contendScanModeEnv+"="+mode,
		contendScanChannelEnv+"="+channel, contendScanCursorEnv+"="+cursor)
	c := &contendScanChild{cursor: cursor, channel: channel, cmd: cmd, output: &strings.Builder{}}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = contendScanWriter(func(p []byte) (int, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.output.Write(p)
	})
	c.stdin = stdin
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		lines := bufio.NewScanner(stdout)
		for lines.Scan() {
			line := lines.Text()
			if rest, ok := strings.CutPrefix(line, contendScanPrefix); ok {
				messages <- contendScanMessage{c, rest}
				continue
			}
			c.mu.Lock()
			c.output.WriteString(line + "\n")
			c.mu.Unlock()
		}
		messages <- contendScanMessage{c, ""}
	}()
	return c
}

type contendScanWriter func([]byte) (int, error)

func (f contendScanWriter) Write(p []byte) (int, error) { return f(p) }

// runContendScan runs two writers of the served channel and one of another
// channel to completion, and returns the results the children reported.
// Every child is joined, or killed and joined, before it returns.
func runContendScan(t *testing.T, root, mode string) []*contendScanChild {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), contendScanDeadline)
	defer cancel()
	messages := make(chan contendScanMessage, 16)
	var children []*contendScanChild
	for _, spec := range [][2]string{{contendScanServed, "alpha"}, {contendScanServed, "beta"}, {contendScanOther, "neighbour"}} {
		children = append(children, startContendScanChild(t, ctx, root, mode, spec[0], spec[1], messages))
	}
	joined := false
	join := func() {
		if joined {
			return
		}
		joined = true
		done := make(chan struct{})
		go func() {
			for _, c := range children {
				c.stdin.Close()
				c.cmd.Wait()
			}
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(contendScanDeadline):
			for _, c := range children {
				c.cmd.Process.Kill()
			}
			<-done
			t.Error("children were not joined within the deadline")
		}
	}
	// A failure below kills the children through ctx and still joins them.
	defer func() { cancel(); join() }()

	next := func() contendScanMessage {
		t.Helper()
		select {
		case m := <-messages:
			if m.line == "" {
				t.Fatalf("child %s ended early:\n%s", m.child.cursor, m.child.out())
			}
			return m
		case <-ctx.Done():
			t.Fatalf("children did not finish within %s", contendScanDeadline)
		}
		return contendScanMessage{}
	}

	// Every child reads its old revision before any child commits.
	for ready := 0; ready < len(children); ready++ {
		m := next()
		rev, ok := strings.CutPrefix(m.line, "ready ")
		if !ok {
			t.Fatalf("child %s sent %q before it was ready", m.child.cursor, m.line)
		}
		n, err := strconv.ParseInt(rev, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		m.child.revision = n
	}
	for _, c := range children {
		if c.revision != 1 {
			t.Fatalf("child %s read revision %d; want the seeded revision 1", c.cursor, c.revision)
		}
	}
	for _, c := range children {
		c.tell(t, "go")
	}

	// One child at a time is held inside its transaction. A second child
	// reporting work while one is held would mean the two overlapped.
	var held *contendScanChild
	var hold <-chan time.Time
	for results := 0; results < len(children); {
		var m contendScanMessage
		select {
		case <-hold:
			held.tell(t, "commit")
			held, hold = nil, nil
			continue
		case m = <-messages:
			if m.line == "" && m.child.result != "" {
				continue // a child that reported its result has ended
			}
			if m.line == "" {
				t.Fatalf("child %s ended early:\n%s", m.child.cursor, m.child.out())
			}
		case <-ctx.Done():
			t.Fatalf("children did not finish within %s", contendScanDeadline)
		}
		switch {
		case m.line == "applied":
			if held != nil {
				t.Fatalf("child %s entered its transaction while %s held one", m.child.cursor, held.cursor)
			}
			held, hold = m.child, time.After(contendScanHold)
		case strings.HasPrefix(m.line, "result "):
			m.child.result = strings.TrimPrefix(m.line, "result ")
			results++
		default:
			t.Fatalf("child %s sent %q", m.child.cursor, m.line)
		}
	}
	join()
	for _, c := range children {
		if !c.cmd.ProcessState.Success() {
			t.Fatalf("child %s: %v\n%s", c.cursor, c.cmd.ProcessState, c.out())
		}
	}
	return children
}

func seedContendScan(t *testing.T, root string) {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, channel := range []string{contendScanServed, contendScanOther} {
		err := s.Update(ctx, func(tx *store.Tx) error {
			return tx.AdvanceCallScan(ctx, contendScanClient, channel, 0, "old-"+channel)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// contendScanViolations lists every behavioral assertion the reopened store
// and the children's results break. The replay uses the commit under test.
func contendScanViolations(t *testing.T, s *store.Store, commit contendScanCommitFunc, children []*contendScanChild) []string {
	t.Helper()
	ctx := context.Background()
	var bad []string
	var winner, loser *contendScanChild
	for _, c := range children {
		if c.channel != contendScanServed {
			continue
		}
		switch c.result {
		case "ok":
			if winner != nil {
				bad = append(bad, fmt.Sprintf("both %s and %s committed revision %d", winner.cursor, c.cursor, c.revision))
			}
			winner = c
		case "stale":
			loser = c
		}
	}
	if winner == nil || loser == nil {
		bad = append(bad, fmt.Sprintf("served writers: want one ok and one stale, got %q and %q", children[0].result, children[1].result))
	}
	neighbour := children[2]
	if neighbour.result != "ok" {
		bad = append(bad, fmt.Sprintf("other channel writer: %q", neighbour.result))
	}

	inbox := func() map[string]string {
		rows, err := s.DB.QueryContext(ctx, `SELECT key, data FROM inbox`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string]string{}
		for rows.Next() {
			var key string
			var data []byte
			if err := rows.Scan(&key, &data); err != nil {
				t.Fatal(err)
			}
			got[key] = string(data)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return got
	}
	checkpoint := func(channel string) store.CallScanCheckpoint {
		p, err := s.CallScan(ctx, contendScanClient, channel)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	check := func(stage string) {
		want := map[string]string{contendScanWitness(neighbour.cursor): neighbour.cursor}
		if winner != nil {
			want[contendScanWitness(winner.cursor)] = winner.cursor
			if got, w := checkpoint(contendScanServed), (store.CallScanCheckpoint{Cursor: winner.cursor, Revision: 2}); got != w {
				bad = append(bad, fmt.Sprintf("%s: served checkpoint %+v; want %+v", stage, got, w))
			}
		}
		if got, w := checkpoint(contendScanOther), (store.CallScanCheckpoint{Cursor: neighbour.cursor, Revision: 2}); got != w {
			bad = append(bad, fmt.Sprintf("%s: other checkpoint %+v; want %+v", stage, got, w))
		}
		if got := inbox(); !reflect.DeepEqual(got, want) {
			bad = append(bad, fmt.Sprintf("%s: committed witnesses %v; want %v", stage, got, want))
		}
	}
	check("after contention")

	// The loser's stale revision cannot be replayed into a second advance.
	if loser != nil {
		replayed := false
		err := commit(ctx, s, callScanCommitOptions{Client: contendScanClient, Channel: contendScanServed, Revision: loser.revision, NextCursor: loser.cursor},
			contendScanFor(contendScanServed), func(ctx context.Context, tx *store.Tx, _ callTraversalDelta) error {
				replayed = true
				_, err := tx.Accept(ctx, contendScanWitness(loser.cursor), []byte(loser.cursor))
				return err
			})
		if !errors.Is(err, store.ErrCallScanStale) || !replayed {
			bad = append(bad, fmt.Sprintf("replay of %s's revision %d: err=%v callback=%v", loser.cursor, loser.revision, err, replayed))
		}
		check("after replay")
	}
	return bad
}

// Two processes that scanned the same old revision of one channel race to
// commit it: exactly one work/checkpoint pair commits, the loser leaves
// nothing, and a writer of another channel is unaffected.
func TestCallScanProcessContention(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		control bool // the behavioral assertions must fail
	}{
		{"real", false},
		{"split", true},
		{"unguarded", true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
				t.Fatal(err)
			}
			seedContendScan(t, root)
			children := runContendScan(t, root, tc.mode)

			s, err := store.Open(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
			}()
			bad := contendScanViolations(t, s, contendScanCommits[tc.mode], children)
			if tc.control {
				if len(bad) == 0 {
					t.Fatalf("control %s passed the contention assertions", tc.mode)
				}
				t.Logf("control fails as required:\n%s", strings.Join(bad, "\n"))
				return
			}
			if len(bad) != 0 {
				t.Fatalf("contention assertions:\n%s", strings.Join(bad, "\n"))
			}
		})
	}
}

package wire

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

func TestWorkerAttachmentRefusesOldDaemonBeforeSending(t *testing.T) {
	var sent atomic.Bool
	path := fakeDaemon(t, "3.42", func(message) []string { sent.Store(true); return nil })
	c, err := dialPath(path, "3.0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := c.AttachWorker(ctx, 1); err == nil || !strings.Contains(err.Error(), "3.44") {
		t.Fatalf("compatibility refusal: %v", err)
	}
	if sent.Load() {
		t.Fatal("sent a remote attachment to an incompatible daemon")
	}
}

func TestExplicitMachineRefusesOldDaemonBeforeSending(t *testing.T) {
	var sent atomic.Bool
	path := fakeDaemon(t, "3.45", func(message) []string { sent.Store(true); return nil })
	c, err := dialPath(path, "3.0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := c.Start(ctx, control.StartRequest{Machine: "build", Scope: "scope", Key: "key"}); err == nil || !strings.Contains(err.Error(), "3.46") {
		t.Fatal(err)
	}
	if sent.Load() {
		t.Fatal("explicit placement was sent to a daemon that would ignore it")
	}
}

// Major versions must be equal; minor versions may differ.
func TestVersions(t *testing.T) {
	root := t.TempDir()
	_, owner := newCore(t, root)
	srv := serve(t, root, owner)
	var major, minor int
	if n, err := fmt.Sscanf(Version, "%d.%d", &major, &minor); err != nil || n != 2 {
		t.Fatalf("protocol version is not major.minor: %q", Version)
	}
	c, err := dialPath(srv.Path(), fmt.Sprintf("%d.%d", major, minor+10))
	if err != nil {
		t.Fatalf("a newer minor version is refused: %v", err)
	}
	if _, err := c.Threads(context.Background(), control.Filter{}); err != nil {
		t.Fatalf("a call with a newer minor version: %v", err)
	}
	c.Close()
	for _, v := range []string{fmt.Sprintf("%d.0", major+1), fmt.Sprintf("%d.48", major-1), "3.48", "2.0", "1.13"} {
		if strings.HasPrefix(v, fmt.Sprintf("%d.", major)) {
			continue
		}
		_, err := dialPath(srv.Path(), v)
		if err == nil || !strings.Contains(err.Error(), "client speaks "+v) || !strings.Contains(err.Error(), "daemon speaks "+Version) {
			t.Errorf("client %s: %v", v, err)
		}
	}
	// And the client refuses a daemon of another major version.
	path := fakeDaemon(t, "2.3", nil)
	if _, err := dialPath(path, Version); err == nil || !strings.Contains(err.Error(), "2.3") || !strings.Contains(err.Error(), Version) {
		t.Errorf("daemon 2.3: %v", err)
	}
}

// fakeDaemon listens on a socket of its own, says hello with version, and
// answers each line with the function's lines (none when nil).
func fakeDaemon(t *testing.T, version string, answer func(req message) []string) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "hw") // Keep Unix socket addresses short on macOS.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				r.ReadBytes('\n')
				b, _ := json.Marshal(hello{Version: version})
				c.Write(append(b, '\n'))
				for {
					l, err := r.ReadBytes('\n')
					if err != nil {
						return
					}
					var m message
					json.Unmarshal(l, &m)
					if answer != nil {
						for _, a := range answer(m) {
							c.Write([]byte(a + "\n"))
						}
					}
				}
			}()
		}
	}()
	return path
}

// A field or an event kind the client does not know is ignored.
func TestUnknownFieldsAndKinds(t *testing.T) {
	path := fakeDaemon(t, Version, func(m message) []string {
		switch m.Op {
		case "Threads":
			return []string{`{"id":1,"result":[{"id":1,"scope":"s","links":[{"client":"c","channel":"s","thread":"k","shard":7}],"state":"idle","colour":"red"}],"later":{"x":1}}`}
		case "Events":
			return []string{
				`{"id":1}`,
				`{"id":1,"event":{"pos":1,"thread":1,"scope":"s","time":"2026-01-02T03:04:05Z","kind":"from_the_future","data":{"x":[1]},"extra":true}}`,
				`{"id":1,"event":{"pos":2,"thread":1,"scope":"s","time":"2026-01-02T03:04:05Z","kind":"usage","data":{"session":1}}}`,
			}
		}
		return nil
	})
	c, err := dialPath(path, Version)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ts, err := c.Threads(context.Background(), control.Filter{})
	if err != nil || len(ts) != 1 || ts[0].ID != 1 || ts[0].Links[0].Thread != "k" || ts[0].State != control.Idle {
		t.Fatalf("threads: %+v, %v", ts, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	evs, err := c.Events(ctx, control.Filter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for len(kinds) < 1 {
		select {
		case e := <-evs:
			kinds = append(kinds, string(e.Kind))
		case <-time.After(5 * time.Second):
			t.Fatalf("events: %v", kinds)
		}
	}
	if kinds[0] != "usage" { // the unknown kind before it is skipped
		t.Fatalf("events: %v", kinds)
	}
}

// The daemon sends a connected client a request and waits for its answer.
func TestDaemonAsksTheClient(t *testing.T) {
	root := t.TempDir()
	_, owner := newCore(t, root)
	srv := serve(t, root, owner)
	c, err := Dial(root)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var peers []*Peer
	for deadline := time.Now().Add(5 * time.Second); len(peers) == 0; time.Sleep(5 * time.Millisecond) {
		if peers = srv.Peers(); time.Now().After(deadline) {
			t.Fatal("no peer")
		}
	}
	ctx := context.Background()
	if err := peers[0].Request(ctx, "NewThread", map[string]string{"scope": "s"}, nil); !errors.Is(err, ErrNotSupported) {
		t.Fatalf("a client without a handler: %v", err)
	}
	c.SetHandler(func(ctx context.Context, op string, args json.RawMessage) (any, error) {
		if op != "NewThread" {
			return nil, ErrNotSupported
		}
		// The handler may call the daemon on the same connection.
		if _, err := c.Threads(ctx, control.Filter{}); err != nil {
			return nil, err
		}
		return map[string]string{"key": "t-new"}, nil
	})
	var got struct{ Key string }
	if err := peers[0].Request(ctx, "NewThread", map[string]string{"scope": "s"}, &got); err != nil || got.Key != "t-new" {
		t.Fatalf("answer %+v, %v", got, err)
	}
	if err := peers[0].Request(ctx, "Unheard", nil, nil); !errors.Is(err, ErrNotSupported) {
		t.Fatalf("an operation the client does not know: %v", err)
	}
	// And the other way: an operation the daemon does not know.
	if err := c.call(ctx, "Unheard", nil, nil); !errors.Is(err, ErrNotSupported) {
		t.Fatalf("an operation the daemon does not know: %v", err)
	}
}

// A sign-in link for one listener is asked for only of a daemon that knows
// listeners (3.2): an older one would ignore the field and answer with its
// one listener's link, whichever that is. Without a way, any 3.x daemon is
// asked.
func TestWayNeeds32(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	answer := func(m message) []string {
		mu.Lock()
		asked = append(asked, string(m.Args))
		mu.Unlock()
		return []string{fmt.Sprintf(`{"id":%d,"result":"http://127.0.0.1:7466/signin?t=x"}`, m.ID)}
	}
	old, err := dialPath(fakeDaemon(t, "3.0", answer), "3.0")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	ctx := context.Background()
	for _, way := range []control.Way{control.WayWeb, control.WayLocal} {
		if link, err := old.SignInLink(ctx, way); err == nil || !strings.Contains(err.Error(), "3.0") || !strings.Contains(err.Error(), "3.2") {
			t.Fatalf("%s from a 3.0 daemon: %q, %v", way, link, err)
		}
	}
	if link, err := old.SignInLink(ctx, ""); err != nil || link == "" {
		t.Fatalf("the default from a 3.0 daemon: %q, %v", link, err)
	}
	current, err := dialPath(fakeDaemon(t, "3.2", answer), "3.0")
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	if _, err := current.SignInLink(ctx, control.WayWeb); err != nil {
		t.Fatalf("web from a 3.2 daemon: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{`{}`, `{"way":"web"}`}; !reflect.DeepEqual(asked, want) {
		t.Fatalf("asked %q, want %q", asked, want)
	}
}

// A research start is asked for only of a daemon that knows it (3.34): an
// older one would ignore the field and start the thread with its
// repository's settings. Any other start is asked of it.
func TestResearchNeeds334(t *testing.T) {
	answer := func(m message) []string { return []string{fmt.Sprintf(`{"id":%d,"result":7}`, m.ID)} }
	for _, tc := range []struct {
		daemon   string
		research bool
		ok       bool
	}{{"3.33", true, false}, {"3.33", false, true}, {"3.34", true, true}} {
		c, err := dialPath(fakeDaemon(t, tc.daemon, answer), "3.0")
		if err != nil {
			t.Fatal(err)
		}
		id, err := c.Start(context.Background(), control.StartRequest{Key: "k", Scope: "s", Research: tc.research})
		c.Close()
		if (err == nil && id == 7) != tc.ok {
			t.Errorf("%+v: %d, %v", tc, id, err)
		}
	}
}

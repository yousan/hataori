//go:build linux

package adminmetrics

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// This is the ONLY test that invokes the real Linux collector. The authorized
// route is the existing ubuntu-latest full-suite job, which preserves CI=true
// through sudo/unshare. Sudo command/UID must also match this route.
// Local commands must unset CI; never set it to bypass
// this guard. Linux build tags exclude Mac even when its job sets CI=true.
func TestBuiltinLinuxInstanceCadenceCI(t *testing.T) {
	if !acceptanceRoute(os.Getenv("CI"), os.Getenv("SUDO_COMMAND"), os.Getenv("SUDO_UID"), os.Getuid()) {
		t.Skip("real collector acceptance requires the authorized ephemeral Linux CI job")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 330*time.Second)
	defer cancel()
	dir := t.TempDir()
	executable := filepath.Join(dir, "admin-metrics")
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", executable, "./cmd/admin-metrics")
	build.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOVCS=*:off", "GOFLAGS=-mod=readonly", "GOTOOLCHAIN=local")
	build.Stdout, build.Stderr = io.Discard, io.Discard
	if build.Run() != nil {
		t.Fatal("acceptance plugin build failed")
	}
	state := filepath.Join(dir, "state")
	if os.Mkdir(state, 0700) != nil {
		t.Fatal("acceptance state creation failed")
	}
	settings := filepath.Join(dir, "settings.json")
	config, _ := json.Marshal(Settings{Source: "builtin", Interval: 60, Retention: MaxRange, DataDirectory: state})
	if os.WriteFile(settings, config, 0600) != nil {
		t.Fatal("acceptance settings creation failed")
	}
	var random [32]byte
	if _, e := rand.Read(random[:]); e != nil {
		t.Fatal("synthetic connection token creation failed")
	}
	token := hex.EncodeToString(random[:])
	socket := filepath.Join(dir, "control.sock")
	listener, e := net.Listen("unix", socket)
	if e != nil {
		t.Fatal("isolated control fixture creation failed")
	}
	defer listener.Close()
	// The fake chat holds two static running states and one completed state.
	// No chat service, coding CLI, real daemon or provider is contacted.
	chat := acceptanceChat{}
	chat.submit(&acceptanceAgent{running: true})
	chat.submit(&acceptanceAgent{running: true})
	chat.submit(&acceptanceAgent{running: false})
	observations := make(chan time.Time, 8)
	peerDone := make(chan error, 1)
	peerExited := make(chan struct{})
	go func() {
		defer close(peerExited)
		conn, err := listener.Accept()
		if err != nil {
			peerDone <- errors.New("fixture accept failed")
			return
		}
		defer conn.Close()
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
		peerDone <- acceptancePeer(conn, token, &chat, observations)
	}()
	defer func() { cancel(); listener.Close(); <-peerExited }()
	process := exec.CommandContext(ctx, executable)
	// Do not inherit any real connection, credential, agent or provider settings.
	process.Env = []string{"HATAORI_SOCKET=" + socket, "HATAORI_TOKEN=" + token,
		"HATAORI_PLUGIN_SETTINGS=" + settings, "HATAORI_PLUGIN_STATE=" + state}
	process.Stdout, process.Stderr = io.Discard, io.Discard
	if process.Start() != nil {
		t.Fatal("acceptance plugin start failed")
	}
	processDone := make(chan error, 1)
	processExited := make(chan struct{})
	go func() { processDone <- process.Wait(); close(processExited) }()
	defer func() { cancel(); <-processDone }()
	var previousRequest, previousStored time.Time
	var previousAt int64
	for n := 0; n < 4; n++ {
		var requestAt time.Time
		select {
		case requestAt = <-observations:
		case <-peerDone:
			t.Fatal("authenticated synthetic control peer failed")
		case <-processExited:
			t.Fatal("acceptance plugin exited before completing observations")
		case <-ctx.Done():
			t.Fatal("four consecutive real observations did not arrive within the time bound")
		}
		at := requestAt.Unix() / 60 * 60
		if n > 0 && (at-previousAt != 60 || !acceptanceCadence(requestAt.Sub(previousRequest))) {
			t.Fatal("real collection cadence is outside 60 seconds plus or minus 5 seconds")
		}
		row, storedAt := acceptanceStored(t, ctx, state, at)
		if storedAt.Sub(time.Unix(at, 0)) < 0 || storedAt.Sub(time.Unix(at, 0)) > 5*time.Second {
			t.Fatal("real observation was not stored within 5 seconds of its boundary")
		}
		if n > 0 && !acceptanceCadence(storedAt.Sub(previousStored)) {
			t.Fatal("real persistence cadence is outside 60 seconds plus or minus 5 seconds")
		}
		for i, o := range row.Values {
			if n == 0 && i == 0 {
				if o.Status != Missing || o.Reason != Warmup || o.Value != nil {
					t.Fatal("first real CPU observation must be a warmup gap")
				}
				continue
			}
			if o.Status != OK || o.Value == nil || value(*o.Value).Status != OK {
				t.Fatalf("required real metric %s is unavailable", Metrics[i])
			}
		}
		if n > 0 && *row.Values[0].Value > 100 {
			t.Fatal("real CPU percentage exceeds its valid range")
		}
		if *row.Values[2].Value <= 0 || *row.Values[1].Value > *row.Values[2].Value || *row.Values[3].Value > *row.Values[4].Value {
			t.Fatal("real memory or swap invariants failed")
		}
		if *row.Values[8].Value != 2 {
			t.Fatal("running-thread count differs from the fake chat and agents")
		}
		previousAt, previousRequest, previousStored = at, requestAt, storedAt
	}
	// No measured resource value, absolute timestamp, path, token or host label
	// is printed or uploaded. Passing this assertion set is the cadence evidence;
	// the public 30-minute data artifact remains the separate synthetic fixture.
	t.Log("real Linux acceptance: four observations, three measured cadence intervals, nine metrics; passed")
}

func acceptanceRoute(ci, command, sudoUID string, uid int) bool {
	return ci == "true" && sudoUID == strconv.Itoa(uid) && strings.Contains(command, "unshare --pid --fork --mount-proc")
}

func TestAcceptanceRouteRequiresIsolatedCI(t *testing.T) {
	for _, tc := range []struct {
		ci, command, sudoUID string
		uid                  int
		want                 bool
	}{
		{"true", "unshare --pid --fork --mount-proc setpriv", "1001", 1001, true},
		{"true", "", "", 1001, false},
		{"true", "unshare --pid --fork --mount-proc setpriv", "0", 1001, false},
		{"true", "go test", "1001", 1001, false},
		{"", "unshare --pid --fork --mount-proc setpriv", "1001", 1001, false},
	} {
		if acceptanceRoute(tc.ci, tc.command, tc.sudoUID, tc.uid) != tc.want {
			t.Fatal("incorrect acceptance route decision")
		}
	}
}

func acceptanceCadence(d time.Duration) bool { return d >= 55*time.Second && d <= 65*time.Second }

func acceptanceStored(t *testing.T, ctx context.Context, state string, at int64) (Sample, time.Time) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		// Read only the expected fixed-size record, not the entire history ring.
		f, e := os.Open(filepath.Join(state, "resource-history-v1", "samples.bin"))
		if e == nil {
			buf := make([]byte, recordSize)
			_, e = f.ReadAt(buf, int64(headerSize)+at/60%HistorySlots*recordSize)
			f.Close()
			if e == nil {
				if s, ok := decodeSample(buf); ok && s.At == at {
					return s, time.Now()
				}
			}
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal("acceptance deadline reached while waiting for persistence")
		case <-deadline.C:
			t.Fatal("real observation was not persisted")
		}
	}
}

type acceptanceAgent struct{ running bool }
type acceptanceChat struct{ agents []*acceptanceAgent }

func (c *acceptanceChat) submit(a *acceptanceAgent) { c.agents = append(c.agents, a) }
func (c *acceptanceChat) threads() []control.ThreadInfo {
	var rows []control.ThreadInfo
	for i, a := range c.agents {
		state := control.Idle
		if a.running {
			state = control.Running
		}
		rows = append(rows, control.ThreadInfo{ID: control.ThreadID(i + 1), Scope: "synthetic", State: state})
	}
	return rows
}

func acceptancePeer(conn net.Conn, token string, chat *acceptanceChat, observations chan<- time.Time) error {
	decoder, encoder := json.NewDecoder(conn), json.NewEncoder(conn)
	var hello struct{ Version, Token string }
	if decoder.Decode(&hello) != nil || hello.Version != "4.6" || subtle.ConstantTimeCompare([]byte(hello.Token), []byte(token)) != 1 {
		return errors.New("synthetic authentication refused")
	}
	if encoder.Encode(map[string]string{"version": "4.6"}) != nil || encoder.Encode(envelope{ID: 100, Op: "plugin_started", Args: control.PluginStarted{Plugin: "admin-metrics", Scopes: []string{"synthetic"}, Operations: []string{"Threads"}}}) != nil {
		return errors.New("synthetic lifecycle failed")
	}
	for {
		var request envelope
		if decoder.Decode(&request) != nil {
			return errors.New("synthetic control disconnected")
		}
		if request.ID == 100 && request.Op == "" && request.Error == nil {
			continue
		}
		if request.Op != "Threads" || request.ID == 0 {
			return errors.New("unexpected synthetic operation")
		}
		observed := time.Now() // Monotonic elapsed time retained for cadence checks.
		rows, _ := json.Marshal(chat.threads())
		if encoder.Encode(envelope{ID: request.ID, Result: rows}) != nil {
			return errors.New("synthetic response failed")
		}
		select {
		case observations <- observed:
		default:
			return errors.New("synthetic observation bound exceeded")
		}
	}
}

func TestAcceptancePeerRejectsWrongToken(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	done := make(chan error, 1)
	go func() { done <- acceptancePeer(b, "synthetic-expected", &acceptanceChat{}, make(chan time.Time, 1)) }()
	if json.NewEncoder(a).Encode(map[string]string{"version": "4.6", "token": "synthetic-wrong"}) != nil {
		t.Fatal("synthetic handshake write failed")
	}
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("synthetic peer accepted an incorrect token")
		}
	case <-time.After(time.Second):
		t.Fatal("synthetic authentication did not terminate")
	}
}

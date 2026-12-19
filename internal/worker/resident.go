package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/workerproto"
	"github.com/yousan/hataori/internal/workspace"
)

type Configuration struct {
	Agent             string          `json:"agent"`
	Name              string          `json:"configuration"`
	Settings          json.RawMessage `json:"settings"`
	ConfigDir         string          `json:"config_dir,omitempty"`
	NoProjectSettings bool            `json:"no_project_settings,omitempty"`
}

type Config struct {
	Agents     []Configuration `json:"agents"`
	Workspaces WorkspaceConfig `json:"workspaces,omitempty"`
}

type Options struct {
	// Config, when nil, is read only from this worker's config/worker.json.
	Config      *Config
	HostCommand host.Command
	NewAdapter  func(string, []byte) (agent.Adapter, error)
	Now         func() time.Time
	BootID      func() (string, error)
	Telemetry   func() workerproto.Telemetry
	// checkpoint is only a fault-injection point in isolated tests. Returning
	// an error simulates loss at a crash boundary; recovery must reconcile it.
	checkpoint            func(string) error
	repositoryEnvironment func() []string      // isolated fixture environment; nil uses worker-local environment
	syncUploadedFile      func(*os.File) error // test-only fsync fault injection
	// maker, when set by a test, adjusts every workspace.Maker the resident uses.
	maker func(workspace.Maker) workspace.Maker
}

type runRecord struct {
	Target       workerproto.Target      `json:"target"`
	Identity     string                  `json:"identity"`
	Boot         string                  `json:"boot"`
	State        string                  `json:"state"`
	Agent        workerproto.AgentConfig `json:"agent"`
	Workspace    string                  `json:"workspace,omitempty"`
	Turn         string                  `json:"turn,omitempty"`
	Instructions string                  `json:"instructions,omitempty"`
	Policy       []string                `json:"policy,omitempty"`
	Spec         agent.Spec              `json:"spec,omitempty"`
	Terminal     bool                    `json:"terminal,omitempty"`
}

type ownerMarker struct {
	Version  int                 `json:"version"`
	Binding  workerproto.Binding `json:"binding"`
	Target   workerproto.Target  `json:"target"`
	Identity string              `json:"identity"`
}

type workspaceRecord struct {
	Target     workerproto.Target `json:"target"`
	Handle     string             `json:"handle"`
	Device     uint64             `json:"device"`
	Inode      uint64             `json:"inode"`
	Repository string             `json:"repository,omitempty"`
	State      string             `json:"state,omitempty"`
	Staging    string             `json:"staging,omitempty"`
}

type receiptRecord struct {
	Request workerproto.Message `json:"request"`
	Receipt workerproto.Receipt `json:"receipt"`
	Plan    *workspacePlan      `json:"plan,omitempty"`
}

type journal struct {
	Version    int                        `json:"version"`
	Binding    workerproto.Binding        `json:"binding"`
	Runs       map[string]*runRecord      `json:"runs"`
	Receipts   map[string]*receiptRecord  `json:"receipts"`
	Workspaces map[string]workspaceRecord `json:"workspaces"`
	Trashes    map[string]*trashRecord    `json:"trashes,omitempty"`
	Files      map[string]*fileRecord     `json:"files,omitempty"`
	Sources    map[string]*sourceRecord   `json:"sources,omitempty"`
}

func emptyJournal(binding workerproto.Binding) journal {
	return journal{Version: 1, Binding: binding, Runs: map[string]*runRecord{}, Receipts: map[string]*receiptRecord{}, Workspaces: map[string]workspaceRecord{}}
}

// Resident owns one root. Closing it releases only the resident lock/socket;
// detached hosts, their logs and waiting hooks are deliberately left alive.
type Resident struct {
	mu              sync.Mutex
	root            *os.Root
	dir             string
	lock            *os.File
	binding         workerproto.Binding
	boot            string
	state           journal
	options         Options
	configs         map[workerproto.AgentConfig]Configuration
	adapters        map[workerproto.AgentConfig]agent.Adapter
	ready           bool
	unverified      bool // see usable
	closed          bool
	listener        *net.UnixListener
	socket          string
	socketInfo      os.FileInfo
	connections     map[net.Conn]bool
	workspaceConfig WorkspaceConfig
	idle            *sync.Cond         // signalled when a slow operation ends
	busy            map[string]bool    // targetKey of each run a slow operation holds
	inflight        int                // slow operations running without mu
	stopPass        context.CancelFunc // ends Serve's base retirement pass
}

func Open(path string, expected workerproto.Binding, options Options) (_ *Resident, err error) {
	root, physical, err := openRoot(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			root.Close()
		}
	}()
	var reg registration
	if err = readPrivate(root, registrationFile, 4096, &reg); err != nil {
		return nil, err
	}
	if reg.Version != 1 || reg.Binding != expected || !workerproto.ValidID(expected.Main) || !workerproto.ValidID(expected.Worker) || !rootIdentity(root, reg) {
		return nil, ErrBinding
	}
	for _, dir := range []string{"state/worker", "state/sessions", "config", "workspaces"} {
		if err = privateDir(root, dir); err != nil {
			return nil, err
		}
	}
	lk, err := takeLock(root)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			releaseLock(lk)
		}
	}()
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.BootID == nil {
		options.BootID = bootID
	}
	if options.NewAdapter == nil {
		options.NewAdapter = func(name string, b []byte) (agent.Adapter, error) {
			f, ok := agent.Lookup(name)
			if !ok {
				return nil, errors.New("worker: adapter is not installed in this binary")
			}
			return f(b)
		}
	}
	if options.Telemetry == nil {
		options.Telemetry = func() workerproto.Telemetry { return resourceTelemetry(physical, options.Now()) }
	}
	r := &Resident{root: root, dir: physical, lock: lk, binding: expected, options: options,
		configs: map[workerproto.AgentConfig]Configuration{}, adapters: map[workerproto.AgentConfig]agent.Adapter{}, connections: map[net.Conn]bool{}, busy: map[string]bool{}}
	r.idle = sync.NewCond(&r.mu)
	if r.boot, err = options.BootID(); err != nil || !workerproto.ValidID(r.boot) {
		return nil, errors.New("worker: boot identity unavailable")
	}
	if err = readPrivate(root, journalFile, maxJournal, &r.state); err != nil {
		return nil, err
	}
	if r.state.Version != 1 || r.state.Binding != expected || r.state.Runs == nil || r.state.Receipts == nil || r.state.Workspaces == nil {
		return nil, ErrBinding
	}
	var cfg Config
	if options.Config != nil {
		cfg = *options.Config
	} else if err = readPrivate(root, "config/worker.json", workerproto.MaxFrame, &cfg); err != nil {
		return nil, err
	}
	if r.state.Trashes == nil {
		r.state.Trashes = map[string]*trashRecord{}
	}
	if r.state.Files == nil {
		r.state.Files = map[string]*fileRecord{}
	}
	if err = r.configureWorkspaces(cfg.Workspaces); err != nil {
		return nil, err
	}
	if len(cfg.Agents) > 32 {
		return nil, errors.New("worker: at most 32 agent configurations")
	}
	for _, c := range cfg.Agents {
		key := workerproto.AgentConfig{Agent: c.Agent, Config: c.Name}
		if !workerproto.ValidID(c.Agent) || !workerproto.ValidID(c.Name) || c.ConfigDir != "" && !filepath.IsAbs(c.ConfigDir) {
			return nil, errors.New("worker: invalid local agent configuration")
		}
		if _, ok := r.configs[key]; ok {
			return nil, errors.New("worker: duplicate agent configuration")
		}
		a, e := options.NewAdapter(c.Agent, c.Settings)
		if e != nil {
			return nil, e
		}
		local, ok := a.(agent.WorkerAdapters)
		if !ok {
			return nil, errors.New("worker: adapter cannot isolate its environment")
		}
		r.configs[key], r.adapters[key] = c, local.ForWorker()
	}
	if options.HostCommand.Path == "" {
		return nil, errors.New("worker: no installed host command")
	}
	if err = r.validateJournal(); err != nil {
		return nil, err
	}
	if err = r.recover(); err != nil {
		return nil, err
	}
	return r, nil
}

func targetKey(t workerproto.Target) string {
	b, _ := json.Marshal(t)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func receiptKey(t workerproto.Target, op, key string) string {
	b, _ := json.Marshal([]string{targetKey(t), op, key})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (r *Resident) runDir(t workerproto.Target) string {
	return filepath.Join("state/sessions", targetKey(t))
}
func (r *Resident) hostDir(t workerproto.Target) string { return filepath.Join(r.dir, r.runDir(t)) }

func (r *Resident) validateJournal() error {
	threads := map[uint64]bool{}
	for key, run := range r.state.Runs {
		if run == nil || workerproto.CheckTarget(run.Target, run.Target) != nil || key != targetKey(run.Target) || !workerproto.ValidID(run.Identity) || !workerproto.ValidID(run.Boot) {
			return errors.New("worker: invalid owned-run journal")
		}
		if run.State == "ended" || run.State == "gone" {
			continue
		}
		if threads[run.Target.Thread] {
			return errors.New("worker: thread has conflicting session ownership")
		}
		threads[run.Target.Thread] = true
	}
	for key, rec := range r.state.Receipts {
		if rec == nil || rec.Request.Target == nil || rec.Request.Binding != r.binding || key != receiptKey(*rec.Request.Target, rec.Request.Op, rec.Request.Key) || workerproto.CheckReceipt(rec.Request, rec.Receipt) != nil {
			return errors.New("worker: invalid durable receipt")
		}
	}
	for key, w := range r.state.Workspaces {
		if !workerproto.ValidID(w.Handle) || workerproto.CheckTarget(w.Target, w.Target) != nil || key != targetKey(w.Target)+"-"+w.Handle || w.Inode == 0 {
			return errors.New("worker: invalid owned workspace record")
		}
	}
	for key, s := range r.state.Sources {
		if s == nil || workerproto.CheckTarget(s.Target, s.Target) != nil || r.state.Runs[targetKey(s.Target)] == nil || key != targetKey(s.Target)+"-"+s.Source.Source || !workerproto.ValidID(s.Source.Source) || !workerproto.ValidID(s.Source.Handle) || !workerproto.ValidID(s.Source.Generation) || !filepath.IsAbs(s.Path) || len(s.Path) > 4096 || s.Inode == 0 || s.Size < 0 || s.Size > maxRunHistory {
			return errors.New("worker: invalid retained source journal")
		}
	}
	return nil
}

func (r *Resident) visibleRoot() error {
	visible, err := os.Stat(r.dir)
	pinned, e := r.root.Stat(".")
	if err != nil || e != nil || !os.SameFile(visible, pinned) || private(visible, true) != nil {
		return errors.New("worker: registered root pathname changed")
	}
	return nil
}

func (r *Resident) checkMarker(run *runRecord) error {
	if err := r.visibleRoot(); err != nil {
		return err
	}
	info, err := r.root.Lstat(r.runDir(run.Target))
	if err != nil {
		return err
	}
	if err := private(info, true); err != nil {
		return err
	}
	var marker ownerMarker
	if err := readPrivate(r.root, filepath.Join(r.runDir(run.Target), "owner.json"), 4096, &marker); err != nil {
		return err
	}
	if marker.Version != 1 || marker.Binding != r.binding || marker.Target != run.Target || marker.Identity != run.Identity {
		return ErrBinding
	}
	return nil
}

func (r *Resident) ownedStatus(run *runRecord) (host.Status, bool, error) {
	if err := r.checkMarker(run); err != nil {
		return host.Status{}, false, err
	}
	var spec host.Spec
	if err := readPrivate(r.root, filepath.Join(r.runDir(run.Target), host.SpecFile), workerproto.MaxFrame, &spec); err != nil {
		return host.Status{}, false, err
	}
	if spec.Identity != run.Identity {
		return host.Status{}, false, ErrBinding
	}
	var status host.Status
	if err := readPrivate(r.root, filepath.Join(r.runDir(run.Target), host.StatusFile), workerproto.MaxFrame, &status); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return status, false, nil
		}
		return status, false, err
	}
	if !status.Exited && !status.Stopped && status.Error == "" {
		return status, false, errors.New("worker: incomplete host status")
	}
	return status, true, nil
}

func (r *Resident) save() error { return writeState(r.root, journalFile, r.state, true) }

func (r *Resident) point(name string) error {
	if r.options.checkpoint != nil {
		return r.options.checkpoint(name)
	}
	return nil
}

// owned connects only to our recorded state directory, verifies the identity
// held by the live host, and returns that same connection for any effect.
func (r *Resident) owned(run *runRecord) (*host.Client, error) {
	return r.ownedWithin(context.Background(), run)
}

// ownedWithin is owned bounded by ctx's deadline as well: dialing, the
// identity check and the returned connection all end by it.
func (r *Resident) ownedWithin(ctx context.Context, run *runRecord) (*host.Client, error) {
	if err := r.checkMarker(run); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dial, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	c, err := host.DialIdentity(dial, r.hostDir(run.Target), run.Identity)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	c.Deadline(deadline)
	return c, nil
}

func (r *Resident) recover() error {
	r.ready = true
	for _, run := range r.state.Runs {
		if err := r.checkMarker(run); err != nil {
			run.State = "unknown"
			r.ready = false
			continue
		}
		if run.State == "prepared" {
			continue
		}
		if run.State == "preparing" {
			run.State = "prepared"
			continue
		}
		c, err := r.owned(run)
		if err == nil {
			_, waitingErr := c.Waiting()
			c.Close()
			if waitingErr != nil {
				run.State = "unknown"
				r.ready = false
			} else {
				run.State = "running"
			}
			continue
		}
		if _, ok, e := r.ownedStatus(run); e == nil && ok {
			run.State = "ended"
		} else if run.Boot != r.boot {
			run.State = "gone"
		} else {
			// Same-boot silence cannot prove absence or authorize another start.
			run.State = "unknown"
			r.ready = false
		}
	}
	if err := r.recoverWorkspaces(); err != nil {
		return err
	}
	for _, rec := range r.state.Receipts {
		if rec.Receipt.State != "pending" {
			continue
		}
		switch rec.Request.Op {
		case "bind_workspace":
			var b workerproto.BindWorkspace
			json.Unmarshal(rec.Request.Body, &b)
			_, done := r.state.Workspaces[workspaceKey(*rec.Request.Target, b.Workspace)]
			if !done {
				done = r.transferWorkspace(*rec.Request.Target, b) == nil
			}
			if done {
				rec.Receipt.State = "complete"
				rec.Receipt.Result = &workerproto.Effect{Workspace: b.Workspace}
			} else {
				rec.Receipt.State = "unknown"
				r.ready = false
			}
		case "prepare":
			run := r.state.Runs[targetKey(*rec.Request.Target)]
			if run != nil && run.State == "prepared" {
				rec.Receipt.State = "complete"
				rec.Receipt.Result = &workerproto.Effect{}
			} else {
				rec.Receipt.State = "unknown"
				r.ready = false
			}
		case "start":
			run := r.state.Runs[targetKey(*rec.Request.Target)]
			if run != nil && (run.State == "running" || run.State == "ended") {
				rec.Receipt.State = "complete"
				rec.Receipt.Result = &workerproto.Effect{Host: run.Identity}
			} else {
				rec.Receipt.State = "unknown"
				r.ready = false
			}
		case "end_host":
			run := r.state.Runs[targetKey(*rec.Request.Target)]
			if run != nil && (run.State == "ended" || run.State == "gone") {
				rec.Receipt.State = "complete"
				rec.Receipt.Result = &workerproto.Effect{}
			} else {
				rec.Receipt.State = "unknown"
			} // never stop a later turn on recovery
		case "clone", "fetch", "remove", "restore", "acknowledge", "purge", "upload", "remake_workspace":
			if err := r.recoverFileOperation(rec); err != nil {
				rec.Receipt.State = "unknown"
				r.ready = false
			}
		default:
			rec.Receipt.State = "unknown" // a write may have happened; never replay it
		}
	}
	return r.save()
}

func (r *Resident) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		// A later Close, such as the one after Serve returns, waits like the
		// first so the process does not exit while an operation still records.
		for r.inflight > 0 || r.lock != nil {
			r.idle.Wait()
		}
		return nil
	}
	r.closed = true
	r.ready = false
	if r.stopPass != nil {
		// A removal proof the pass is running ends now. A purge it is
		// running cannot be cancelled, and Close waits for it below.
		r.stopPass()
	}
	if r.listener != nil {
		r.listener.Close()
	}
	if r.socketInfo != nil {
		if info, e := os.Lstat(r.socket); e == nil && os.SameFile(info, r.socketInfo) && info.Mode()&os.ModeSocket != 0 {
			os.Remove(r.socket)
		}
	}
	for c := range r.connections {
		c.Close()
	}
	// A slow operation still records its outcome in this root: keep the
	// resident lock until it has, so no second resident can open the root first.
	for r.inflight > 0 {
		r.idle.Wait()
	}
	// No host.Close/Stop or process signalling belongs here.
	err := releaseLock(r.lock)
	r.lock = nil
	if e := r.root.Close(); err == nil {
		err = e
	}
	r.idle.Broadcast()
	return err
}

func safeEnvironment(env []string) []string {
	var out []string
	for _, kv := range env {
		key, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if strings.HasPrefix(key, "SSH_") || strings.HasPrefix(key, "HATAORI_") && key != host.HookEnvVar {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func (r *Resident) probe(ctx context.Context, key workerproto.AgentConfig) workerproto.AgentHealth {
	h := workerproto.AgentHealth{AgentConfig: key, Login: "unknown", Installation: "unknown"}
	if ctx.Err() != nil {
		return h
	}
	a, ok := r.adapters[key]
	if !ok {
		return h
	}
	cfg := r.configs[key]
	h.ConfigDir = cfg.ConfigDir
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	state, err := a.Probe(ctx, agent.Spec{ConfigDir: cfg.ConfigDir})
	h.Installed = state.Installed
	if state.Installed {
		h.Installation = "installed"
	}
	if err != nil || state.Unknown || ctx.Err() != nil {
		return h
	}
	if !state.Installed {
		h.Installation = "missing"
		return h
	}
	h.Installation = "installed"
	h.Login = "logged_out"
	if state.LoggedIn {
		h.SharedLogin = state.SharedLogin
		h.Login = "logged_in"
	}
	return h
}

func (r *Resident) health(ctx context.Context) workerproto.Health {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	// Main asks health before inventory, and stops probing when not ready.
	// Retry transient verification here so that gate cannot prevent recovery.
	// A startup/commit failure still requires recovery at Open. inventory
	// keeps to inventoryWait, leaving the agent probes their own time.
	if r.ready && r.unverified && !r.closed && ctx.Err() == nil {
		r.inventory(ctx)
	}
	h := workerproto.Health{Boot: r.boot, Ready: r.usable(), Agents: []workerproto.AgentHealth{}}
	keys := make([]workerproto.AgentConfig, 0, len(r.adapters))
	for key := range r.adapters {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Agent != keys[j].Agent {
			return keys[i].Agent < keys[j].Agent
		}
		return keys[i].Config < keys[j].Config
	})
	for _, key := range keys {
		h.Agents = append(h.Agents, r.probe(ctx, key))
	}
	h.Telemetry = r.options.Telemetry()
	if !workerproto.FreshTelemetry(h.Telemetry, r.options.Now().UnixMilli()) {
		h.Telemetry = workerproto.Telemetry{ObservedMS: r.options.Now().UnixMilli(), ValidMS: 10000}
	}
	return h
}

// inventoryWait bounds the time one inventory spends checking the running
// hosts it owns: dialing, asking for waiting calls and the exit grace period.
// The main's probe asks health, which may re-run inventory, and then
// inventory, all within its own deadline (two seconds by default). An
// inventory that outlived it would close the main's stream, and the main
// would blame the SSH forward instead of an owned host it could not verify.
const inventoryWait = 500 * time.Millisecond

func (r *Resident) inventory(ctx context.Context) workerproto.Inventory {
	i := workerproto.Inventory{Boot: r.boot, Complete: true, Hosts: []workerproto.HostRecord{}}
	ctx, cancel := context.WithTimeout(ctx, inventoryWait)
	defer cancel()
	// Share one exit grace period across the inventory, not one per host.
	exitDeadline, _ := ctx.Deadline()
	for _, run := range r.state.Runs {
		rec := workerproto.HostRecord{Target: run.Target, State: run.State, Turn: run.Turn}
		switch rec.State {
		case "prepared":
			rec.State = "reserved"
		case "preparing", "starting":
			// These are internal intent states. Until recovery reconciles the
			// effect they cannot claim a reserved or running public host.
			rec.State = "unknown"
		}
		if run.State == "running" {
			// Past the budget this fails without dialing: the host is not
			// verified, though an exit it already recorded still counts.
			c, err := r.ownedWithin(ctx, run)
			var calls []host.WaitingCall
			if err == nil {
				calls, err = c.Waiting()
				c.Close()
			}
			if err != nil {
				// Both dialing and Waiting can race socket removal before the
				// host commits its final status. Only owned status proves exit.
				if r.exitRecordedUntil(run, exitDeadline) {
					run.State, rec.State = "ended", "ended"
					if r.save() != nil {
						rec.State = "unknown"
					}
				} else {
					rec.State = "unknown"
				}
				if run.State == "ended" && rec.State == "unknown" {
					// The host's end is not durable: only recovery at Open
					// reconciles the journal with it.
					i.Complete = false
					r.ready = false
				} else if rec.State == "unknown" {
					i.Complete = false
					r.unverified = true
				}
			} else {
				for _, call := range calls {
					rec.Hooks = append(rec.Hooks, call.ID)
				}
			}
		}
		if rec.State == "unknown" {
			i.Complete = false
		}
		i.Hosts = append(i.Hosts, rec)
	}
	sort.Slice(i.Hosts, func(a, b int) bool { return targetKey(i.Hosts[a].Target) < targetKey(i.Hosts[b].Target) })
	if i.Complete {
		r.unverified = false
	}
	return i
}

// usable reports whether the resident takes new work: recovery reconciled
// what it owns, the last inventory verified its running hosts, and it is open.
// unverified is set when an inventory could not check a running host it owns.
// Unlike !ready, which only recovery at Open lifts, the next complete
// inventory clears it: that inventory verified every host. Health retries
// that verification so the main's health-before-inventory gate can recover.
func (r *Resident) usable() bool { return r.ready && !r.unverified && !r.closed }

func failure(code, message string) *workerproto.Refusal {
	return &workerproto.Refusal{Code: code, Message: message}
}

func (r *Resident) String() string { return fmt.Sprintf("worker installation %s", r.binding.Worker) }

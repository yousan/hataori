package core

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/store"
)

// SelectionSample is one already-observed fact about the local execution
// target: what an authorized observer saw for one registered agent. Every
// field comes from that observation; none is filled from a default, a model
// label, a chat argument or another target. The producer below never probes,
// launches or reads configuration to obtain one.
type SelectionSample struct {
	Agent                string    // registered agent/config key the observation is for
	CLIVersion, Platform string    // as the adapter reports them for its own validator
	LaunchPolicy         string    // opaque identity of the launch policy the adapter will use
	ExpiresAt            time.Time // the observation is not evidence at or after this time
}

// SelectionCandidate is one eligible execution target in a snapshot. Observed
// is false for a target whose capability is not known; such a target stays in
// the snapshot instead of disappearing.
type SelectionCandidate struct {
	Target     string
	Observed   bool
	Sample     SelectionSample
	Generation string // changes on every record or forget; never reused
}

// CandidateSnapshot is the complete eligible-target set for one scope and
// selected agent. Complete is true only when every eligible target has a
// current observation. Revision changes whenever coverage, a generation or an
// observed value changes, including a return to earlier values.
type CandidateSnapshot struct {
	Complete   bool
	Revision   string
	Candidates []SelectionCandidate
	Reason     string // why the snapshot is not complete
}

var errSelectionSample = errors.New("core: selection sample is incomplete")

// SelectionObservations holds local samples in memory only, so a restart
// starts with none and every selection reads unknown until observed again.
// The epoch keeps generations from one process distinct from another's.
type SelectionObservations struct {
	mu      sync.Mutex
	epoch   string
	next    uint64
	samples map[string]SelectionCandidate // by agent
}

func NewSelectionObservations() *SelectionObservations {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	return &SelectionObservations{epoch: hex.EncodeToString(b), samples: map[string]SelectionCandidate{}}
}

func (o *SelectionObservations) generation() string {
	o.next++
	return o.epoch + ":" + strconv.FormatUint(o.next, 10)
}

// Record stores a local sample, replacing an earlier one for the same agent.
// A sample missing any field is refused; it is never completed from defaults.
func (o *SelectionObservations) Record(s SelectionSample) error {
	if s.Agent == "" || s.CLIVersion == "" || s.Platform == "" || s.LaunchPolicy == "" || s.ExpiresAt.IsZero() {
		return errSelectionSample
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.samples[s.Agent] = SelectionCandidate{Target: store.LocalMachine, Observed: true, Sample: s, Generation: o.generation()}
	return nil
}

// Forget drops an agent's sample, for example when its observation failed or
// its configuration changed. The generation still advances.
func (o *SelectionObservations) Forget(agentKey string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.samples[agentKey] = SelectionCandidate{Target: store.LocalMachine, Generation: o.generation()}
}

func (o *SelectionObservations) local(agentKey string) SelectionCandidate {
	if o == nil {
		return SelectionCandidate{Target: store.LocalMachine}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.samples[agentKey]
}

// eligibleSelectionTargets lists every target the scope's ordinary starts of
// this agent could be placed on, by configuration alone. A configured target
// that is unavailable right now is still listed, so coverage never shrinks to
// the targets that happen to be ready.
func (c *Core) eligibleSelectionTargets(scope, selected string) []string {
	sc := c.Scopes[scope]
	if c.Placement == nil {
		if sc.Machines != nil && !slices.Contains(sc.Machines, store.LocalMachine) ||
			c.LocalAgents != nil && !slices.Contains(c.LocalAgents, selected) {
			return nil
		}
		return []string{store.LocalMachine}
	}
	var out []string
	for key, m := range c.Placement.Machines {
		if (sc.Machines == nil || slices.Contains(sc.Machines, key)) && (m.Agents == nil || slices.Contains(m.Agents, selected)) {
			out = append(out, key)
		}
	}
	sort.Strings(out)
	return out
}

// ReadSelectionCandidates copies previously recorded observations for the
// scope's eligible targets. It starts no probe, reconciliation, transaction or
// process. Only the local target can be observed here: a remote target always
// reads as not observed, so any scope that may place work remotely is
// incomplete.
func (c *Core) ReadSelectionCandidates(obs *SelectionObservations, scope, selected string, now time.Time) CandidateSnapshot {
	var out CandidateSnapshot
	if _, ok := c.Scopes[scope]; !ok || selected == "" {
		out.Reason = "scope or agent is not configured"
		out.Revision = modelSum([]any{"selection-candidates", scope, selected, out.Reason})
		return out
	}
	targets := c.eligibleSelectionTargets(scope, selected)
	out.Complete = len(targets) > 0
	if !out.Complete {
		out.Reason = "no execution target is eligible for this scope and agent"
	}
	for _, key := range targets {
		x := SelectionCandidate{Target: key}
		if key == store.LocalMachine {
			x = obs.local(selected)
			x.Target = key
		}
		if x.Observed && (x.Sample.Agent != selected || !now.Before(x.Sample.ExpiresAt)) {
			x.Observed = false
		}
		if !x.Observed {
			out.Complete = false
			if out.Reason == "" {
				out.Reason = "execution target " + key + " has no current selection observation"
			}
		}
		out.Candidates = append(out.Candidates, x)
	}
	out.Revision = modelSum([]any{"selection-candidates", scope, selected, out.Complete, out.Candidates})
	return out
}

// SelectionEvidence reduces a snapshot to the evidence the model controls
// consume. Only a complete snapshot of exactly one observed target yields
// evidence; a set of several targets stays unknown until an adapter-owned
// aggregate can prove they are equivalent. Unknown is the empty evidence.
func SelectionEvidence(s CandidateSnapshot, v agent.SelectionValidator) ModelSelectionEvidence {
	if !s.Complete || len(s.Candidates) != 1 || !s.Candidates[0].Observed || v == nil {
		return ModelSelectionEvidence{}
	}
	x := s.Candidates[0].Sample
	return ModelSelectionEvidence{Validator: v, Version: x.CLIVersion, Platform: x.Platform, Revision: s.Revision}
}

// LocalSelectionEvidence adapts the producer to ModelControlService.Evidence.
// validators maps a registered agent to its adapter's validator; an agent
// without one reads unknown.
func (c *Core) LocalSelectionEvidence(obs *SelectionObservations, validators map[string]agent.SelectionValidator) func(scope, selected string) ModelSelectionEvidence {
	return func(scope, selected string) ModelSelectionEvidence {
		return SelectionEvidence(c.ReadSelectionCandidates(obs, scope, selected, c.now()), validators[selected])
	}
}

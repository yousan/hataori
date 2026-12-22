package supervisor

// putBackInventory reads only the pinned private snapshot state, never a source
// tree. The caller supplies an authenticated scope and finite limits. As with
// snapshot storage, the state must remain daemon-controlled; mode bits do not
// isolate hostile same-UID writers. Serialize publication for a stable scan.
// No inventory result authorizes restoration, pruning or approval.
type putBackInventory struct {
	snapshots *fileSnapshots
	hook      func(string) // deterministic namespace-change injection in tests
}

type putBackInventoryLimits struct {
	Entries int
	Bytes   int64
}

type putBackInventoryStatus string

const (
	putBackInventoryComplete   putBackInventoryStatus = "complete"
	putBackInventoryIncomplete putBackInventoryStatus = "incomplete"
	putBackInventoryRefused    putBackInventoryStatus = "refused"
)

// Entries contain identities only, never retained file bodies. Complete means
// this bounded directory observation was verifiable, not that no recovery work
// remains or that a live file is safe. Incomplete/refused must never be treated
// as an empty successful inventory. Other scopes have no returned identities.
type putBackInventoryResult struct {
	Status  putBackInventoryStatus
	Entries []putBackInventoryEntry
}

type putBackInventoryEntry struct {
	Preparation putBackRef
	Original    snapshotRef
	Displaced   snapshotRef
}

func (q putBackInventoryLimits) valid() bool {
	return q.Entries > 0 && q.Entries <= 4096 && q.Bytes > 0 && q.Bytes <= 64<<20
}

func (p *putBackInventory) step(at string) {
	if p.hook != nil {
		p.hook(at)
	}
}

import test from 'node:test';
import assert from 'node:assert/strict';
import { classifyUpdateRecovery } from '../src/update-recovery.mjs';
import { projectUpdateStatus } from '../src/update-status.mjs';

// Offline consistency regression over explicit normalized policy facts: no
// provider output, receipt, journal, live daemon or update/restart acceptance.
// One normalized attempt is fed to both shipped pure helpers:
// - attempt: what was recorded when the attempt began (exact tuple, recorded
//   intent, candidate release label and pre-update selection revision).
// - currentObservationRevision: the caller's current status observation
//   revision; it changes whenever relevant facts become stale.
// - observed: the latest observation, carrying its own tuple, observation
//   revision, persistent intent, stage outcomes, selection and running proof.
function normalizedAttempt(intent = 'running') {
  const tuple = { instanceIdentity: 'instance-a', attemptIdentity: 'attempt-a', candidateIdentity: 'release-b' };
  return {
    attempt: { ...tuple, intent, candidateVersion: '1.3.0', previousSelectionRevision: 'selection-1' },
    currentObservationRevision: 'observation-7',
    observed: {
      ...tuple, intent, observationRevision: 'observation-7', candidateVersion: '1.3.0', currentVersion: '1.3.0',
      stages: { verification: 'confirmed', compatibility: 'confirmed', switch: 'confirmed', settlement: 'confirmed' },
      committedSelectionRevision: 'selection-2',
      selection: { state: 'candidate', revision: 'selection-2', attemptIdentity: tuple.attemptIdentity, candidateIdentity: tuple.candidateIdentity },
      // Explicit running postcondition proof; null when nothing was observed running.
      runningIdentity: intent === 'running' ? tuple.candidateIdentity : null,
    },
  };
}

// The mappings only copy facts. A stage proof is passed to the status view only
// from that stage's own explicit confirmed outcome for the observed candidate;
// nothing is inferred from a version string, and absent facts stay absent.
function recoveryInput({ attempt, observed }) {
  return {
    attempt: {
      instanceIdentity: attempt.instanceIdentity, attemptIdentity: attempt.attemptIdentity,
      candidateIdentity: attempt.candidateIdentity, previousSelectionRevision: attempt.previousSelectionRevision,
      intent: attempt.intent,
    },
    observation: {
      instanceIdentity: observed.instanceIdentity, attemptIdentity: observed.attemptIdentity,
      candidateIdentity: observed.candidateIdentity, intent: observed.intent, stages: observed.stages,
      committedSelectionRevision: observed.committedSelectionRevision, selection: observed.selection,
    },
  };
}

// Displayed completion is the running-phase view; earlier phases are never
// completion and are covered by update-status.test.mjs.
function statusInput({ attempt, currentObservationRevision, observed }) {
  const proof = (stage, value) => observed.stages?.[stage] === 'confirmed' ? value : undefined;
  return {
    instanceIdentity: attempt.instanceIdentity, attemptIdentity: attempt.attemptIdentity,
    revision: currentObservationRevision, phase: 'running', intent: observed.intent,
    currentVersion: observed.currentVersion,
    target: { identity: attempt.candidateIdentity, version: attempt.candidateVersion },
    observation: {
      instanceIdentity: observed.instanceIdentity, attemptIdentity: observed.attemptIdentity,
      revision: observed.observationRevision, phase: 'running',
      candidateIdentity: observed.candidateIdentity, version: observed.candidateVersion,
      outcome: observed.stages?.settlement,
      verifiedIdentity: proof('verification', observed.candidateIdentity),
      compatibleIdentity: proof('compatibility', observed.candidateIdentity),
      selectedIdentity: proof('switch', observed.selection?.candidateIdentity),
      runningIdentity: observed.runningIdentity,
    },
  };
}

function views(facts) {
  return { recovery: classifyUpdateRecovery(recoveryInput(facts)), status: projectUpdateStatus(statusInput(facts)) };
}

// Running completion as each view would display it.
const recoveryShowsRunning = answer => answer.state === 'complete' && answer.intent === 'running';
const statusShowsRunning = answer => answer.state === 'complete';

// Simulated reload: the same normalized facts after a serialization round trip.
const reload = facts => JSON.parse(JSON.stringify(facts));

const rows = [
  {
    name: 'confirmed compatible switch with matching running postcondition',
    complete: true,
    recovery: 'verified_complete', status: 'running_verified',
    facts: () => normalizedAttempt(),
  },
  {
    name: 'equal version strings with settlement still pending',
    recovery: 'settlement_pending', status: 'running_pending',
    facts: () => {
      const facts = normalizedAttempt();
      facts.observed.stages.settlement = 'pending';
      facts.observed.runningIdentity = null;
      return facts;
    },
  },
  {
    name: 'equal version strings with a lost settlement result',
    recovery: 'stage_unknown', status: 'outcome_unknown',
    facts: () => {
      const facts = normalizedAttempt();
      facts.observed.stages.settlement = 'unknown';
      return facts;
    },
  },
  {
    name: 'lost switch result with candidate bytes selected',
    recovery: 'stage_unknown', status: 'selection_unconfirmed',
    facts: () => {
      const facts = normalizedAttempt();
      facts.observed.stages.switch = 'unknown';
      facts.observed.stages.settlement = 'pending';
      delete facts.observed.committedSelectionRevision;
      facts.observed.runningIdentity = null;
      return facts;
    },
  },
  {
    name: 'unknown settlement after an earlier running sample',
    recovery: 'stage_unknown', status: 'outcome_unknown',
    facts: () => {
      const facts = normalizedAttempt();
      facts.observed.stages.settlement = 'unknown';
      return facts;
    },
  },
  {
    // Status sees an earlier observation revision; recovery sees a selection
    // read older than the committed revision. Each binding alone must refuse.
    name: 'stale observation of the same attempt',
    recovery: 'selection_mismatch', status: 'observation_mismatch',
    facts: () => {
      const facts = normalizedAttempt();
      facts.currentObservationRevision = 'observation-8';
      facts.observed.committedSelectionRevision = 'selection-3';
      return facts;
    },
  },
  {
    name: 'foreign selection revision from an unrelated later selection',
    recovery: 'selection_mismatch', status: 'observation_mismatch',
    facts: () => {
      const facts = normalizedAttempt();
      facts.observed.selection.revision = 'selection-9';
      facts.observed.observationRevision = 'observation-9';
      return facts;
    },
  },
  {
    // An earlier attempt for the same candidate whose observation revision
    // counter collides with the current one: only the attempt binding refuses.
    name: 'foreign attempt for the same candidate and revision',
    recovery: 'identity_mismatch', status: 'observation_mismatch',
    facts: () => {
      const facts = normalizedAttempt();
      facts.observed.attemptIdentity = facts.observed.selection.attemptIdentity = 'attempt-0';
      return facts;
    },
  },
  {
    name: 'foreign instance',
    recovery: 'identity_mismatch', status: 'observation_mismatch',
    facts: () => {
      const facts = normalizedAttempt();
      facts.observed.instanceIdentity = 'instance-z';
      return facts;
    },
  },
  {
    name: 'changed intent: Stop during a running attempt',
    recovery: 'intent_changed', status: 'persistent_stop',
    facts: () => {
      const facts = normalizedAttempt();
      facts.observed.intent = 'stopped';
      facts.observed.runningIdentity = null;
      return facts;
    },
  },
  {
    // The intent change makes the stored observation stale (status contract);
    // the candidate running is not completion of a stopped attempt. Status
    // never sees attempt.intent: with currentObservationRevision left at
    // 'observation-7' it would say complete while recovery says intent_changed.
    name: 'changed intent: Start during a stopped attempt',
    recovery: 'intent_changed', status: 'observation_mismatch',
    facts: () => {
      const facts = normalizedAttempt('stopped');
      facts.currentObservationRevision = 'observation-8';
      facts.observed.intent = 'running';
      facts.observed.runningIdentity = facts.attempt.candidateIdentity;
      return facts;
    },
  },
  {
    name: 'missing host/schema compatibility evidence',
    recovery: 'stage_unknown', status: 'compatibility_unconfirmed',
    facts: () => {
      const facts = normalizedAttempt();
      delete facts.observed.stages.compatibility;
      return facts;
    },
  },
];

for (const row of rows) {
  test(`same running completion in recovery and status, before and after reload: ${row.name}`, () => {
    const facts = row.facts();
    const before = structuredClone(facts);
    const first = views(facts);
    assert.deepEqual(facts, before, `${row.name}: helpers must not change the normalized facts`);
    assert.equal(recoveryShowsRunning(first.recovery), Boolean(row.complete), `${row.name}: recovery running completion`);
    assert.equal(statusShowsRunning(first.status), Boolean(row.complete), `${row.name}: status running completion`);
    assert.equal(first.recovery.reason, row.recovery, `${row.name}: recovery reason`);
    assert.equal(first.status.reason, row.status, `${row.name}: status reason`);
    const again = views(reload(facts));
    assert.deepEqual(again, first, `${row.name}: reload of the same facts must not change either view`);
  });
}

test('completion binds the exact tuple in both views: matching versions alone never suffice', () => {
  const { recovery, status } = views(normalizedAttempt());
  assert.deepEqual(recovery, { state: 'complete', reason: 'verified_complete', intent: 'running' });
  assert.deepEqual(status, {
    state: 'complete', reason: 'running_verified', phase: 'running', intent: 'running',
    currentVersion: '1.3.0', targetVersion: '1.3.0',
  });
  // A candidate with the same release label but another identity is a
  // different candidate in both views.
  const other = normalizedAttempt();
  other.observed.candidateIdentity = other.observed.selection.candidateIdentity = other.observed.runningIdentity = 'release-b-rebuilt';
  const answer = views(other);
  assert.equal(answer.recovery.reason, 'identity_mismatch', 'same version, other candidate: recovery');
  assert.equal(answer.status.reason, 'candidate_mismatch', 'same version, other candidate: status');
});

// Recovery has no running-identity input, so the running postcondition is
// checked on the status view only. Settlement is confirmed in every case, so
// status reaches the running-build comparison.
test('status: a different running build is not completion, even with equal version strings', () => {
  const other = normalizedAttempt();
  other.observed.runningIdentity = 'release-c';
  assert.equal(other.observed.stages.settlement, 'confirmed');
  assert.equal(other.observed.currentVersion, other.observed.candidateVersion);
  const status = projectUpdateStatus(statusInput(other));
  assert.equal(status.reason, 'running_unconfirmed', 'other running build: status reason');
  assert.equal(statusShowsRunning(status), false, 'other running build: status running completion');
  assert.deepEqual(projectUpdateStatus(statusInput(reload(other))), status, 'other running build: reload');

  // The candidate is the running build but the running version differs from the target version.
  const older = normalizedAttempt();
  older.observed.currentVersion = '1.2.0';
  const behind = projectUpdateStatus(statusInput(older));
  assert.equal(behind.reason, 'running_unconfirmed', 'older running version: status reason');
  assert.equal(statusShowsRunning(behind), false, 'older running version: status running completion');
});

test('persistent Stop stays stopped with candidate bytes selected and grants no Start retry rollback or restore', () => {
  const facts = normalizedAttempt('stopped');
  assert.equal(facts.observed.selection.state, 'candidate');
  for (const input of [facts, reload(facts)]) {
    const { recovery, status } = views(input);
    // Recovery: the stopped postcondition is verified; it is not running completion.
    assert.deepEqual(recovery, { state: 'complete', reason: 'verified_complete', intent: 'stopped' });
    assert.deepEqual(status, {
      state: 'stopped', reason: 'persistent_stop', phase: 'running', intent: 'stopped',
      currentVersion: '1.3.0', targetVersion: '1.3.0',
    });
    assert.equal(recoveryShowsRunning(recovery), false, 'persistent Stop: recovery running completion');
    assert.equal(statusShowsRunning(status), false, 'persistent Stop: status running completion');
  }
});

test('no result in either view carries mutation authority or input payloads', () => {
  const recoveryStates = ['complete', 'pending', 'reconciliation_required'];
  const statusStates = ['unknown', 'failed', 'checking', 'checked', 'downloading', 'downloaded', 'staging', 'staged',
    'selecting', 'selected', 'stopped', 'awaiting_running', 'complete'];
  const all = [...rows.map(row => row.facts()), normalizedAttempt('stopped')];
  for (const facts of all) {
    const { recovery, status } = views(facts);
    assert.deepEqual(Object.keys(recovery).sort(), ['intent', 'reason', 'state']);
    assert.deepEqual(Object.keys(status).sort(), ['currentVersion', 'intent', 'phase', 'reason', 'state', 'targetVersion']);
    assert.ok(Object.isFrozen(recovery) && Object.isFrozen(status));
    assert.ok(recoveryStates.includes(recovery.state), recovery.state);
    assert.ok(statusStates.includes(status.state), status.state);
    const text = JSON.stringify([recovery, status]);
    assert.doesNotMatch(text, /start|retry|rollback|restore|database/iu);
    for (const value of ['instance-a', 'attempt-a', 'release-b', 'selection-', 'observation-']) {
      assert.ok(!text.includes(value), `results must not echo ${value}`);
    }
  }
});

test('the mapping manufactures no proof: absent or unconfirmed facts stay absent in the status input', () => {
  for (const stage of ['verification', 'compatibility', 'switch']) {
    for (const outcome of [undefined, 'pending', 'unknown', 'failed']) {
      const facts = normalizedAttempt();
      if (outcome === undefined) delete facts.observed.stages[stage]; else facts.observed.stages[stage] = outcome;
      const field = { verification: 'verifiedIdentity', compatibility: 'compatibleIdentity', switch: 'selectedIdentity' }[stage];
      assert.equal(statusInput(facts).observation[field], undefined, `${stage} ${outcome}: ${field}`);
      const { recovery, status } = views(facts);
      assert.equal(recoveryShowsRunning(recovery), false, `${stage} ${outcome}: recovery running completion`);
      assert.equal(statusShowsRunning(status), false, `${stage} ${outcome}: status running completion`);
    }
  }
  const noRun = normalizedAttempt();
  noRun.observed.runningIdentity = null;
  assert.equal(statusInput(noRun).observation.runningIdentity, null);
  assert.equal(statusShowsRunning(views(noRun).status), false, 'no running proof: status running completion');
  const noStages = normalizedAttempt();
  delete noStages.observed.stages;
  assert.equal(statusInput(noStages).observation.outcome, undefined);
  assert.deepEqual(Object.values(statusInput(noStages).observation).filter(value => value === 'confirmed'), []);
  const answer = views(noStages);
  assert.equal(answer.recovery.reason, 'stage_unknown', 'no stages: recovery');
  assert.equal(answer.status.reason, 'outcome_unknown', 'no stages: status');
});

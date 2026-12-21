import assert from 'node:assert/strict';
import { test } from 'node:test';
import { collectUpdateObservation } from '../src/update-observation.mjs';
import { updateReleaseIdentity } from '../src/update-compatibility.mjs';
import { projectUpdateStatus } from '../src/update-status.mjs';

// Application-owned normalized authoritative facts, not captured service output.
// Both hosts must be probed, including the one without an attached daemon.
function fixture() {
  const manifest = { format: 1, version: '2.0.0', commit: 'a'.repeat(40), platform: 'darwin', arch: 'arm64',
    schema: 12, control_protocol: '4.7', host_capability: 'input-batch-v1',
    files: { hataori: 'b'.repeat(64), 'hataori-desktop-transport': 'c'.repeat(64) } };
  const state = {
    generation: 7,
    candidate: { manifest, verifiedIdentity: updateReleaseIdentity(manifest), appVersion: '2.0.0', daemonVersion: '2.0.0' },
    current: { selectionIdentity: 'current-selection', appVersion: '1.0.0', daemonVersion: '1.0.0',
      platform: 'darwin', arch: 'arm64', controlProtocol: '4.7', database: { schema: 11 } },
    hosts: { complete: true, entries: ['live', 'detached'].map(runIdentity => ({ runIdentity,
      releaseIdentity: `release-${runIdentity}`, controlProtocol: '4.7', capabilities: ['input-batch-v1'],
      daemonPresent: runIdentity === 'live' })) },
  };
  const attempt = { instanceIdentity: 'instance-a', attemptIdentity: 'attempt-a', revision: 'observation-7',
    target: { identity: state.candidate.verifiedIdentity, version: manifest.version } };
  const probed = [];
  const readers = {
    readGeneration: () => state.generation, readCandidate: () => state.candidate,
    readCurrent: () => state.current, readHosts: () => state.hosts,
    probeDatabase: ({ candidateIdentity, current }) => ({ candidateIdentity, schema: current.database.schema, compatible: true }),
    probeHost: ({ candidateIdentity, host }) => {
      probed.push(host.runIdentity);
      return { candidateIdentity, runIdentity: host.runIdentity, releaseIdentity: host.releaseIdentity, compatible: true };
    },
  };
  return { state, attempt, readers, probed };
}

async function observe(f) {
  // The caller records the observation's original tuple; a later attempt or
  // revision must not relabel an earlier compatibility result as fresh.
  const binding = structuredClone(f.attempt);
  const result = await collectUpdateObservation(f.readers);
  return { binding, result };
}

function statusInput(attempt, sample, { phase = 'selection', outcome = 'confirmed', intent = 'stopped',
  selectedIdentity, runningIdentity, currentVersion = '1.0.0' } = {}) {
  const { result, binding } = sample;
  const candidate = result.observation?.candidate;
  return {
    ...attempt, phase, intent, currentVersion,
    observation: {
      instanceIdentity: binding.instanceIdentity, attemptIdentity: binding.attemptIdentity, revision: binding.revision,
      phase, outcome,
      candidateIdentity: candidate?.verifiedIdentity ?? binding.target.identity,
      version: candidate?.manifest.version ?? binding.target.version,
      verifiedIdentity: candidate?.verifiedIdentity,
      // Only the production collector decides compatibility. Selection and
      // running are separate explicit caller observations, never its advice.
      compatibleIdentity: result.eligible ? candidate.verifiedIdentity : undefined,
      selectedIdentity, runningIdentity,
    },
  };
}

test('collected compatibility alone proves neither selection nor running completion', async () => {
  const f = fixture(), sample = await observe(f);
  assert.equal(sample.result.eligible, true);
  assert.equal(sample.result.reason, 'compatible');
  assert.deepEqual(f.probed, ['live', 'detached']);
  assert.equal(sample.result.observation.current.hosts.entries[1].daemonPresent, false);
  for (const phase of ['selection', 'running']) {
    const input = statusInput(f.attempt, sample, { phase, intent: 'running', currentVersion: '2.0.0' });
    assert.equal(input.observation.candidateIdentity, sample.result.observation.candidate.verifiedIdentity);
    assert.equal(input.observation.compatibleIdentity, sample.result.observation.candidate.verifiedIdentity);
    assert.equal(input.observation.selectedIdentity, undefined);
    assert.equal(input.observation.runningIdentity, undefined);
    assert.deepEqual(projectUpdateStatus(input), {
      state: 'unknown', reason: 'selection_unconfirmed', phase, intent: 'running',
      currentVersion: '2.0.0', targetVersion: '2.0.0',
    });
  }
});

test('separate selection and running observations are required after collected compatibility', async () => {
  const f = fixture(), sample = await observe(f), identity = f.attempt.target.identity;
  const selected = { intent: 'running', selectedIdentity: identity, currentVersion: '2.0.0' };
  assert.equal(projectUpdateStatus(statusInput(f.attempt, sample, selected)).state, 'selected');
  const running = { ...selected, phase: 'running' };
  assert.equal(projectUpdateStatus(statusInput(f.attempt, sample, running)).reason, 'running_unconfirmed');
  assert.equal(projectUpdateStatus(statusInput(f.attempt, sample, { ...running, outcome: 'pending' })).state, 'awaiting_running');
  const complete = { ...running, runningIdentity: identity };
  assert.equal(projectUpdateStatus(statusInput(f.attempt, sample, complete)).state, 'complete');
  assert.equal(projectUpdateStatus(statusInput(f.attempt, sample, { ...complete, currentVersion: '1.0.0' })).reason, 'running_unconfirmed');
});

test('default stopped intent remains stopped even with explicit selection and running observations', async () => {
  const f = fixture(), sample = await observe(f), identity = f.attempt.target.identity;
  assert.equal(projectUpdateStatus(statusInput(f.attempt, sample)).intent, 'stopped');
  assert.deepEqual(projectUpdateStatus(statusInput(f.attempt, sample, {
    phase: 'running', selectedIdentity: identity, runningIdentity: identity, currentVersion: '2.0.0',
  })), { state: 'stopped', reason: 'persistent_stop', phase: 'running', intent: 'stopped',
    currentVersion: '2.0.0', targetVersion: '2.0.0' });
});

// Adversarial mutations during a probe, deliberately without a generation
// advance except for the generation row: the collector's rechecks must refuse.
const changes = [
  ['candidate', f => { f.state.candidate.manifest.files.hataori = 'd'.repeat(64); }, 'candidate_changed'],
  ['generation', f => { f.state.generation++; }, 'generation_changed'],
  ['database', f => { f.state.current.database.schema++; }, 'selection_changed'],
  ['detached host', f => { f.state.hosts.entries[1].releaseIdentity = 'replacement-host-release'; }, 'hosts_changed'],
];
for (const [name, change, reason] of changes) {
  test(`${name} change during observation yields no compatible identity in status`, async () => {
    const f = fixture(), original = f.readers.probeHost;
    f.readers.probeHost = context => {
      if (context.host.runIdentity === 'detached') change(f);
      return original(context);
    };
    const sample = await observe(f);
    assert.deepEqual(sample.result, { eligible: false, reason, observation: null });
    for (const phase of ['selection', 'running']) {
      const input = statusInput(f.attempt, sample, { phase });
      assert.equal(input.observation.compatibleIdentity, undefined);
      assert.equal(input.observation.verifiedIdentity, undefined);
      const status = projectUpdateStatus(input);
      assert.equal(status.state, 'unknown');
      assert.equal(status.reason, 'verification_unconfirmed');
      assert.equal(status.intent, 'stopped');
    }
  });
}

test('prior good observation cannot be reused for another candidate attempt or revision', async () => {
  const f = fixture(), sample = await observe(f), identity = f.attempt.target.identity;
  const explicit = { phase: 'running', intent: 'running', currentVersion: '2.0.0',
    selectedIdentity: identity, runningIdentity: identity };
  assert.equal(projectUpdateStatus(statusInput(f.attempt, sample, explicit)).state, 'complete');
  for (const key of ['instanceIdentity', 'attemptIdentity', 'revision']) {
    const next = { ...f.attempt, [key]: `new-${key}` };
    assert.equal(projectUpdateStatus(statusInput(next, sample, explicit)).reason, 'observation_mismatch', key);
  }
  // Adversarial same-version rebuild: release labels alone carry no identity.
  f.state.candidate.manifest.files.hataori = 'd'.repeat(64);
  const nextIdentity = updateReleaseIdentity(f.state.candidate.manifest);
  const next = { ...f.attempt, target: { ...f.attempt.target, identity: nextIdentity } };
  assert.notEqual(nextIdentity, identity);
  assert.equal(projectUpdateStatus(statusInput(next, sample, explicit)).reason, 'candidate_mismatch');
});

test('substituting a stale candidate compatibility proof cannot confirm selection', async () => {
  const f = fixture(), prior = await observe(f);
  f.state.candidate.manifest.files.hataori = 'd'.repeat(64);
  f.state.candidate.verifiedIdentity = updateReleaseIdentity(f.state.candidate.manifest);
  f.state.generation++;
  f.attempt.revision = 'observation-8';
  f.attempt.target.identity = f.state.candidate.verifiedIdentity;
  const fresh = await observe(f);
  assert.equal(fresh.result.eligible, true);
  const input = statusInput(f.attempt, fresh, { selectedIdentity: f.attempt.target.identity });
  assert.equal(projectUpdateStatus(input).state, 'selected');
  // Adversarial substitution of the actual earlier collector's proof, keeping
  // the fresh tuple, verification and selection to isolate compatibility.
  input.observation.compatibleIdentity = prior.result.observation.candidate.verifiedIdentity;
  assert.equal(projectUpdateStatus(input).reason, 'compatibility_unconfirmed');
  assert.equal(projectUpdateStatus(input).state, 'unknown');
});

const privateText = 'TOKEN=synthetic-secret https://private.invalid/token /private/synthetic-folder';
const failures = [
  ['incompatible database', f => {
    const original = f.readers.probeDatabase;
    f.readers.probeDatabase = context => ({ ...original(context), compatible: false, diagnostic: privateText });
  }, 'database_incompatible', 'failed'],
  ['unknown database', f => { f.readers.probeDatabase = () => null; }, 'database_unknown', 'unknown'],
  ['incomplete host inventory', f => { f.state.hosts.complete = false; }, 'hosts_unknown', 'unknown'],
  ['missing detached host proof', f => {
    const original = f.readers.probeHost;
    f.readers.probeHost = context => context.host.runIdentity === 'detached' ? null : original(context);
  }, 'host_compatibility_unknown', 'unknown'],
  ['reader failure', f => { f.readers.readCurrent = () => { throw new Error(privateText); }; }, 'observation_failed', 'failed'],
];
for (const [name, change, reason, outcome] of failures) {
  test(`bounded nonsecret status after ${name}`, async () => {
    const f = fixture(); change(f);
    const sample = await observe(f);
    assert.deepEqual(sample.result, { eligible: false, reason, observation: null });
    const input = statusInput(f.attempt, sample, { outcome });
    input.error = input.observation.error = input.environment = privateText;
    input.observation.progress = 99;
    const before = structuredClone(input);
    const status = projectUpdateStatus(input);
    assert.deepEqual(status, {
      state: outcome, reason: outcome === 'failed' ? 'update_failed' : 'outcome_unknown',
      phase: 'selection', intent: 'stopped', currentVersion: '1.0.0', targetVersion: '2.0.0',
    });
    assert.deepEqual(input, before);
    assert.equal(input.observation.compatibleIdentity, undefined);
    assert.ok(Object.isFrozen(status));
    assert.ok(JSON.stringify(status).length < 240);
    for (const value of [privateText, f.attempt.target.identity, 'instance-a', 'attempt-a', 'observation-7',
      'current-selection', 'release-detached', 'progress', 'environment', 'diagnostic']) {
      assert.ok(!JSON.stringify(status).includes(value), `status must not expose ${value}`);
    }
  });
}

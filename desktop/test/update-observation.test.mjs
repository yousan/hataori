import assert from 'node:assert/strict';
import { test } from 'node:test';
import { collectUpdateObservation } from '../src/update-observation.mjs';
import { updateReleaseIdentity } from '../src/update-compatibility.mjs';

// Application-owned normalized facts; no captured service output or live probes.
function fixture() {
  const manifest = { format: 1, version: '2.0.0', commit: 'a'.repeat(40), platform: 'darwin', arch: 'arm64',
    schema: 12, control_protocol: '4.7', host_capability: 'input-batch-v1',
    files: { hataori: 'b'.repeat(64), 'hataori-desktop-transport': 'c'.repeat(64) } };
  const candidate = { manifest, verifiedIdentity: updateReleaseIdentity(manifest), appVersion: '2.0.0', daemonVersion: '2.0.0' };
  const state = { generation: 7, candidate,
    current: { selectionIdentity: 'exact-current-build', appVersion: '1.0.0', daemonVersion: '1.0.0',
      platform: 'darwin', arch: 'arm64', controlProtocol: '4.7', database: { schema: 11 } },
    hosts: { complete: true, entries: ['live', 'detached'].map(runIdentity => ({ runIdentity,
      releaseIdentity: `release-${runIdentity}`, controlProtocol: '4.7', capabilities: ['input-batch-v1'],
      daemonPresent: runIdentity === 'live' })) } };
  const probed = [];
  const options = {
    readGeneration: () => state.generation, readCandidate: () => state.candidate,
    readCurrent: () => state.current, readHosts: () => state.hosts,
    probeDatabase: ({ candidateIdentity, current }) => ({ candidateIdentity, schema: current.database.schema, compatible: true }),
    probeHost: ({ candidateIdentity, host }) => {
      probed.push(host.runIdentity);
      return { candidateIdentity, runIdentity: host.runIdentity, releaseIdentity: host.releaseIdentity, compatible: true };
    },
  };
  return { state, options, probed };
}

test('collects exact candidate, database and every host including detached hosts without executing a candidate', async () => {
  const { state, options, probed } = fixture();
  const result = await collectUpdateObservation(options);
  assert.equal(result.eligible, true);
  assert.deepEqual(probed, ['live', 'detached']);
  assert.equal(result.observation.candidate.verifiedIdentity, state.candidate.verifiedIdentity);
  assert.equal(result.observation.generation, 7);
  assert.equal(result.observation.current.hosts.entries[1].daemonPresent, false);
  state.candidate.manifest.version = 'changed-later';
  assert.equal(result.observation.candidate.manifest.version, '2.0.0');
  assert.ok(Object.isFrozen(result.observation.current.hosts.entries[0].compatibility));
});

const changes = [
  ['generation', f => { f.state.generation++; }, 'generation_changed'],
  ['candidate digest', f => { f.state.candidate.manifest.files.hataori = 'd'.repeat(64); }, 'candidate_changed'],
  ['candidate verification', f => { f.state.candidate.verifiedIdentity = 'other'; }, 'candidate_changed'],
  ['candidate app', f => { f.state.candidate.appVersion = 'other'; }, 'candidate_changed'],
  ['selection', f => { f.state.current.selectionIdentity = 'replacement'; }, 'selection_changed'],
  ['database', f => { f.state.current.database.schema++; }, 'selection_changed'],
  ['missing host', f => { f.state.hosts.entries.pop(); }, 'hosts_changed'],
  ['new detached host', f => { f.state.hosts.entries.push({ ...f.state.hosts.entries[1], runIdentity: 'arrived' }); }, 'hosts_changed'],
  ['incomplete host recheck', f => { f.state.hosts.complete = false; }, 'hosts_changed'],
];
for (const [name, change, reason] of changes) test(`refuses ${name} change during a host probe`, async () => {
  const f = fixture(), original = f.options.probeHost;
  let changed = false;
  f.options.probeHost = context => { if (!changed) { change(f); changed = true; } return original(context); };
  const result = await collectUpdateObservation(f.options);
  assert.deepEqual(result, { eligible: false, reason, observation: null });
});

const bad = [
  ['unknown generation', f => { f.state.generation = null; }],
  ['unverified candidate', f => { f.state.candidate.verifiedIdentity = 'other'; }],
  ['unknown selection', f => { delete f.state.current.selectionIdentity; }],
  ['incomplete hosts', f => { f.state.hosts.complete = false; }],
  ['too many hosts', f => { f.options.maxHosts = 1; }],
  ['invalid bound', f => { f.options.maxHosts = Infinity; }],
  ['unknown database', f => { f.options.probeDatabase = () => null; }],
  ['incompatible database', f => { f.options.probeDatabase = ({ candidateIdentity }) => ({ candidateIdentity, schema: 11, compatible: false }); }],
  ['stale database proof', f => { f.options.probeDatabase = () => ({ candidateIdentity: 'other', schema: 11, compatible: true }); }],
  ['missing host proof', f => { f.options.probeHost = () => null; }],
  ['wrong host proof', f => { f.options.probeHost = ({ candidateIdentity, host }) => ({ candidateIdentity, runIdentity: 'other', releaseIdentity: host.releaseIdentity, compatible: true }); }],
  ['duplicate host', f => { f.state.hosts.entries.push(f.state.hosts.entries[0]); }],
  ['incompatible capability', f => { f.state.hosts.entries[1].capabilities = []; }],
];
for (const [name, change] of bad) test(`no eligible observation for ${name}`, async () => {
  const f = fixture(); change(f);
  const result = await collectUpdateObservation(f.options);
  assert.equal(result.eligible, false);
  assert.equal(result.observation, null);
});

for (const key of ['readGeneration', 'readCandidate', 'readCurrent', 'readHosts', 'probeDatabase', 'probeHost']) {
  test(`read/probe failure: ${key}`, async () => {
    const { options } = fixture(); options[key] = () => { throw new Error('private diagnostic'); };
    assert.deepEqual(await collectUpdateObservation(options), { eligible: false, reason: 'observation_failed', observation: null });
  });
  test(`cancels pending ${key}`, async () => {
    const { options } = fixture(), controller = new AbortController();
    options.signal = controller.signal;
    options[key] = () => { queueMicrotask(() => controller.abort()); return new Promise(() => {}); };
    assert.deepEqual(await collectUpdateObservation(options), { eligible: false, reason: 'cancelled', observation: null });
  });
}

test('pre-cancelled and empty complete inventory', async () => {
  const { state, options } = fixture();
  options.signal = AbortSignal.abort();
  assert.equal((await collectUpdateObservation(options)).reason, 'cancelled');
  delete options.signal;
  state.hosts.entries = [];
  assert.equal((await collectUpdateObservation(options)).eligible, true);
  assert.equal((await collectUpdateObservation()).eligible, false);
});


test('equivalent object keys, host enumeration and capability ordering remain eligible', async () => {
  const { state, options } = fixture();
  state.hosts.entries[0].capabilities.push('extra-capability');
  // Opaque identities remain distinct even when locale collation equates them.
  state.hosts.entries[0].runIdentity = 'caf\u00e9';
  state.hosts.entries[1].runIdentity = 'cafe\u0301';
  const reverseKeys = value => Object.fromEntries(Object.entries(value).reverse());
  let candidates = 0, currents = 0, hosts = 0;
  options.readCandidate = () => {
    if (++candidates === 1) return state.candidate;
    const candidate = structuredClone(state.candidate);
    candidate.manifest.files = reverseKeys(candidate.manifest.files);
    candidate.manifest = reverseKeys(candidate.manifest);
    return reverseKeys(candidate);
  };
  options.readCurrent = () => ++currents === 1 ? state.current : reverseKeys(state.current);
  options.readHosts = () => {
    if (++hosts === 1) return state.hosts;
    const inventory = structuredClone(state.hosts);
    inventory.entries.reverse();
    for (const host of inventory.entries) host.capabilities.reverse();
    return inventory;
  };
  assert.equal((await collectUpdateObservation(options)).eligible, true);
});

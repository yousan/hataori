import assert from 'node:assert/strict';
import { test } from 'node:test';
import { collectUpdateObservation } from '../src/update-observation.mjs';
import { updateReleaseIdentity } from '../src/update-compatibility.mjs';

// Synthetic application-owned normalized facts; no external output or live probes.
function fixture() {
  const manifest = { format: 1, version: '2.0.0', commit: 'a'.repeat(40), platform: 'darwin', arch: 'arm64',
    schema: 12, control_protocol: '4.7', host_capability: 'input-batch-v1',
    files: { hataori: 'b'.repeat(64), 'hataori-desktop-transport': 'c'.repeat(64) } };
  const hosts = { complete: true, entries: ['live', 'detached'].map(runIdentity => ({ runIdentity,
    releaseIdentity: `release-${runIdentity}`, controlProtocol: '4.7', capabilities: ['input-batch-v1'],
    daemonPresent: runIdentity === 'live' })) };
  const calls = { hosts: 0, database: 0, probed: [] };
  const options = {
    maxHosts: 2,
    readGeneration: () => 7,
    readCandidate: () => ({ manifest, verifiedIdentity: updateReleaseIdentity(manifest),
      appVersion: '2.0.0', daemonVersion: '2.0.0' }),
    readCurrent: () => ({ selectionIdentity: 'current', appVersion: '1.0.0', daemonVersion: '1.0.0',
      platform: 'darwin', arch: 'arm64', controlProtocol: '4.7', database: { schema: 11 } }),
    readHosts: () => { calls.hosts++; return hosts; },
    probeDatabase: ({ candidateIdentity, current }) => {
      calls.database++;
      return { candidateIdentity, schema: current.database.schema, compatible: true };
    },
    probeHost: ({ candidateIdentity, host }) => {
      calls.probed.push(host.runIdentity);
      return { candidateIdentity, runIdentity: host.runIdentity, releaseIdentity: host.releaseIdentity, compatible: true };
    },
  };
  return { hosts, options, calls };
}

function countedInventory(length, complete = true) {
  const reads = { slots: 0, properties: 0, extra: 0 };
  const entry = { get runIdentity() { reads.properties++; return 'private-host-marker'; } };
  const entries = Array.from({ length }, () => entry);
  Object.defineProperty(entries, 0, { enumerable: true, get() { reads.slots++; return entry; } });
  const inventory = { complete, entries,
    get extra() { reads.extra++; return 'private-inventory-marker'; } };
  return { inventory, reads };
}

for (const phase of ['initial', 'final']) {
  for (const kind of ['oversized', 'incomplete', 'non-array', 'missing']) {
    test(`${phase} ${kind} host inventory is refused before cloning or traversing entries`, async () => {
      const { hosts, options, calls } = fixture();
      const { inventory, reads } = countedInventory(kind === 'oversized' ? 3 : 2, kind !== 'incomplete');
      if (kind === 'non-array') inventory.entries = { get 0() { reads.slots++; return {}; }, length: 2 };
      if (kind === 'missing') delete inventory.entries;
      options.readHosts = () => (++calls.hosts === 1 && phase === 'final' ? hosts : inventory);
      const result = await collectUpdateObservation(options);
      assert.deepEqual(result, { eligible: false,
        reason: phase === 'initial' ? 'hosts_unknown' : 'hosts_changed', observation: null });
      assert.deepEqual(reads, { slots: 0, properties: 0, extra: 0 });
      assert.equal(calls.hosts, phase === 'initial' ? 1 : 2);
      assert.equal(calls.database, phase === 'initial' ? 0 : 1);
      assert.deepEqual(calls.probed, phase === 'initial' ? [] : ['live', 'detached']);
    });
  }
}

test('complete inventories at maxHosts preserve compatibility, detached hosts and owned frozen proofs', async () => {
  const { hosts, options, calls } = fixture();
  let reads = 0;
  const original = hosts.entries[0];
  Object.defineProperty(hosts.entries, 0, { enumerable: true, get() { reads++; return original; } });
  const result = await collectUpdateObservation(options);
  assert.equal(result.eligible, true);
  assert.equal(reads, 2);
  assert.deepEqual(calls, { hosts: 2, database: 1, probed: ['live', 'detached'] });
  assert.equal(result.observation.current.hosts.entries[1].daemonPresent, false);
  assert.ok(Object.isFrozen(result.observation.current.hosts.entries[0].compatibility));
  original.releaseIdentity = 'changed-after-observation';
  assert.equal(result.observation.current.hosts.entries[0].releaseIdentity, 'release-live');
});

for (const phase of ['initial', 'final']) {
  test(`${phase} cancelled oversized inventory yields no observation or entry reads`, async () => {
    const { hosts, options, calls } = fixture();
    const { inventory, reads } = countedInventory(3);
    const controller = new AbortController();
    options.signal = controller.signal;
    options.readHosts = () => {
      if (++calls.hosts === 1 && phase === 'final') return hosts;
      controller.abort('private-cancellation-marker');
      return inventory;
    };
    assert.deepEqual(await collectUpdateObservation(options), { eligible: false, reason: 'cancelled', observation: null });
    assert.deepEqual(reads, { slots: 0, properties: 0, extra: 0 });
    assert.deepEqual(calls.probed, phase === 'initial' ? [] : ['live', 'detached']);
  });
}

test('a changed at-limit final inventory yields no partial proof', async () => {
  const { hosts, options, calls } = fixture();
  options.readHosts = () => {
    if (++calls.hosts === 1) return hosts;
    const changed = structuredClone(hosts);
    changed.entries[1].releaseIdentity = 'private-replacement-marker';
    return changed;
  };
  assert.deepEqual(await collectUpdateObservation(options), { eligible: false, reason: 'hosts_changed', observation: null });
});

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { collectUpdateObservation } from '../src/update-observation.mjs';
import { updateReleaseIdentity } from '../src/update-compatibility.mjs';

// Application-owned normalized facts; no captured service output or live probes.
// Each case below must be refused for its own reason: a missing pre-read guard
// must not pass as some later refusal.
function fixture() {
  const manifest = { format: 1, version: '2.0.0', commit: 'a'.repeat(40), platform: 'darwin', arch: 'arm64',
    schema: 12, control_protocol: '4.7', host_capability: 'input-batch-v1',
    files: { hataori: 'b'.repeat(64), 'hataori-desktop-transport': 'c'.repeat(64) } };
  const candidate = { manifest, verifiedIdentity: updateReleaseIdentity(manifest), appVersion: '2.0.0', daemonVersion: '2.0.0' };
  const state = { generation: 7, candidate,
    current: { selectionIdentity: 'exact-current-build', appVersion: '1.0.0', daemonVersion: '1.0.0',
      platform: 'darwin', arch: 'arm64', controlProtocol: '4.7', database: { schema: 11 } },
    hosts: { complete: true, entries: ['live', 'detached'].map(runIdentity => ({ runIdentity,
      releaseIdentity: `release-${runIdentity}`, controlProtocol: '4.7', capabilities: ['input-batch-v1'] })) } };
  const options = {
    readGeneration: () => state.generation, readCandidate: () => state.candidate,
    readCurrent: () => state.current, readHosts: () => state.hosts,
    probeDatabase: ({ candidateIdentity, current }) => ({ candidateIdentity, schema: current.database.schema, compatible: true }),
    probeHost: ({ candidateIdentity, host }) =>
      ({ candidateIdentity, runIdentity: host.runIdentity, releaseIdentity: host.releaseIdentity, compatible: true }),
  };
  return { state, options };
}

test('the unchanged fixture is eligible', async () => {
  assert.equal((await collectUpdateObservation(fixture().options)).eligible, true);
});

const refusals = [
  ['unknown generation', f => { f.state.generation = null; }, 'generation_unknown'],
  ['unverified candidate', f => { f.state.candidate.verifiedIdentity = 'other'; }, 'verification_unknown'],
  ['unknown selection', f => { delete f.state.current.selectionIdentity; }, 'selection_unknown'],
  ['invalid bound', f => { f.options.maxHosts = Infinity; }, 'bounds_invalid'],
  // These four are refused by decideUpdateCompatibility after every read.
  ['stale database proof', f => {
    f.options.probeDatabase = () => ({ candidateIdentity: 'other', schema: 11, compatible: true });
  }, 'database_identity_mismatch'],
  ['wrong host proof', f => {
    f.options.probeHost = ({ candidateIdentity, host }) =>
      ({ candidateIdentity, runIdentity: 'other', releaseIdentity: host.releaseIdentity, compatible: true });
  }, 'host_compatibility_mismatch'],
  ['duplicate host', f => { f.state.hosts.entries.push(f.state.hosts.entries[0]); }, 'host_identity_unknown'],
  ['incompatible capability', f => { f.state.hosts.entries[1].capabilities = []; }, 'host_capability_mismatch'],
];
for (const [name, change, reason] of refusals) test(`refuses ${name} as ${reason}`, async () => {
  const f = fixture();
  change(f);
  assert.deepEqual(await collectUpdateObservation(f.options), { eligible: false, reason, observation: null });
});

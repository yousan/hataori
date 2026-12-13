import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { decideUpdateCompatibility, updateReleaseIdentity } from '../src/update-compatibility.mjs';

// Normalized authoritative facts, not captured service output or signature proof.
function facts() {
  const manifest = { format: 1, version: '2.0.0', commit: 'a'.repeat(40), platform: 'darwin', arch: 'arm64',
    schema: 12, control_protocol: '4.7', host_capability: 'input-batch-v1',
    files: { hataori: 'b'.repeat(64), 'hataori-desktop-transport': 'c'.repeat(64) } };
  const identity = updateReleaseIdentity(manifest);
  const host = (runIdentity, releaseIdentity) => ({ runIdentity, releaseIdentity, controlProtocol: '4.7',
    capabilities: ['input-batch-v1'], compatibility: { candidateIdentity: identity, runIdentity, releaseIdentity, compatible: true } });
  return { candidate: { manifest, verifiedIdentity: identity, appVersion: '2.0.0', daemonVersion: '2.0.0' },
    current: { appVersion: '1.0.0', daemonVersion: '1.0.0', platform: 'darwin', arch: 'arm64', controlProtocol: '4.7',
      database: { schema: 11, compatibility: { schema: 11, candidateIdentity: identity, compatible: true } },
      hosts: { complete: true, entries: [host('run-a', 'release-1'), host('run-b', 'release-2')] } } };
}

const cases = [
  ['missing manifest', f => { delete f.candidate.manifest; }, 'release_unknown'],
  ['malformed manifest', f => { f.candidate.manifest.files.hataori = 'unknown'; }, 'release_unknown'],
  ['files key containing both executable names', f => {
    f.candidate.manifest.files = { 'hataori,hataori-desktop-transport': 'b'.repeat(64) };
  }, 'release_unknown'],
  ['missing verification', f => { delete f.candidate.verifiedIdentity; }, 'verification_unknown'],
  ['changed commit', f => { f.candidate.manifest.commit = 'd'.repeat(40); }, 'verification_mismatch'],
  ['same version different executable', f => { f.candidate.manifest.files.hataori = 'd'.repeat(64); }, 'verification_mismatch'],
  ['stale verification with fresh compatibility proofs', f => {
    f.candidate.manifest.files.hataori = 'd'.repeat(64);
    const identity = updateReleaseIdentity(f.candidate.manifest);
    f.current.database.compatibility.candidateIdentity = identity;
    for (const host of f.current.hosts.entries) host.compatibility.candidateIdentity = identity;
  }, 'verification_mismatch'],
  ['unknown candidate app', f => { delete f.candidate.appVersion; }, 'version_unknown'],
  ['unknown candidate daemon', f => { delete f.candidate.daemonVersion; }, 'version_unknown'],
  ['unknown running app', f => { delete f.current.appVersion; }, 'version_unknown'],
  ['unknown running daemon', f => { delete f.current.daemonVersion; }, 'version_unknown'],
  ['candidate app mismatch', f => { f.candidate.appVersion = '3.0.0'; }, 'version_mismatch'],
  ['candidate daemon mismatch', f => { f.candidate.daemonVersion = '3.0.0'; }, 'version_mismatch'],
  ['running app daemon mismatch', f => { f.current.daemonVersion = '0.9.0'; }, 'version_mismatch'],
  ['platform unknown', f => { delete f.current.platform; }, 'platform_unknown'],
  ['architecture unknown', f => { delete f.current.arch; }, 'platform_unknown'],
  ['platform mismatch', f => { f.current.platform = 'linux'; }, 'platform_mismatch'],
  ['architecture mismatch', f => { f.current.arch = 'x64'; }, 'platform_mismatch'],
  ['protocol unknown', f => { f.current.controlProtocol = null; }, 'protocol_unknown'],
  ['protocol mismatch', f => { f.current.controlProtocol = '5.0'; }, 'protocol_mismatch'],
  ['database unknown', f => { delete f.current.database; }, 'database_unknown'],
  ['database compatibility unknown', f => { delete f.current.database.compatibility.compatible; }, 'database_unknown'],
  ['database proof for other release', f => { f.current.database.compatibility.candidateIdentity = 'other'; }, 'database_identity_mismatch'],
  ['database migrated since proof', f => { f.current.database.schema++; }, 'database_identity_mismatch'],
  ['migrated schema incompatible', f => { f.current.database.compatibility.compatible = false; }, 'database_incompatible'],
  ['incomplete host inventory', f => { f.current.hosts.complete = false; }, 'hosts_unknown'],
  ['host inventory missing', f => { delete f.current.hosts.entries; }, 'hosts_unknown'],
  ['host run unknown', f => { delete f.current.hosts.entries[1].runIdentity; }, 'host_identity_unknown'],
  ['host release unknown', f => { delete f.current.hosts.entries[1].releaseIdentity; }, 'host_identity_unknown'],
  ['duplicate host run', f => { f.current.hosts.entries.push(f.current.hosts.entries[0]); }, 'host_identity_unknown'],
  ['host protocol unknown', f => { delete f.current.hosts.entries[1].controlProtocol; }, 'host_protocol_unknown'],
  ['mixed host protocol mismatch', f => { f.current.hosts.entries[1].controlProtocol = '3.0'; }, 'host_protocol_mismatch'],
  ['host capability unknown', f => { delete f.current.hosts.entries[1].capabilities; }, 'host_capability_unknown'],
  ['host capability mismatch', f => { f.current.hosts.entries[1].capabilities = []; }, 'host_capability_mismatch'],
  ['host compatibility unknown', f => { delete f.current.hosts.entries[1].compatibility; }, 'host_compatibility_unknown'],
  ['host proof for other candidate', f => { f.current.hosts.entries[1].compatibility.candidateIdentity = 'other'; }, 'host_compatibility_mismatch'],
  ['host replaced since proof', f => { f.current.hosts.entries[1].runIdentity = 'replacement'; }, 'host_compatibility_mismatch'],
  ['host executable changed', f => { f.current.hosts.entries[1].releaseIdentity = 'replacement'; }, 'host_compatibility_mismatch'],
  ['mixed host incompatible', f => { f.current.hosts.entries[1].compatibility.compatible = false; }, 'host_incompatible'],
];

for (const [name, edit, reason] of cases) test(name, () => {
  const input = facts(); edit(input);
  assert.deepEqual(decideUpdateCompatibility(input), { eligible: false, reason });
});

test('matching verified candidate and mixed compatible live hosts are eligible advice only', () => {
  const input = facts(), before = structuredClone(input);
  assert.deepEqual(decideUpdateCompatibility(input), { eligible: true, reason: 'compatible' });
  assert.deepEqual(input, before);
  input.current.hosts.entries = [];
  assert.equal(decideUpdateCompatibility(input).eligible, true);
  assert.equal(decideUpdateCompatibility().eligible, false);
});

test('rollback needs fresh explicit database and every host compatibility fact', () => {
  const input = facts();
  input.candidate.manifest.version = '0.9.0';
  input.candidate.appVersion = input.candidate.daemonVersion = '0.9.0';
  assert.equal(decideUpdateCompatibility(input).reason, 'verification_mismatch');
  const identity = updateReleaseIdentity(input.candidate.manifest);
  input.candidate.verifiedIdentity = identity;
  assert.equal(decideUpdateCompatibility(input).reason, 'database_identity_mismatch');
  input.current.database.compatibility.candidateIdentity = identity;
  assert.equal(decideUpdateCompatibility(input).reason, 'host_compatibility_mismatch');
  for (const host of input.current.hosts.entries) host.compatibility.candidateIdentity = identity;
  assert.equal(decideUpdateCompatibility(input).eligible, true);
  input.current.database.compatibility.compatible = false;
  assert.equal(decideUpdateCompatibility(input).reason, 'database_incompatible');
});

test('release identity includes all compatibility facts and is independent of file key order', () => {
  const manifest = facts().candidate.manifest;
  const identity = updateReleaseIdentity(manifest);
  for (const [key, value] of Object.entries({ version: '3.0.0', commit: 'd'.repeat(40), platform: 'linux', arch: 'x64',
    schema: 13, control_protocol: '5.0', host_capability: 'next-capability' })) {
    assert.notEqual(updateReleaseIdentity({ ...manifest, [key]: value }), identity, key);
  }
  assert.notEqual(updateReleaseIdentity({ ...manifest, files: { ...manifest.files, 'hataori-desktop-transport': 'd'.repeat(64) } }), identity);
  assert.equal(updateReleaseIdentity({ ...manifest, files: Object.fromEntries(Object.entries(manifest.files).reverse()) }), identity);
});

test('release identity needs exactly the two executable digests as own keys', () => {
  const manifest = facts().candidate.manifest;
  const digests = { hataori: 'b'.repeat(64), 'hataori-desktop-transport': 'c'.repeat(64) };
  for (const files of [
    { 'hataori,hataori-desktop-transport': 'b'.repeat(64) },
    { 'hataori,hataori-desktop-transport': 'e'.repeat(64) },
    { hataori: digests.hataori },
    { ...digests, extra: 'd'.repeat(64) },
    { ...digests, hataori: 'B'.repeat(64) },
    Object.assign(Object.create({ hataori: digests.hataori }), { 'hataori-desktop-transport': digests['hataori-desktop-transport'] }),
    Object.defineProperty({ ...digests }, 'hidden', { value: 'd'.repeat(64), enumerable: false }),
    [digests.hataori, digests['hataori-desktop-transport']],
    null,
  ]) assert.equal(updateReleaseIdentity({ ...manifest, files }), null, JSON.stringify(files));
  assert.notEqual(updateReleaseIdentity({ ...manifest, files: digests }), null);
});

test('removing refusal guards is caught by the negative cases', async () => {
  const source = await readFile(new URL('../src/update-compatibility.mjs', import.meta.url), 'utf8');
  const guards = [
    ['verification_mismatch', 'stale verification with fresh compatibility proofs'],
    ['version_mismatch', 'running app daemon mismatch'],
    ['platform_mismatch', 'architecture mismatch'],
    ['protocol_mismatch', 'protocol mismatch'],
    ['database_identity_mismatch', 'database migrated since proof'],
    ['database_incompatible', 'migrated schema incompatible'],
    ['hosts_unknown', 'incomplete host inventory'],
    ['host_identity_unknown', 'host release unknown'],
    ['host_protocol_mismatch', 'mixed host protocol mismatch'],
    ['host_capability_mismatch', 'host capability mismatch'],
    ['host_compatibility_mismatch', 'host proof for other candidate'],
    ['host_incompatible', 'mixed host incompatible'],
  ];
  for (const [reason, name] of guards) {
    const refusal = source.indexOf(`return refuse('${reason}');`);
    assert.ok(refusal >= 0, reason);
    const start = source.lastIndexOf('if (', refusal);
    const end = source.indexOf(';', refusal) + 1;
    // Remove the whole condition and refusal; subsequent guards still execute.
    const changed = source.slice(0, start) + source.slice(end);
    assert.notEqual(changed, source, reason);
    const mutant = await import(`data:text/javascript;base64,${Buffer.from(changed).toString('base64')}`);
    const input = facts(), [, edit] = cases.find(([label]) => label === name); edit(input);
    assert.throws(() => assert.deepEqual(mutant.decideUpdateCompatibility(input), { eligible: false, reason }), assert.AssertionError, reason);
  }
});

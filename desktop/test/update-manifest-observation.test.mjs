import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { decodeUpdateManifest, UPDATE_MANIFEST_MAX_BYTES } from '../src/update-manifest.mjs';
import { collectUpdateObservation } from '../src/update-observation.mjs';
import { updateReleaseIdentity } from '../src/update-compatibility.mjs';

const runs = ['running', 'detached'];

// Bytes in the layout desktop/scripts/package.mjs writes desktop-manifest.json:
// files before the daemon metadata, two-space indentation and a final newline.
// Generated local identities: no captured release, signature or executable.
function manifestBytes({ version = '1.4.2', commit = 'a'.repeat(40), arch = 'arm64', files = {} } = {}) {
  const manifest = { format: 1, version, commit, platform: 'darwin', arch,
    files: { hataori: 'b'.repeat(64), 'hataori-desktop-transport': 'c'.repeat(64), ...files } };
  Object.assign(manifest, { schema: 9, control_protocol: '4.8', host_capability: 'input-batch-v1' });
  return Buffer.from(JSON.stringify(manifest, null, 2) + '\n');
}

// Test callbacks supply normalized facts only. verifiedIdentity stands for an
// authoritative caller's verification of these exact bytes, and the probes
// return candidate-bound receipts; neither is real signature or runtime probe
// evidence, and nothing here executes a candidate. state.replay substitutes a
// receipt recorded for an earlier candidate for the probe's fresh answer.
function compose({ arch = 'arm64' } = {}) {
  const bytes = manifestBytes({ arch });
  const decoded = decodeUpdateManifest(bytes);
  const state = { generation: 3, bytes, verifiedIdentity: updateReleaseIdentity(decoded),
    reported: { appVersion: decoded.version, daemonVersion: decoded.version },
    current: { selectionIdentity: 'exact-current-build', appVersion: '1.4.1', daemonVersion: '1.4.1',
      platform: 'darwin', arch, controlProtocol: '4.8', database: { schema: 9 } },
    hosts: { complete: true, entries: runs.map(runIdentity => ({ runIdentity, releaseIdentity: `release-${runIdentity}`,
      controlProtocol: '4.8', capabilities: ['input-batch-v1'], daemonPresent: runIdentity === 'running' })) },
    replay: { database: null, hosts: {} } };
  const seen = { decoded: 0, database: [], hosts: [] };
  const options = {
    readGeneration: () => state.generation,
    // Decode the raw bytes on every read, so the final recheck sees the bytes
    // as they are then. Malformed bytes throw here, before any probe.
    readCandidate: () => {
      const manifest = decodeUpdateManifest(state.bytes);
      seen.decoded++;
      return { manifest, verifiedIdentity: state.verifiedIdentity, ...state.reported };
    },
    readCurrent: () => state.current,
    readHosts: () => state.hosts,
    probeDatabase: ({ candidateIdentity, candidate, current }) => {
      seen.database.push({ candidateIdentity, manifest: candidate.manifest });
      return { candidateIdentity: state.replay.database ?? candidateIdentity, schema: current.database.schema, compatible: true };
    },
    probeHost: ({ candidateIdentity, candidate, host }) => {
      seen.hosts.push({ candidateIdentity, runIdentity: host.runIdentity, manifest: candidate.manifest });
      return { candidateIdentity: state.replay.hosts[host.runIdentity] ?? candidateIdentity,
        runIdentity: host.runIdentity, releaseIdentity: host.releaseIdentity, compatible: true };
    },
  };
  return { state, options, seen };
}

const refusal = reason => ({ eligible: false, reason, observation: null });

for (const arch of ['arm64', 'x64']) test(`decoded ${arch} manifest bytes bind verification, database and every host proof`, async () => {
  const f = compose({ arch });
  const decoded = decodeUpdateManifest(f.state.bytes);
  const raw = JSON.parse(f.state.bytes.toString('utf8'));
  const identity = updateReleaseIdentity(decoded);
  // The identity names exactly the release fields carried by these bytes.
  assert.deepEqual(JSON.parse(identity), [raw.format, raw.version, raw.commit, raw.platform, raw.arch, raw.schema,
    raw.control_protocol, raw.host_capability, raw.files.hataori, raw.files['hataori-desktop-transport']]);
  const result = await collectUpdateObservation(f.options);
  assert.equal(result.eligible, true);
  assert.equal(result.reason, 'compatible');
  const { candidate, current } = result.observation;
  assert.deepEqual(candidate.manifest, decoded);
  assert.equal(candidate.verifiedIdentity, identity);
  assert.equal(current.database.compatibility.candidateIdentity, identity);
  assert.deepEqual(current.hosts.entries.map(host => [host.runIdentity, host.daemonPresent, host.compatibility.candidateIdentity]),
    [['running', true, identity], ['detached', false, identity]]);
  assert.deepEqual(f.seen.database.map(call => call.candidateIdentity), [identity]);
  assert.deepEqual(f.seen.hosts.map(call => [call.runIdentity, call.candidateIdentity]), runs.map(run => [run, identity]));
  for (const call of [...f.seen.database, ...f.seen.hosts]) assert.deepEqual(call.manifest, decoded);
  assert.equal(f.seen.decoded, 2, 'first read and final recheck both decode the bytes');
});

// Each change yields a different, self-consistent, decodable candidate.
const fields = {
  version: { version: '1.4.3' },
  commit: { commit: 'd'.repeat(40) },
  arch: { arch: 'x64' },
  'hataori digest': { files: { hataori: 'e'.repeat(64) } },
  'hataori-desktop-transport digest': { files: { 'hataori-desktop-transport': 'f'.repeat(64) } },
};
// Which receipts from the earlier candidate are retained; the others are fresh.
const stages = {
  fresh: { stale: [], result: { eligible: true, reason: 'compatible' } },
  all: { stale: ['verification', 'database', ...runs], result: refusal('verification_unknown') },
  verification: { stale: ['verification'], result: refusal('verification_unknown') },
  database: { stale: ['database'], result: refusal('database_identity_mismatch') },
  running: { stale: ['running'], result: refusal('host_compatibility_mismatch') },
  detached: { stale: ['detached'], result: refusal('host_compatibility_mismatch') },
};
const staleName = (field, stage) => `changed ${field} with ${stage} receipts: ${stages[stage].result.reason}`;

async function staleReceipts(field, stage, collect = collectUpdateObservation) {
  const f = compose();
  const first = await collect(f.options);
  assert.equal(first.eligible, true);
  const old = { verification: first.observation.candidate.verifiedIdentity,
    database: first.observation.current.database.compatibility.candidateIdentity,
    ...Object.fromEntries(first.observation.current.hosts.entries.map(host => [host.runIdentity, host.compatibility.candidateIdentity])) };
  f.state.bytes = manifestBytes(fields[field]);
  f.state.generation++;
  const decoded = decodeUpdateManifest(f.state.bytes), identity = updateReleaseIdentity(decoded);
  assert.notEqual(identity, old.verification);
  // Every other fact agrees with the new candidate, so only a stale receipt can refuse it.
  f.state.reported = { appVersion: decoded.version, daemonVersion: decoded.version };
  f.state.current = { ...f.state.current, arch: decoded.arch };
  const { stale, result: expected } = stages[stage];
  f.state.verifiedIdentity = stale.includes('verification') ? old.verification : identity;
  if (stale.includes('database')) f.state.replay.database = old.database;
  for (const run of runs) if (stale.includes(run)) f.state.replay.hosts[run] = old[run];
  f.seen.database.length = 0;
  f.seen.hosts.length = 0;
  const result = await collect(f.options);
  if (expected.eligible) {
    assert.equal(result.eligible, true);
    assert.equal(result.observation.candidate.verifiedIdentity, identity);
    assert.deepEqual(result.observation.candidate.manifest, decoded);
  } else {
    assert.deepEqual(result, expected);
  }
  if (stale.includes('verification')) assert.deepEqual([f.seen.database.length, f.seen.hosts.length], [0, 0], 'stale verification reaches no probe');
}

for (const field of Object.keys(fields)) {
  for (const stage of Object.keys(stages)) test(staleName(field, stage), () => staleReceipts(field, stage));
}

const valid = manifestBytes().toString('utf8');
const malformed = {
  'duplicate digest member': valid.replace('"hataori": ', `"hataori": "${'e'.repeat(64)}",\n    "hataori": `),
  'escaped duplicate digest member': valid.replace('"hataori": ', `"hataori": "${'e'.repeat(64)}",\n    "hataor\\u0069": `),
  'unknown member': valid.replace('"format": 1,', '"format": 1,\n  "signature": "trusted",'),
  'non-darwin platform': valid.replace('"platform": "darwin"', '"platform": "linux"'),
  'fractional schema': valid.replace('"schema": 9', '"schema": 9.0'),
  'uppercase digest': valid.replace('b'.repeat(64), 'B'.repeat(64)),
  'trailing value': valid + '{}',
  truncated: valid.slice(0, -3),
  'byte-order mark': Buffer.concat([Buffer.from([0xef, 0xbb, 0xbf]), Buffer.from(valid)]),
  'invalid UTF-8': Buffer.from(valid.replace('a'.repeat(40), 'a'.repeat(39) + '\0')).map(byte => byte === 0 ? 0xff : byte),
  oversized: valid + ' '.repeat(UPDATE_MANIFEST_MAX_BYTES),
};
for (const [name, input] of Object.entries(malformed)) test(`malformed manifest bytes never reach compatibility probes: ${name}`, async () => {
  const bytes = Buffer.from(input);
  assert.notDeepEqual(bytes, manifestBytes());
  assert.throws(() => decodeUpdateManifest(bytes));
  const f = compose();
  f.state.bytes = bytes;
  assert.deepEqual(await collectUpdateObservation(f.options), refusal('observation_failed'));
  assert.deepEqual([f.seen.decoded, f.seen.database.length, f.seen.hosts.length], [0, 0, 0]);
});

const during = [
  ['candidate digest', f => { f.state.bytes = manifestBytes(fields['hataori digest']); }, 'candidate_changed'],
  ['candidate commit with a generation advance', f => { f.state.bytes = manifestBytes(fields.commit); f.state.generation++; }, 'generation_changed'],
  ['candidate bytes to malformed bytes', f => { f.state.bytes = Buffer.from(malformed['duplicate digest member']); }, 'observation_failed'],
  ['verification receipt', f => { f.state.verifiedIdentity = updateReleaseIdentity(decodeUpdateManifest(manifestBytes(fields.version))); }, 'candidate_changed'],
  ['generation', f => { f.state.generation++; }, 'generation_changed'],
  ['selection', f => { f.state.current = { ...f.state.current, selectionIdentity: 'replacement' }; }, 'selection_changed'],
  ['database schema', f => { f.state.current = { ...f.state.current, database: { schema: 10 } }; }, 'selection_changed'],
  ['detached host starting', f => { f.state.hosts.entries[1].daemonPresent = true; }, 'hosts_changed'],
  ['detached host release', f => { f.state.hosts.entries[1].releaseIdentity = 'release-replaced'; }, 'hosts_changed'],
  ['host leaving', f => { f.state.hosts.entries.pop(); }, 'hosts_changed'],
  ['detached host arriving', f => { f.state.hosts.entries.push({ ...f.state.hosts.entries[1], runIdentity: 'arrived' }); }, 'hosts_changed'],
];
for (const [name, change, reason] of during) {
  for (const probe of ['probeDatabase', 'probeHost']) test(`${name} change during ${probe} returns no eligible observation`, async () => {
    const f = compose(), original = f.options[probe];
    let changed = false;
    f.options[probe] = context => {
      if (!changed && (probe === 'probeDatabase' || context.host.runIdentity === 'detached')) { change(f); changed = true; }
      return original(context);
    };
    assert.deepEqual(await collectUpdateObservation(f.options), refusal(reason));
    assert.equal(changed, true);
  });
}

// [callback, which call aborts, probes expected before the abort]
const cancellations = [
  ['readCandidate', 1, 0], ['probeDatabase', 1, 1], ['probeHost', 1, 2], ['probeHost', 2, 3],
  ['readCandidate', 2, 3], ['readHosts', 2, 3], ['readGeneration', 2, 3],
];
for (const [key, call, probes] of cancellations) {
  for (const settle of ['returns', 'never settles']) test(`cancellation at ${key} call ${call} (${settle}) returns no eligible observation`, async () => {
    const f = compose(), controller = new AbortController(), original = f.options[key];
    f.options.signal = controller.signal;
    let calls = 0;
    f.options[key] = context => {
      if (++calls !== call) return original(context);
      const value = original(context);
      controller.abort();
      return settle === 'returns' ? value : new Promise(() => {});
    };
    assert.deepEqual(await collectUpdateObservation(f.options), refusal('cancelled'));
    assert.equal(f.seen.database.length + f.seen.hosts.length, probes, 'no probe after cancellation');
  });
}

// Behavioral negative controls: the production modules with one identity
// binding removed still load and run, and the named composed tests must fail.
const source = name => readFile(new URL(`../src/${name}`, import.meta.url), 'utf8');
const moduleURL = text => `data:text/javascript;base64,${Buffer.from(text).toString('base64')}`;
async function mutantCollector(edits = []) {
  const files = { 'update-compatibility.mjs': await source('update-compatibility.mjs'),
    'update-observation.mjs': await source('update-observation.mjs') };
  for (const [name, from, to] of edits) {
    assert.equal(files[name].split(from).length, 2, `locate exactly one binding in ${name}: ${from}`);
    files[name] = files[name].replace(from, to);
  }
  const link = "from './update-compatibility.mjs';";
  assert.equal(files['update-observation.mjs'].split(link).length, 2);
  const observation = files['update-observation.mjs'].replace(link, `from '${moduleURL(files['update-compatibility.mjs'])}';`);
  return (await import(moduleURL(observation))).collectUpdateObservation;
}

const mutations = {
  'verified identity binding': { stages: ['verification'], edits: [
    ['update-compatibility.mjs', "  if (candidate.verifiedIdentity !== identity) return refuse('verification_mismatch');\n", ''],
    ['update-observation.mjs', ' || candidate?.verifiedIdentity !== candidateIdentity', ''],
  ] },
  'database proof binding': { stages: ['database'], edits: [
    ['update-compatibility.mjs', 'database.compatibility.candidateIdentity !== identity || ', ''],
  ] },
  'host proof binding': { stages: runs, edits: [
    ['update-compatibility.mjs', 'proof.candidateIdentity !== identity || ', ''],
  ] },
};

test('negative control: the unmutated loaded modules pass every named stale-receipt test', async () => {
  const collect = await mutantCollector();
  for (const field of Object.keys(fields)) {
    for (const stage of Object.keys(stages)) await staleReceipts(field, stage, collect);
  }
});

for (const [binding, { stages: named, edits }] of Object.entries(mutations)) {
  test(`negative control: removing the ${binding} fails the named stale-receipt tests`, async () => {
    const collect = await mutantCollector(edits);
    for (const field of Object.keys(fields)) {
      for (const stage of named) {
        await assert.rejects(staleReceipts(field, stage, collect), assert.AssertionError, staleName(field, stage));
      }
      // Fresh receipts stay eligible, so the mutant is behavioral, not broken.
      await staleReceipts(field, 'fresh', collect);
    }
  });
}

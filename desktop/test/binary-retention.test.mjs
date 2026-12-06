import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { planBinaryRetention } from '../src/binary-retention.mjs';

// Supplied normalized inventory, not parsed process or service output.
function facts() {
  const reference = (identity, releaseIdentity) => ({ identity, releaseIdentity, resolution: 'exact', generation: 7 });
  return { generation: 7, observedGeneration: 7, complete: true,
    releases: ['current', 'candidate', 'old-live', 'detached', 'hook-only', 'unused', 'old-live-other-build']
      .map(identity => ({ identity, resolution: 'exact' })),
    currentRelease: 'current', candidateRelease: 'candidate',
    hosts: [reference('run-a', 'old-live'), { ...reference('run-b', 'detached'), daemonPresent: false }],
    hooks: [reference('hook-a', 'hook-only')] };
}

const retained = ['candidate', 'current', 'detached', 'hook-only', 'old-live'];
const cases = [
  ['unknown generation', f => { delete f.generation; }, 'generation_unknown'],
  ['unknown end generation', f => { delete f.observedGeneration; }, 'generation_unknown'],
  ['reference arrived during collection', f => { f.observedGeneration++; }, 'generation_changed'],
  ['incomplete inventory', f => { f.complete = false; }, 'inventory_incomplete'],
  ['release inventory missing', f => { delete f.releases; }, 'inventory_incomplete'],
  ['host inventory missing', f => { delete f.hosts; }, 'inventory_incomplete'],
  ['hook inventory missing', f => { delete f.hooks; }, 'inventory_incomplete'],
  ['release identity unknown', f => { delete f.releases[0].identity; }, 'release_unresolved'],
  ['release observation unresolved', f => { f.releases[0].resolution = 'unknown'; }, 'release_unresolved'],
  ['release alias unresolved', f => { f.releases[0].resolution = 'alias'; }, 'release_unresolved'],
  ['release observation stale', f => { f.releases[0].resolution = 'stale'; }, 'release_unresolved'],
  ['duplicate release observation', f => { f.releases.push(f.releases[0]); }, 'release_ambiguous'],
  ['current unknown', f => { delete f.currentRelease; }, 'selected_release_unknown'],
  ['candidate unknown', f => { delete f.candidateRelease; }, 'selected_release_unknown'],
  ['selected release absent from inventory', f => { f.currentRelease = 'missing'; }, 'selected_release_unknown'],
  ['host run unknown', f => { delete f.hosts[0].identity; }, 'reference_unresolved'],
  ['hook identity unknown', f => { delete f.hooks[0].identity; }, 'reference_unresolved'],
  ['host release unknown', f => { delete f.hosts[0].releaseIdentity; }, 'reference_unresolved'],
  ['hook release unknown', f => { delete f.hooks[0].releaseIdentity; }, 'reference_unresolved'],
  ['host unresolved', f => { f.hosts[0].resolution = 'unknown'; }, 'reference_unresolved'],
  ['hook alias unresolved', f => { f.hooks[0].resolution = 'alias'; }, 'reference_unresolved'],
  ['host stale observation', f => { f.hosts[0].resolution = 'stale'; }, 'reference_unresolved'],
  ['host generation stale', f => { f.hosts[0].generation--; }, 'reference_stale'],
  ['hook generation unknown', f => { delete f.hooks[0].generation; }, 'reference_stale'],
  ['reference to unlisted release', f => { f.hosts[0].releaseIdentity = 'unlisted'; }, 'reference_release_unknown'],
  ['host run ambiguous', f => { f.hosts.push({ ...f.hosts[0], releaseIdentity: 'unused' }); }, 'reference_ambiguous'],
  ['hook ambiguous', f => { f.hooks.push({ ...f.hooks[0], releaseIdentity: 'unused' }); }, 'reference_ambiguous'],
];

test('current, candidate, mixed live hosts, daemonless detached hosts and hook-only binaries stay retained', () => {
  const input = facts(), before = structuredClone(input);
  assert.deepEqual(planBinaryRetention(input), { complete: true, reason: 'complete', generation: 7,
    retained, unreferenced: ['old-live-other-build', 'unused'] });
  assert.deepEqual(input, before);
  assert.ok(Object.isFrozen(planBinaryRetention(input).retained));
  assert.ok(!('safeToDelete' in planBinaryRetention(input)));
});

for (const [name, edit, reason] of cases) test(name, () => {
  const input = facts(); edit(input);
  const result = planBinaryRetention(input);
  assert.equal(result.complete, false);
  assert.equal(result.reason, reason);
  assert.deepEqual(result.unreferenced, []);
  // Every known available release is retained when any uncertainty remains.
  for (const release of input.releases ?? []) if (release?.identity) assert.ok(result.retained.includes(release.identity));
});

test('no references and identical current/candidate still produce advice for one complete generation', () => {
  const input = facts(); input.hosts = []; input.hooks = []; input.candidateRelease = input.currentRelease;
  assert.deepEqual(planBinaryRetention(input).retained, ['current']);
  assert.deepEqual(planBinaryRetention(input).unreferenced, ['candidate', 'detached', 'hook-only', 'old-live', 'old-live-other-build', 'unused']);
  assert.equal(planBinaryRetention().complete, false);
  assert.equal(planBinaryRetention(null).complete, false);
});

test('exact release identity wins over equal PIDs, path prefixes and same-version labels', () => {
  const input = facts();
  input.hosts[0].pid = input.hosts[1].pid = 42;
  input.hosts[0].path = 'bin/1.0.0/hataori'; input.hosts[1].path = 'bin/1.0.0/hataori-other';
  input.releases.forEach(release => { release.version = '1.0.0'; });
  assert.deepEqual(planBinaryRetention(input).retained, retained);
  input.hosts[0].releaseIdentity = 'old-live-other-build';
  const result = planBinaryRetention(input);
  assert.ok(result.retained.includes('old-live-other-build'));
  assert.ok(result.unreferenced.includes('old-live'));
});

test('a later reference invalidates previously unreferenced advice and a fresh generation retains it', () => {
  const input = facts(), earlier = planBinaryRetention(input);
  assert.ok(earlier.unreferenced.includes('unused'));
  input.hooks.push({ identity: 'arrived', releaseIdentity: 'unused', resolution: 'exact', generation: 8 });
  input.observedGeneration = 8;
  assert.equal(planBinaryRetention(input).reason, 'generation_changed');
  assert.deepEqual(planBinaryRetention(input).unreferenced, []);
  input.generation = 8;
  for (const ref of [...input.hosts, ...input.hooks]) ref.generation = 8;
  const fresh = planBinaryRetention(input);
  assert.equal(fresh.complete, true);
  assert.ok(fresh.retained.includes('unused'));
  assert.notEqual(fresh.generation, earlier.generation);
});

test('actual retention guard removal is detected', async () => {
  const source = await readFile(new URL('../src/binary-retention.mjs', import.meta.url), 'utf8');
  // Each mutant changes exactly one retention or uncertainty guard. The normal
  // decision must differ, even when another guard also conservatively refuses.
  const mutations = [
    ['current retention', "new Set([currentRelease, candidateRelease])", 'new Set([candidateRelease])', null],
    ['candidate retention', "new Set([currentRelease, candidateRelease])", 'new Set([currentRelease])', null],
    ['host/hook retention', 'retained.add(reference.releaseIdentity);', '', null],
    ...['generation_unknown', 'generation_changed', 'inventory_incomplete', 'release_unresolved', 'release_ambiguous',
      'selected_release_unknown', 'reference_unresolved', 'reference_ambiguous', 'reference_stale', 'reference_release_unknown']
      .map(reason => {
        const refusal = source.indexOf(`return result(false, '${reason}');`);
        assert.ok(refusal >= 0, reason);
        const start = source.lastIndexOf('if (', refusal), end = source.indexOf(';', refusal) + 1;
        return [reason, source.slice(start, end), '', cases.find(([, , expected]) => expected === reason)[1]];
      }),
  ];
  for (const [name, before, after, edit] of mutations) {
    const changed = source.replace(before, after);
    assert.notEqual(changed, source, name);
    const mutant = await import(`data:text/javascript;base64,${Buffer.from(changed).toString('base64')}`);
    const input = facts(); edit?.(input);
    assert.throws(() => assert.deepEqual(mutant.planBinaryRetention(input), planBinaryRetention(input)), assert.AssertionError, name);
  }
});

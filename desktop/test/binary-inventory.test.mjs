import assert from 'node:assert/strict';
import { test } from 'node:test';
import { collectBinaryInventory } from '../src/binary-inventory.mjs';

// Application-owned normalized inventory, not captured service/process output.
function fixture() {
  const ref = (identity, releaseIdentity) => ({ identity, releaseIdentity, resolution: 'exact', generation: 7 });
  const state = { generation: 7, selection: { currentRelease: 'current', candidateRelease: 'candidate', resolution: 'exact' },
    releases: ['current', 'candidate', 'detached', 'hook-only', 'unused'].map(identity => ({ identity, resolution: 'exact' })),
    hosts: [{ ...ref('host-detached', 'detached'), daemonPresent: false, pid: null }],
    hooks: [ref('old-hook', 'hook-only')] };
  const calls = [];
  const reader = key => ({ cursor, limit, generation, signal }) => {
    calls.push({ key, cursor, limit, generation, signal });
    const start = cursor === null ? 0 : Number(cursor);
    const entries = state[key].slice(start, start + limit);
    const end = start + entries.length;
    return { entries, complete: end === state[key].length, nextCursor: end === state[key].length ? null : String(end) };
  };
  const options = { readGeneration: () => state.generation, readSelection: () => state.selection,
    readReleases: reader('releases'), readHosts: reader('hosts'), readHooks: reader('hooks'),
    bounds: { releases: { pageSize: 2 }, hosts: { pageSize: 1 }, hooks: { pageSize: 1 } } };
  return { state, calls, options };
}

test('bounded pages retain detached and hook-only old releases independently of daemon/PID liveness', async () => {
  const { options, calls } = fixture();
  assert.deepEqual(await collectBinaryInventory(options), { complete: true, reason: 'complete', generation: 7,
    retained: ['candidate', 'current', 'detached', 'hook-only'], unreferenced: ['unused'] });
  assert.deepEqual(calls.filter(c => c.key === 'releases').map(c => [c.cursor, c.limit]), [[null, 2], ['2', 2], ['4', 2]]);
  assert.ok(calls.every(c => c.generation === 7));
});

test('a reference arriving during collection invalidates advice until a fresh complete generation', async () => {
  const { state, options } = fixture(), original = options.readHooks;
  let arrived = false;
  options.readHooks = context => {
    if (!arrived) {
      state.hooks.push({ identity: 'arrived', releaseIdentity: 'unused', resolution: 'exact', generation: 8 });
      state.generation = 8;
      arrived = true;
    }
    return original(context);
  };
  const result = await collectBinaryInventory(options);
  assert.equal(result.reason, 'generation_changed');
  assert.equal(result.complete, false);
  assert.deepEqual(result.unreferenced, []);
  options.readHooks = original;
  for (const reference of [...state.hosts, ...state.hooks]) reference.generation = 8;
  const fresh = await collectBinaryInventory(options);
  assert.equal(fresh.complete, true);
  assert.ok(fresh.retained.includes('unused'));
  assert.deepEqual(fresh.unreferenced, []);
});

const cases = [
  ['unknown generation', f => { f.state.generation = null; }],
  ['unknown end generation', f => { let n = 0; f.options.readGeneration = () => ++n === 1 ? 7 : null; }],
  ['selection alias', f => { f.state.selection.resolution = 'alias'; }],
  ['missing selection', f => { f.state.selection.candidateRelease = ''; }],
  ['selected release absent', f => { f.state.selection.candidateRelease = 'unknown'; }],
  ['selection changed', f => { const read = f.options.readHooks; f.options.readHooks = ctx => { f.state.selection.currentRelease = 'unused'; return read(ctx); }; }],
  ['release alias', f => { f.state.releases[0].resolution = 'alias'; }],
  ['duplicate releases', f => { f.state.releases.push(f.state.releases[0]); }],
  ['missing reference identity', f => { delete f.state.hooks[0].identity; }],
  ['unknown host release', f => { f.state.hosts[0].releaseIdentity = 'unknown'; }],
  ['hook alias', f => { f.state.hooks[0].resolution = 'alias'; }],
  ['duplicate hooks', f => { f.state.hooks.push(f.state.hooks[0]); }],
  ['stale reference', f => { f.state.hosts[0].generation = 6; }],
  ['page bound', f => { f.options.bounds.releases.maxPages = 1; }],
  ['entry bound', f => { f.options.bounds.releases.maxEntries = 2; }],
  ['oversized page', f => { f.options.readHosts = () => ({ entries: [f.state.hosts[0], f.state.hosts[0]], complete: true, nextCursor: null }); }],
  ['missing page', f => { f.options.readHooks = () => null; }],
  ['incomplete terminal page', f => { f.options.readHooks = () => ({ entries: [], complete: false, nextCursor: null }); }],
  ['contradictory complete page', f => { f.options.readHooks = () => ({ entries: [], complete: true, nextCursor: 'more' }); }],
  ['missing next cursor', f => { f.options.readHooks = () => ({ entries: [], complete: false }); }],
  ['looping cursor', f => { f.options.readHooks = () => ({ entries: [], complete: false, nextCursor: 'same' }); }],
  ['invalid bounds', f => { f.options.bounds.hooks.maxEntries = Infinity; }],
];
for (const [name, edit] of cases) test(`incomplete advice and no unreferenced claim: ${name}`, async () => {
  const f = fixture(); edit(f);
  const result = await collectBinaryInventory(f.options);
  assert.equal(result.complete, false);
  assert.deepEqual(result.unreferenced, []);
});

for (const source of ['releases', 'hosts', 'hooks']) {
  test(`${source} independently requires a complete enumeration`, async () => {
    const { options } = fixture();
    const key = `read${source[0].toUpperCase()}${source.slice(1)}`, read = options[key];
    options[key] = async ctx => ({ ...await read(ctx), complete: false, nextCursor: null });
    const result = await collectBinaryInventory(options);
    assert.equal(result.complete, false);
    assert.deepEqual(result.unreferenced, []);
  });
  if (source !== 'releases') test(`running out of ${source} pages before a later page references an old release is incomplete`, async () => {
    const { state, options } = fixture();
    state[source].push({ identity: `later-${source}`, releaseIdentity: 'unused', resolution: 'exact', generation: 7 });
    // Without the bound, the later page retains the old release.
    const unbounded = await collectBinaryInventory(options);
    assert.equal(unbounded.complete, true);
    assert.ok(unbounded.retained.includes('unused'));
    assert.deepEqual(unbounded.unreferenced, []);
    options.bounds[source] = { pageSize: 1, maxPages: 1 };
    const result = await collectBinaryInventory(options);
    assert.equal(result.complete, false);
    assert.equal(result.reason, 'inventory_incomplete');
    assert.deepEqual(result.unreferenced, []);
  });
  for (const bound of ['maxEntries', 'maxPages', 'pageSize']) test(`validates ${source} ${bound} separately`, async () => {
    const { options } = fixture(); options.bounds[source][bound] = 0;
    assert.equal((await collectBinaryInventory(options)).reason, 'bounds_invalid');
  });
}

for (const key of ['readGeneration', 'readSelection', 'readReleases', 'readHosts', 'readHooks']) {
  test(`reader failure is incomplete: ${key}`, async () => {
    const { options } = fixture(); options[key] = () => { throw new Error('private diagnostic'); };
    const result = await collectBinaryInventory(options);
    assert.equal(result.complete, false);
    assert.deepEqual(result.unreferenced, []);
    assert.ok(!JSON.stringify(result).includes('private diagnostic'));
  });
  test(`cancels pending ${key}`, async () => {
    const { options } = fixture(), controller = new AbortController();
    options.signal = controller.signal;
    options[key] = () => { queueMicrotask(() => controller.abort()); return new Promise(() => {}); };
    const result = await collectBinaryInventory(options);
    assert.equal(result.reason, 'cancelled');
    assert.equal(result.complete, false);
    assert.deepEqual(result.unreferenced, []);
  });
}

test('pre-cancellation, empty complete host/hook sets, exact entry bound and retained partial inventory', async () => {
  const { state, options } = fixture();
  options.signal = AbortSignal.abort();
  assert.equal((await collectBinaryInventory(options)).reason, 'cancelled');
  delete options.signal;
  state.hosts = []; state.hooks = [];
  options.bounds.releases.maxEntries = state.releases.length;
  let result = await collectBinaryInventory(options);
  assert.equal(result.complete, true);
  assert.deepEqual(result.unreferenced, ['detached', 'hook-only', 'unused']);
  options.readHooks = () => { throw new Error('failed'); };
  result = await collectBinaryInventory(options);
  assert.equal(result.complete, false);
  assert.deepEqual(result.retained, ['candidate', 'current', 'detached', 'hook-only', 'unused']);
  assert.deepEqual(result.unreferenced, []);
  assert.ok(Object.isFrozen(result.retained));
  assert.equal((await collectBinaryInventory()).complete, false);
});

test('a reference created after the final hook page invalidates an otherwise complete old snapshot', async () => {
  const { state, options } = fixture(), read = options.readHooks;
  options.readHooks = ctx => {
    const page = read(ctx);
    if (page.complete) {
      state.generation++;
      state.hooks.push({ identity: 'just-arrived', releaseIdentity: 'unused', resolution: 'exact', generation: state.generation });
    }
    return page;
  };
  const result = await collectBinaryInventory(options);
  assert.equal(result.complete, false);
  assert.deepEqual(result.unreferenced, []);
});


test('rejects oversized pages before copying their entries', async () => {
  const { state, options } = fixture();
  let copied = 0;
  const entry = { ...state.hosts[0], get copySentinel() { copied++; return true; } };
  options.readHosts = () => ({ entries: [entry, entry], complete: true, nextCursor: null });
  const result = await collectBinaryInventory(options);
  assert.equal(result.complete, false);
  assert.deepEqual(result.unreferenced, []);
  assert.equal(copied, 0);
});

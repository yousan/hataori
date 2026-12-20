import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { prepareKeeperHandoff, commitKeeperHandoff } from '../src/keeper-handoff.mjs';
import { collectBinaryInventory } from '../src/binary-inventory.mjs';

// Every input here is an explicitly normalized test fact for the real keeper
// planner and binary inventory/retention helpers. Nothing is captured WSL,
// process or filesystem output, and nothing here is WSL execution evidence.
const identity = Object.freeze({ instance: 'instance-A', distribution: 'distribution-A', user: 'user-A' });
const release = Object.freeze({
  current: 'hataori-2.0.0+build.c', candidate: 'hataori-2.1.0+build.d',
  detachedHost: 'hataori-1.0.0+build.a', hookOnly: 'hataori-1.1.0+build.b',
  // Same version as the detached host's release, but a different exact build.
  sameVersion: 'hataori-1.0.0+build.e',
});

function world() {
  const state = {
    generation: 7, desiredDaemonState: 'stopped',
    oldRun: 'keeper-run-old', replacementRun: 'keeper-run-new',
    selection: { currentRelease: release.current, candidateRelease: release.candidate, resolution: 'exact' },
    releases: Object.values(release).map(id => ({ identity: id, resolution: 'exact' })),
    // The detached host has no daemon and no PID; the old release is referenced only by a hook.
    hosts: [{ identity: 'host-run-detached', releaseIdentity: release.detachedHost, resolution: 'exact', daemonPresent: false, pid: null }],
    hooks: [{ identity: 'hook-old', releaseIdentity: release.hookOnly, resolution: 'exact' }],
  };
  const calls = [];
  const spy = name => (...args) => { calls.push({ name, args }); };
  // Effects a careless consumer might reach for. Advice must never call them.
  const effects = { startDaemon: spy('start'), signalProcess: spy('signal'), removeRelease: spy('removal'), replayInput: spy('replay') };
  let change = null;
  const at = point => { if (change?.point === point) { const apply = change.apply; change = null; apply(); } };
  const reader = key => ({ cursor, limit }) => {
    if (cursor === null) at(key);
    const start = cursor === null ? 0 : Number(cursor);
    // References are stamped with the generation they are observed in.
    const entries = state[key].slice(start, start + limit)
      .map(entry => key === 'releases' ? entry : { ...entry, generation: state.generation });
    const end = start + entries.length, complete = end === state[key].length;
    return { entries, complete, nextCursor: complete ? null : String(end) };
  };
  let selections = 0;
  const inventoryOptions = () => {
    selections = 0;
    return { ...effects,
      readGeneration: () => state.generation,
      readSelection: () => { if (++selections === 2) at('final'); return state.selection; },
      readReleases: reader('releases'), readHosts: reader('hosts'), readHooks: reader('hooks'),
      bounds: { releases: { pageSize: 2 }, hosts: { pageSize: 1 }, hooks: { pageSize: 1 } } };
  };
  // generation/observedGeneration bracket one keeper observation.
  const keeperFacts = ({ generation = state.generation, observedGeneration = state.generation } = {}) => {
    const keeper = runIdentity => ({ kind: 'keeper', identity: { ...identity }, generation,
      runIdentity, present: true, ready: true, ownership: 'owned' });
    return { ...effects, requestId: 'update-A', identity: { ...identity },
      generation, observedGeneration, desiredDaemonState: state.desiredDaemonState,
      distributionState: 'running', relayState: 'connected',
      oldKeeper: keeper(state.oldRun), replacementKeeper: keeper(state.replacementRun),
      continuity: { identity: { ...identity }, generation, oldRun: state.oldRun,
        replacementRun: state.replacementRun, continuous: true } };
  };
  const schedule = (point, apply) => { change = { point, apply }; };
  return { state, calls, inventoryOptions, keeperFacts, schedule };
}

function assertNoEffects(w, result) {
  assert.deepEqual(w.calls, [], 'no start, signal, removal or replay callback ran');
  assert.equal(w.state.desiredDaemonState, 'stopped', 'desired daemon state stays stopped');
  if (result) {
    assert.equal(result.desiredDaemonState, 'stopped', 'advice keeps the daemon stopped');
    assert.equal(result.daemonAction, 'none', 'advice starts no daemon');
    assert.equal(result.replayInput, false, 'advice replays no input');
  }
}

function assertRetainsReferences(inventory, generation) {
  assert.equal(inventory.complete, true, 'inventory complete');
  assert.equal(inventory.generation, generation, 'inventory observes the handoff generation');
  assert.ok(inventory.retained.includes(release.detachedHost), 'detached host release retained');
  assert.ok(inventory.retained.includes(release.hookOnly), 'hook-only release retained');
  assert.ok(!inventory.unreferenced.includes(release.detachedHost) && !inventory.unreferenced.includes(release.hookOnly),
    'referenced releases never unreferenced');
}

async function preparedHandoffKeepsReferences(mods) {
  const w = world();
  const unproven = w.keeperFacts(); delete unproven.continuity;
  const early = mods.prepareKeeperHandoff(unproven);
  assert.equal(early.releaseOld, false, 'old keeper retained before overlap');
  assert.equal(early.reason, 'continuity_unproven', 'overlap is required before preparation');
  assertNoEffects(w, early);

  const prepared = mods.prepareKeeperHandoff(w.keeperFacts());
  assert.equal(prepared.advice, 'retain-old', 'preparation retains the old keeper');
  assert.equal(prepared.releaseOld, false, 'preparation does not release the old keeper');
  assert.equal(prepared.plan?.desiredDaemonState, 'stopped', 'plan binds the stopped daemon state');
  assertNoEffects(w, prepared);
  const beforeCommit = mods.commitKeeperHandoff(prepared.plan, unproven);
  assert.equal(beforeCommit.releaseOld, false, 'old keeper retained until overlap is observed at commit');
  assertRetainsReferences(await mods.collectBinaryInventory(w.inventoryOptions()), prepared.plan.generation);

  const committed = mods.commitKeeperHandoff(prepared.plan, w.keeperFacts());
  assert.equal(committed.advice, 'handoff', 'valid commit advises the handoff');
  assert.equal(committed.releaseOld, true, 'valid commit releases only the old keeper');
  assertNoEffects(w, committed);
  const final = await mods.collectBinaryInventory(w.inventoryOptions());
  assertRetainsReferences(final, committed.plan.generation);
  // Exact identity, not version equality: a same-version build nobody references
  // stays unreferenced although the detached host's release is retained.
  assert.deepEqual(final.unreferenced, [release.sameVersion], 'retention uses exact release identities');
  assertNoEffects(w);
}

// kind: what changes between preparation and the final observation.
// point: where the collector is when it changes ('hosts'/'hooks' before that
// source is read, 'final' after every page and before the closing bracket).
async function changeInvalidatesStaleAdvice(mods, kind, point) {
  const w = world();
  const prepared = mods.prepareKeeperHandoff(w.keeperFacts());
  assert.equal(prepared.advice, 'retain-old', 'preparation retains the old keeper');
  const stale = await mods.collectBinaryInventory(w.inventoryOptions());
  assert.deepEqual(stale.unreferenced, [release.sameVersion], 'retention uses exact release identities');

  w.schedule(point, () => {
    if (kind !== 'generation') {
      w.state[kind === 'host' ? 'hosts' : 'hooks'].push({ identity: kind + '-new',
        releaseIdentity: release.sameVersion, resolution: 'exact' });
    }
    w.state.generation = 8;
  });
  const spanning = await mods.collectBinaryInventory(w.inventoryOptions());
  assert.equal(spanning.complete, false, 'stale inventory advice invalidated');
  assert.deepEqual(spanning.unreferenced, [], 'invalidated inventory names nothing unreferenced');
  assert.equal(w.state.generation, 8, 'the change happened during collection');

  // A keeper observation that began before the change and ended after it.
  const bracket = mods.commitKeeperHandoff(prepared.plan, w.keeperFacts({ generation: 7, observedGeneration: 8 }));
  assert.equal(bracket.releaseOld, false, 'handoff bracket spanning change invalidated');
  const late = mods.commitKeeperHandoff(prepared.plan, w.keeperFacts());
  assert.equal(late.releaseOld, false, 'stale handoff advice invalidated');
  assert.equal(late.reason, 'observation_changed', 'stale plan needs a new preparation');
  assertNoEffects(w, late);

  const fresh = await mods.collectBinaryInventory(w.inventoryOptions());
  assertRetainsReferences(fresh, 8);
  if (kind === 'generation') {
    assert.deepEqual(fresh.unreferenced, [release.sameVersion], 'retention uses exact release identities');
  } else {
    assert.ok(fresh.retained.includes(release.sameVersion), 'new exact reference retained');
    assert.deepEqual(fresh.unreferenced, [], 'new exact reference not unreferenced');
  }
  const reprepared = mods.prepareKeeperHandoff(w.keeperFacts());
  const committed = mods.commitKeeperHandoff(reprepared.plan, w.keeperFacts());
  assert.equal(committed.advice, 'handoff', 'fresh preparation commits in the new generation');
  assert.equal(committed.plan.generation, fresh.generation, 'handoff and inventory share the new generation');
  assertNoEffects(w, committed);
}

const changes = [['host', 'hosts'], ['host', 'final'], ['hook', 'hooks'], ['hook', 'final'], ['generation', 'final']];
async function scenarios(mods) {
  await preparedHandoffKeepsReferences(mods);
  for (const [kind, point] of changes) await changeInvalidatesStaleAdvice(mods, kind, point);
}

const real = { prepareKeeperHandoff, commitKeeperHandoff, collectBinaryInventory };

test('a prepared keeper handoff with the daemon stopped retains detached host and hook-only releases', async () => {
  await preparedHandoffKeepsReferences(real);
});

for (const [kind, point] of changes) {
  test(`a ${kind} change at ${point} invalidates stale handoff and inventory advice`, async () => {
    await changeInvalidatesStaleAdvice(real, kind, point);
  });
}

test('compiling controls without generation binding or host/hook retention fail named assertions', async () => {
  const read = name => readFile(new URL(`../src/${name}`, import.meta.url), 'utf8');
  const sources = { keeper: await read('keeper-handoff.mjs'), inventory: await read('binary-inventory.mjs'),
    retention: await read('binary-retention.mjs') };
  const url = text => `data:text/javascript;base64,${Buffer.from(text).toString('base64')}`;
  const once = (source, before, after) => {
    assert.equal(source.split(before).length, 2, `control target occurs once: ${before}`);
    return source.replace(before, after);
  };
  // The inventory module imports retention relatively; a data: module cannot,
  // so point it at the (possibly changed) retention module explicitly.
  async function load({ keeper = sources.keeper, inventory = sources.inventory, retention = sources.retention } = {}) {
    const linked = once(inventory, "from './binary-retention.mjs'", `from '${url(retention)}'`);
    const [k, i] = await Promise.all([import(url(keeper)), import(url(linked))]);
    return { prepareKeeperHandoff: k.prepareKeeperHandoff, commitKeeperHandoff: k.commitKeeperHandoff,
      collectBinaryInventory: i.collectBinaryInventory };
  }
  // The unchanged sources loaded the same way pass, so each failure below is the change's.
  await scenarios(await load());

  const controls = [
    ['keeper generation bracket', 'keeper',
      "  if (facts.generation !== facts.observedGeneration) return wait('generation_changed');\n", '',
      'handoff bracket spanning change invalidated'],
    ['keeper plan generation binding', 'keeper',
      'if (plan.generation !== facts.generation || ', 'if (', 'stale handoff advice invalidated'],
    ['inventory closing generation', 'inventory',
      'facts.observedGeneration = await read(readGeneration);', 'facts.observedGeneration = facts.generation;',
      'stale inventory advice invalidated'],
    ['host and hook retention', 'retention', 'retained.add(reference.releaseIdentity);', '',
      'detached host release retained'],
    ['host retention', 'retention', 'for (const references of [hosts, hooks]) {\n    const seen',
      'for (const references of [hooks]) {\n    const seen', 'detached host release retained'],
    ['hook retention', 'retention', 'for (const references of [hosts, hooks]) {\n    const seen',
      'for (const references of [hosts]) {\n    const seen', 'hook-only release retained'],
  ];
  for (const [name, file, before, after, expected] of controls) {
    const mods = await load({ [file]: once(sources[file], before, after) });
    await assert.rejects(scenarios(mods), error => {
      assert.ok(error instanceof assert.AssertionError, `${name}: ${error}`);
      // Newer Node appends the compared values after the assertion's own message.
      assert.equal(error.message.split('\n')[0], expected, name);
      return true;
    }, name);
  }
});

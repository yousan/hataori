import assert from 'node:assert/strict';
import { test } from 'node:test';
import { prepareKeeperHandoff, commitKeeperHandoff } from '../src/keeper-handoff.mjs';

// Normalized domain observations only, not WSL/device/process wire captures.
function facts() {
  const identity = { instance: 'instance-A', distribution: 'distribution-A', user: 'user-A' };
  const keeper = runIdentity => ({ kind: 'keeper', identity: { ...identity }, generation: 7, runIdentity,
    present: true, ready: true, ownership: 'owned' });
  return { requestId: 'update-A', identity, generation: 7, observedGeneration: 7,
    desiredDaemonState: 'stopped', distributionState: 'running', relayState: 'connected',
    oldKeeper: keeper('old-run'), replacementKeeper: keeper('new-run'),
    continuity: { identity: { ...identity }, generation: 7, oldRun: 'old-run', replacementRun: 'new-run', continuous: true } };
}

function noRelease(result) {
  assert.equal(result.releaseOld, false);
  assert.equal(result.daemonAction, 'none');
  assert.equal(result.replayInput, false);
  assert.notEqual(result.turnContinuity, 'survived');
}

test('prepare retains old keeper and commit advises handoff only from matching ready overlap', () => {
  for (const state of ['stopped', 'running']) {
    const current = facts(); current.desiredDaemonState = state;
    const before = structuredClone(current);
    const prepared = prepareKeeperHandoff(current);
    noRelease(prepared); assert.equal(prepared.advice, 'retain-old');
    assert(Object.isFrozen(prepared)); assert(Object.isFrozen(prepared.plan)); assert(Object.isFrozen(prepared.plan.identity));
    const committed = commitKeeperHandoff(prepared.plan, current);
    assert.equal(committed.advice, 'handoff'); assert.equal(committed.releaseOld, true);
    assert.equal(committed.desiredDaemonState, state); assert.equal(committed.daemonAction, 'none');
    assert.equal(committed.turnContinuity, 'unproven'); assert.equal(committed.replayInput, false);
    assert.deepEqual(current, before);
  }
});

test('missing readiness, ownership, exact identity and current generation refuse release', () => {
  const original = facts(); const plan = prepareKeeperHandoff(original).plan;
  const mutations = [
    f => { delete f.oldKeeper; }, f => { delete f.replacementKeeper; },
    f => { f.oldKeeper.kind = 'relay'; }, f => { f.replacementKeeper.kind = 'relay'; },
    f => { f.oldKeeper.present = false; }, f => { f.replacementKeeper.present = false; },
    f => { f.oldKeeper.ready = false; }, f => { delete f.replacementKeeper.ready; },
    f => { f.oldKeeper.ownership = 'unknown'; }, f => { f.replacementKeeper.ownership = 'foreign'; },
    f => { f.replacementKeeper.runIdentity = f.oldKeeper.runIdentity; },
    f => { f.generation = 8; }, f => { f.observedGeneration = 8; },
    f => { f.oldKeeper.generation = 6; }, f => { f.replacementKeeper.generation = 6; },
    f => { f.continuity.generation = 6; }, f => { f.continuity.continuous = false; },
    f => { f.continuity.oldRun = 'other-old'; }, f => { f.continuity.replacementRun = 'other-new'; },
    f => { delete f.continuity; },
  ];
  for (const key of ['instance', 'distribution', 'user']) {
    for (const target of ['identity', 'oldKeeper', 'replacementKeeper', 'continuity']) {
      mutations.push(f => { (target === 'identity' ? f.identity : f[target].identity)[key] += '-other'; });
    }
  }
  for (const mutate of mutations) {
    const current = structuredClone(original); mutate(current);
    noRelease(prepareKeeperHandoff(current)); noRelease(commitKeeperHandoff(plan, current));
  }
});

test('observation changes between prepare and commit require a new preparation', () => {
  const current = facts(); const prepared = prepareKeeperHandoff(current);
  for (const change of ['generation', 'oldRun', 'replacementRun', 'desiredState', 'request', 'identity']) {
    const next = facts();
    if (change === 'generation') {
      next.generation = next.observedGeneration = next.oldKeeper.generation = next.replacementKeeper.generation = next.continuity.generation = 8;
    }
    if (change === 'oldRun') next.oldKeeper.runIdentity = next.continuity.oldRun = 'other-old';
    if (change === 'replacementRun') next.replacementKeeper.runIdentity = next.continuity.replacementRun = 'other-new';
    if (change === 'desiredState') next.desiredDaemonState = 'running';
    if (change === 'request') next.requestId = 'other-request';
    if (change === 'identity') {
      next.identity.user = next.oldKeeper.identity.user = next.replacementKeeper.identity.user = next.continuity.identity.user = 'other-user';
    }
    noRelease(commitKeeperHandoff(prepared.plan, next));
    const reprepare = prepareKeeperHandoff(next);
    assert.equal(commitKeeperHandoff(reprepare.plan, next).releaseOld, true);
  }
  current.identity.user = 'changed after prepare';
  assert.equal(prepared.plan.identity.user, 'user-A');
});

test('duplicate prepare and commit requests are idempotent advice without effects', () => {
  const current = facts();
  const one = prepareKeeperHandoff(current); const two = prepareKeeperHandoff(current);
  assert.deepEqual(one, two);
  assert.deepEqual(commitKeeperHandoff(one.plan, current), commitKeeperHandoff(two.plan, current));
  for (const state of ['replacement-failed', 'both-lost', 'old-lost']) {
    const next = facts();
    if (state !== 'old-lost') next.replacementKeeper.present = false;
    if (state !== 'replacement-failed') next.oldKeeper.present = false;
    const refused = commitKeeperHandoff(one.plan, next); noRelease(refused);
    assert.deepEqual(commitKeeperHandoff(one.plan, next), refused);
    assert.equal(refused.desiredDaemonState, 'stopped');
  }
});

test('relay loss alone is not shutdown; confirmed shutdown requires reconciliation', () => {
  const current = facts(); const plan = prepareKeeperHandoff(current).plan;
  current.relayState = 'lost';
  assert.equal(prepareKeeperHandoff(current).advice, 'retain-old');
  assert.equal(commitKeeperHandoff(plan, current).turnContinuity, 'unproven');
  current.distributionState = 'unknown';
  noRelease(commitKeeperHandoff(plan, current));
  assert.equal(commitKeeperHandoff(plan, current).advice, 'wait');
  current.distributionState = 'shutdown';
  current.generation = current.observedGeneration = 8;
  delete current.oldKeeper; delete current.replacementKeeper;
  for (const result of [prepareKeeperHandoff(current), commitKeeperHandoff(plan, current)]) {
    noRelease(result); assert.equal(result.advice, 'interrupted-reconcile');
    assert.equal(result.turnContinuity, 'interrupted'); assert.equal(result.desiredDaemonState, 'stopped');
  }
});

test('unknown or malformed facts and plans never authorize release', () => {
  const plan = prepareKeeperHandoff(facts()).plan;
  for (const current of [null, {}, { ...facts(), generation: -1 }, { ...facts(), generation: 1.5 },
    { ...facts(), generation: Number.MAX_SAFE_INTEGER + 1 }, { ...facts(), desiredDaemonState: 'unknown' },
    { ...facts(), relayState: 'unexpected' }, { ...facts(), distributionState: '' }, { ...facts(), requestId: '' }]) {
    noRelease(prepareKeeperHandoff(current)); noRelease(commitKeeperHandoff(plan, current));
  }
  for (const invalid of [null, {}, { ...plan, kind: 'committed' }, { ...plan, generation: -1 },
    { ...plan, oldRun: plan.replacementRun }, { ...plan, extra: true }, { ...plan, identity: {} }]) {
    noRelease(commitKeeperHandoff(invalid, facts()));
  }
});

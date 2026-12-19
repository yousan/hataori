import assert from 'node:assert/strict';
import { test } from 'node:test';
import { waitForDaemon, useInstalled, openSelected } from '../src/opening.mjs';
import { plainReason } from '../src/refusal.mjs';

// A stubbed desktop CLI with the real split of duties: `select` only stores
// the selection, and only a live launcher runs the selected daemon. Time is a
// fake clock, so a 30-second wait costs nothing.
function fixture({ selected = '1.0.0', intent = 'running', launcher = false, switches = true, answers = true, launchStarts = true } = {}) {
  const cli = { selected, intent, launcher, calls: [], clock: 0, bound: null };
  const daemon = () => (switches ? cli.selected : selected);
  const wait = () => waitForDaemon({
    inspect: async () => {
      cli.calls.push('inspect');
      if (!cli.launcher || !answers) throw new Error('Command failed: no daemon');
      return { Version: `hataori ${daemon()}`, Root: '/fixture/root', Instance: 'instance-a' };
    },
    status: async () => ({ intent: cli.intent, version: cli.selected }),
    launcherRunning: async () => { cli.calls.push('launcher-status'); return { running: cli.launcher }; },
    version: '1.1.0', now: () => cli.clock, sleep: async ms => { cli.clock += ms; },
  });
  Object.assign(cli, {
    stage: async () => { cli.calls.push('stage'); return { version: '1.1.0', binary: '/fixture/binaries/1.1.0/hataori' }; },
    select: async next => { cli.calls.push('select'); cli.selected = next.version; },
    status: async () => ({ intent: cli.intent, version: cli.selected }),
    launch: async () => { cli.calls.push('launch'); if (launchStarts) cli.launcher = true; },
    bind: async () => { cli.bound = await wait(); },
    wait,
  });
  return cli;
}

const open = (cli, { ask, explain = async () => assert.fail('no explanation expected') }) => openSelected({
  state: { intent: cli.intent, version: cli.selected }, version: '1.1.0', ask, explain,
  stage: cli.stage, select: cli.select, status: cli.status, launch: cli.launch, bind: cli.bind,
  stopped: async () => cli.calls.push('stopped'),
});

test('accepting the update at first launch with no launcher starts one and binds to the new daemon', async () => {
  const cli = fixture();
  assert.equal(await open(cli, { ask: async state => { assert.equal(state.version, '1.0.0'); return true; } }), 'opened');
  assert.equal(cli.bound.Version, 'hataori 1.1.0');
  assert.equal(cli.selected, '1.1.0');
  assert.deepEqual(cli.calls.slice(0, 4), ['stage', 'select', 'launch', 'inspect']);
  assert.ok(cli.clock < 30000, 'bound without waiting out the readiness limit');
});

test('accepting from the menu with no launcher alive starts one before waiting', async () => {
  const cli = fixture();
  await useInstalled({ current: await cli.status(), stage: cli.stage, select: cli.select, launch: cli.launch, bind: cli.bind });
  assert.equal(cli.bound.Version, 'hataori 1.1.0');
  assert.deepEqual(cli.calls.slice(0, 3), ['stage', 'select', 'launch']);
  const stopped = fixture({ intent: 'stopped' });
  await useInstalled({ current: await stopped.status(), stage: stopped.stage, select: stopped.select, launch: stopped.launch, bind: stopped.bind });
  assert.deepEqual(stopped.calls, ['stage', 'select'], 'persistent Stop starts nothing');
});

test('declining never waits for a window that cannot bind: it explains and offers the update again', async () => {
  let explained;
  const cli = fixture();
  assert.equal(await open(cli, { ask: async () => false, explain: async state => { explained = state.version; return false; } }), 'declined');
  assert.equal(explained, '1.0.0');
  assert.equal(cli.bound, null);
  assert.equal(cli.clock, 0, 'no readiness wait');
  assert.deepEqual(cli.calls, ['launch'], 'the selected daemon keeps running; nothing is staged or selected');
  assert.equal(cli.selected, '1.0.0');

  const again = fixture();
  assert.equal(await open(again, { ask: async () => false, explain: async () => true }), 'opened');
  assert.equal(again.bound.Version, 'hataori 1.1.0');

  const stopped = fixture({ intent: 'stopped' });
  assert.equal(await open(stopped, { ask: async () => false, explain: async () => false }), 'declined');
  assert.deepEqual(stopped.calls, [], 'persistent Stop starts nothing');
});

test('a failed wait after a select says whether no launcher ran or the daemon version differs', async () => {
  const none = fixture({ launchStarts: false });
  await assert.rejects(open(none, { ask: async () => true }), error => {
    assert.match(plainReason(error), /no hataori launcher is running/u);
    return true;
  });
  assert.ok(none.calls.includes('launcher-status'));

  const older = fixture({ launcher: true, switches: false });
  await assert.rejects(open(older, { ask: async () => true }), error => {
    assert.match(plainReason(error), /different hataori version than this app/u);
    return true;
  });

  // The old daemon answers until its launcher stops it; then nothing starts.
  const switched = fixture({ launcher: true, switches: false });
  let checks = 0;
  switched.bind = async () => { switched.bound = await waitForDaemon({
    inspect: async () => (++checks <= 3 ? { Version: 'hataori 1.0.0', Root: '/fixture/root', Instance: 'instance-a' } : Promise.reject(new Error('gone'))),
    status: switched.status, launcherRunning: async () => ({ running: false }), version: '1.1.0',
    now: () => switched.clock, sleep: async ms => { switched.clock += ms; } }); };
  await assert.rejects(open(switched, { ask: async () => true }), error => {
    assert.match(plainReason(error), /no hataori launcher is running/u);
    return true;
  });

  const silent = fixture({ answers: false });
  await assert.rejects(open(silent, { ask: async () => true }), error => {
    assert.match(plainReason(error), /did not become ready within 30 seconds/u);
    return true;
  });
  for (const cli of [none, older, silent]) assert.ok(cli.clock >= 30000);
});

test('an answer of this version from another installation is refused at once as an identity change', async () => {
  let clock = 0, inspected = 0;
  const error = await waitForDaemon({ instance: 'bound', version: '1.1.0',
    inspect: async () => { inspected++; return { Version: 'hataori 1.1.0', Root: '/fixture/root', Instance: 'other' }; },
    status: async () => assert.fail('no retry'), launcherRunning: async () => assert.fail('no launcher probe'),
    now: () => clock, sleep: async ms => { clock += ms; } }).then(() => assert.fail('foreign instance accepted'), e => e);
  assert.equal(inspected, 1); assert.equal(clock, 0);
  assert.match(plainReason(error), /changed identity while hataori was opening it/u);
});

test('the wait keeps persistent Stop and an unknown launcher state as before', async () => {
  const cli = fixture({ launcher: true, answers: false });
  cli.intent = 'stopped';
  await assert.rejects(cli.wait(), /Persistent stop retained/u);
  const unknown = await waitForDaemon({ inspect: async () => { throw new Error('x'); }, status: async () => ({ intent: 'running' }),
    launcherRunning: async () => { throw new Error('Desktop operation refused'); }, version: '1.1.0', limit: 0 }).catch(error => error);
  assert.match(unknown.message, /readiness not established/u);
});

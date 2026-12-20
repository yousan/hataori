import assert from 'node:assert/strict';
import { test } from 'node:test';
import { EventEmitter } from 'node:events';
import { PassThrough } from 'node:stream';
import { checkedBinding, checkedRegistration, guiEnvironment, startSetup, startManaged, startLocal, desktopRequest, enableLogin, disableLogin, disableLauncher, waitForDaemon } from '../src/lifecycle.mjs';
import { refusalMessage } from '../src/refusal.mjs';
import { readFileSync } from 'node:fs';

test('local Start is independent of login registration and sends private drafts only through stdin', async () => {
  const calls = [];
  assert.equal(await startLocal({ persistStart: async () => calls.push('intent'), launch: async () => calls.push('launch'), ready: async () => 'ready' }), 'ready');
  assert.deepEqual(calls, ['intent', 'launch']);
  const input = new PassThrough(); let received = '';
  input.on('data', chunk => { received += chunk; });
  const request = { action: 'save', key: 'a'.repeat(32), text: 'private draft', folder: '', repository: '' };
  const run = (binary, args, options) => {
    assert.equal(binary, '/fixture/hataori');
    assert.deepEqual(args, ['desktop', 'tasks', '--root', '/fixture/root']);
    assert.equal(JSON.stringify(args).includes(request.text), false);
    assert.equal(JSON.stringify(options.env).includes(request.text), false);
    assert.equal(options.shell, false);
    return Object.assign(Promise.resolve({ stdout: '{"draft":{}}' }), { child: { stdin: input } });
  };
  await desktopRequest('/fixture/hataori', '/fixture/root', request, run);
  assert.deepEqual(JSON.parse(received), request);
});

test('early stdin refusal rejects only after the request child joins', async () => {
  const input = new PassThrough(); let joined = false, finish;
  const pending = Object.assign(new Promise(resolve => { finish = () => { joined = true; resolve({ stdout: '{}' }); }; }), { child: { stdin: input } });
  const request = desktopRequest('/fixture/hataori', '/fixture/root', { action: 'load' }, () => pending);
  input.emit('error', new Error('EPIPE fixture'));
  assert.equal(joined, false); finish();
  await assert.rejects(request, /request unavailable/u); assert.equal(joined, true);
});

test('setup lifetime is private, bounded and joined before ordinary startup', async () => {
  let args, options;
  const child = Object.assign(new EventEmitter(), { stdin: new PassThrough(), stdout: new PassThrough() });
  const setup = startSetup('/fixture/hataori', '/fixture/root', '1.0.0', (_binary, a, o) => { args = a; options = o; return child; });
  assert.deepEqual(args, ['desktop', 'setup', '--root', '/fixture/root']);
  assert.equal(options.shell, false); assert.deepEqual(options.stdio, ['pipe', 'pipe', 'ignore']);
  const binding = { Root: '/fixture/root', Instance: 'fixture-installation', Version: 'hataori 1.0.0' };
  child.stdout.write(JSON.stringify({ event: 'setup', binding }) + '\n');
  assert.deepEqual(await setup.ready, binding);
  let joined = false; setup.done.then(() => { joined = true; });
  child.stdout.write(JSON.stringify({ event: 'configured', root: binding.Root, instance: binding.Instance }) + '\n');
  await Promise.resolve(); assert.equal(joined, false);
  child.emit('close', 0); assert.deepEqual(await setup.done, binding);
  assert.deepEqual(guiEnvironment({ HOME: '/home/fixture', PATH: '/bin', BOT_TOKEN: 'private', NODE_OPTIONS: '--require bad' }), { HOME: '/home/fixture', PATH: '/bin' });
  for (const Version of ['hataori 0.9.0', '1.0.0', 'other 1.0.0']) assert.throws(() => checkedBinding({ ...binding, Version }, '1.0.0'));
});

test('interrupted setup can explicitly recover registration and retry bootstrap without implicitly undoing Stop', async () => {
  let stopped = true, registered = false, consent = false, bootstrapFails = true;
  const calls = [];
  const actions = {
    registration: async () => { calls.push('read'); if (!registered) throw new Error('interrupted setup'); return 'own-registration'; },
    register: async () => { calls.push('consent'); if (!consent) throw new Error('cancel'); registered = true; return 'own-registration'; },
    persistStart: async () => { calls.push('start'); stopped = false; },
    enable: async reg => { assert.equal(reg, 'own-registration'); calls.push('enable'); if (bootstrapFails) throw new Error('fixture bootstrap refusal'); },
    ready: async () => { calls.push('ready'); return 'bound-instance'; },
  };
  await assert.rejects(startManaged(actions)); assert.equal(stopped, true);
  consent = true; calls.length = 0;
  await assert.rejects(startManaged(actions)); assert.deepEqual(calls, ['read', 'consent', 'start', 'enable']);
  bootstrapFails = false; calls.length = 0;
  assert.equal(await startManaged(actions), 'bound-instance');
  assert.deepEqual(calls, ['read', 'start', 'enable', 'ready']);
});

test('login actions name only a verified exact service and preserve daemon ownership', async () => {
  const label = 'io.hataori.desktop.' + 'a'.repeat(32), directory = '/fixture/LaunchAgents';
  const reg = checkedRegistration({ label, path: `${directory}/${label}.plist`, root: '/fixture/root' }, '/fixture/root', directory);
  assert.throws(() => checkedRegistration({ ...reg, path: '/foreign/job.plist' }, reg.root, directory));
  const calls = [];
  const run = async (binary, args) => { assert.equal(binary, '/bin/launchctl'); calls.push(args); if (args[0] === 'print') throw new Error('not loaded'); };
  await enableLogin(reg, 501, run);
  assert.deepEqual(calls.map(a => a[0]), ['enable', 'print', 'bootstrap', 'kickstart']);
  assert.equal(calls.flat().includes('-k'), false);
  calls.length = 0; await disableLogin(reg, 501, run);
  assert.deepEqual(calls, [['disable', `gui/501/${label}`], ['bootout', `gui/501/${label}`]]);
});

test('Disable login launcher with no stored registration says none is registered and changes nothing', async () => {
  // The real stderr of `hataori desktop login-info` on an instance that never registered one.
  const stderr = readFileSync(new URL('./testdata/login-info-none.stderr', import.meta.url), 'utf8');
  const calls = [];
  const done = await disableLauncher({
    registration: async () => { calls.push('registration'); throw Object.assign(new Error('Command failed'), { stderr }); },
    inform: async notice => calls.push(`inform: ${notice.message} ${notice.detail}`),
    confirm: async () => { calls.push('confirm'); return true; },
    stop: async () => calls.push('stop'), disable: async () => calls.push('disable'), quit: () => calls.push('quit'),
  });
  assert.equal(done, false);
  assert.deepEqual(calls, ['registration', 'inform: No login launcher is registered for this instance. Nothing was changed.']);
});

test('Disable login launcher proves the registration again after consent, then stops and disables it', async () => {
  const calls = [], reg = { label: 'io.hataori.desktop.' + '0'.repeat(32) };
  const deps = {
    registration: async () => { calls.push('registration'); return reg; },
    inform: async () => calls.push('inform'),
    confirm: async () => { calls.push('confirm'); return true; },
    stop: async () => calls.push('stop'), disable: async r => { assert.equal(r, reg); calls.push('disable'); }, quit: () => calls.push('quit'),
  };
  assert.equal(await disableLauncher(deps), true);
  assert.deepEqual(calls, ['registration', 'confirm', 'registration', 'stop', 'disable', 'quit']);
  calls.length = 0;
  assert.equal(await disableLauncher({ ...deps, confirm: async () => { calls.push('confirm'); return false; } }), false);
  assert.deepEqual(calls, ['registration', 'confirm']);
  const changed = Object.assign(new Error('Command failed'), { stderr: 'Desktop operation refused: desktop: login registration changed; service action refused\n' });
  calls.length = 0;
  await assert.rejects(disableLauncher({ ...deps, registration: async () => { throw changed; } }), changed);
  assert.deepEqual(calls, []);
});

// A fake clock: sleep advances it, so the 30 s deadline runs instantly.
function clock() {
  let time = 0;
  return { now: () => time, sleep: async ms => { time += ms; } };
}

test('an answer from another installation is refused at once as an identity change', async () => {
  const { now, sleep } = clock(); let inspected = 0, statuses = 0;
  const waiting = waitForDaemon({ now, sleep, bound: () => ({ Instance: 'bound' }),
    inspect: async () => { inspected++; return { Instance: 'other' }; },
    status: async () => { statuses++; return { intent: 'running' }; } });
  const error = await waiting.then(() => assert.fail('foreign instance accepted'), e => e);
  assert.equal(inspected, 1); assert.equal(statuses, 0); assert.equal(now(), 0);
  assert.match(refusalMessage('/fixture/root', error).detail, /Why: The instance changed identity while hataori was opening it\./u);
});

test('the bound installation, or any when none is bound yet, is ready', async () => {
  const { now, sleep } = clock();
  const ready = { Instance: 'bound' };
  assert.equal(await waitForDaemon({ now, sleep, bound: () => ready, inspect: async () => ready, status: async () => assert.fail('no retry') }), ready);
  assert.equal(await waitForDaemon({ now, sleep, bound: () => undefined, inspect: async () => ready, status: async () => assert.fail('no retry') }), ready);
});

test('an unanswered inspect is retried while running until the deadline, then reported as a timeout', async () => {
  const { now, sleep } = clock(); let inspected = 0;
  const error = await waitForDaemon({ now, sleep, bound: () => ({ Instance: 'bound' }),
    inspect: async () => { inspected++; throw new Error('connection refused'); },
    status: async () => ({ intent: 'running' }) }).then(() => assert.fail('ready without an answer'), e => e);
  assert.equal(inspected, 60); assert.equal(now(), 30000);
  assert.match(refusalMessage('/fixture/root', error).detail, /did not become ready within 30 seconds/u);
});

test('a transient inspect failure is retried until the daemon answers', async () => {
  const { now, sleep } = clock(); let inspected = 0;
  const ready = { Instance: 'bound' };
  assert.equal(await waitForDaemon({ now, sleep, bound: () => ready,
    inspect: async () => { if (++inspected < 3) throw new Error('connection refused'); return ready; },
    status: async () => ({ intent: 'running' }) }), ready);
  assert.equal(inspected, 3); assert.equal(now(), 1000);
});

test('an unanswered inspect after a persistent stop is reported as stopped', async () => {
  const { now, sleep } = clock();
  await assert.rejects(waitForDaemon({ now, sleep, bound: () => undefined,
    inspect: async () => { throw new Error('connection refused'); },
    status: async () => ({ intent: 'stopped' }) }), /Persistent stop retained/u);
});

import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { test } from 'node:test';
import { detachWithDiagnostics, inspectImage, diagnosticTimeout, diagnosticMaxBuffer } from '../scripts/dmg-detach-diagnostics.mjs';
import { attachedDevice } from '../scripts/dmg-detach.mjs';
import { parsePlist } from '../scripts/hdiutil-info.mjs';

const captured = JSON.parse(await readFile(new URL('testdata/detach-eject-busy.json', import.meta.url), 'utf8'));
const device = attachedDevice(captured.attach.stdout, captured.mountpoint);
const image = path.join(path.dirname(captured.mountpoint), 'layout.dmg');
// Reuse the existing explicitly constructed identity fixture, not a new capture
// or parser format. Command failures below are injected normalized errors.
const xml = await readFile(new URL('testdata/hdiutil-info-constructed.plist', import.meta.url), 'utf8');
const ours = parsePlist(xml);
const busy = Object.freeze(Object.assign(new Error('hdiutil detach failed (16)'), captured.detach));
const decode = message => JSON.parse(message.replace(/^DMG detach failure: /u, ''));
const options = {
  image, phase: 'writable-layout', info: async () => ours,
  hdiutil: () => { throw busy; }, sleep: async () => {}, log: () => {},
};

for (const phase of ['writable-layout', 'final-readonly']) {
  test(`exhausted busy attempts retain original error, ${phase} and exact owned device`, async () => {
    const calls = [], delays = [], reports = [];
    let reads = 0, observations = 0;
    await assert.rejects(detachWithDiagnostics(captured.mountpoint, {
      ...options, phase,
      hdiutil: (...args) => { calls.push(args); throw busy; },
      info: async () => { reads++; return ours; },
      sleep: async ms => { delays.push(ms); },
      inspect: target => {
        assert.equal(target, image);
        observations++;
        return inspectImage(target, { run: () => ({ status: 0, stdout: xml }) });
      },
      report: line => reports.push(line),
    }), error => error === busy);
    assert.deepEqual(calls, [
      ['detach', captured.mountpoint], ['detach', device],
      ['detach', device], ['detach', '-force', device],
    ]);
    assert.deepEqual(delays, [1000, 2000, 3000]);
    assert.equal(reads, 7);
    assert.equal(observations, 1);
    assert.equal(reports.length, 1);
    assert.deepEqual(decode(reports[0]), {
      phase, error: busy.message, status: '16', signal: null, code: null,
      state: 'still attached', device, holder_evidence: 'not collected; cause unknown',
    });
    assert.ok(!reports[0].includes('/dev/disk3'), 'unrelated fixture image must not be logged');
    assert.ok(!reports[0].includes(image), 'the listing itself must not be logged');
  });
}

test('a later absent observation never converts the terminal failure into success', async () => {
  const reports = [];
  await assert.rejects(detachWithDiagnostics(captured.mountpoint, {
    ...options,
    inspect: target => inspectImage(target, { run: () => ({ status: 0, stdout: xml }) }),
    // The exact same identity fixture proves a different image path is absent.
    image: '/fixture/no-such-image.dmg', info: async () => ({ images: [
      { ...ours.images[0], 'image-path': '/fixture/no-such-image.dmg' },
    ] }),
    report: line => reports.push(line),
  }), error => error === busy);
  assert.equal(decode(reports[0]).state, 'absent');
  assert.equal(decode(reports[0]).error, busy.message);
  assert.equal(decode(reports[0]).status, '16');
});

test('unreadable final identity and failed diagnostics preserve the original failure', async () => {
  const unavailable = Object.assign(new Error('injected info failure'), { status: 1 });
  for (const inspect of [
    target => inspectImage(target, { run: () => ({ status: 0, stdout: xml.slice(0, -20) }) }),
    () => { throw unavailable; },
    async () => { throw unavailable; },
    () => ({ state: 'still attached', device: '/dev/not-a-whole-disk' }),
  ]) {
    const reports = [];
    await assert.rejects(detachWithDiagnostics(captured.mountpoint, {
      ...options, inspect, report: line => reports.push(line),
    }), error => error === busy);
    const diagnostic = decode(reports[0]);
    assert.equal(diagnostic.state, 'unknown/unreadable');
    assert.ok(diagnostic.observation_error);
    assert.equal(diagnostic.error, busy.message);
    assert.equal(diagnostic.status, '16');
    assert.equal(diagnostic.phase, options.phase);
  }
});

test('an original unreadable identity failure is retained even if diagnostics succeed', async () => {
  const original = Object.freeze(Object.assign(new Error('injected identity failure'), { code: 'ETIMEDOUT' }));
  const reports = [];
  let calls = 0;
  await assert.rejects(detachWithDiagnostics(captured.mountpoint, {
    ...options,
    hdiutil: () => { calls++; throw busy; },
    info: () => { throw original; },
    inspect: () => ({ state: 'absent' }), report: line => reports.push(line),
  }), error => error === original);
  assert.equal(calls, 1);
  assert.equal(decode(reports[0]).error, original.message);
  assert.equal(decode(reports[0]).code, 'ETIMEDOUT');
  assert.equal(decode(reports[0]).state, 'absent');
});

test('diagnostic subprocess has fixed execution/output bounds and never dumps its output', () => {
  assert.deepEqual(inspectImage(image, { run: (command, args, config) => {
    assert.equal(command, '/usr/bin/hdiutil');
    assert.deepEqual(args, ['info', '-plist']);
    assert.deepEqual(config, {
      encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'],
      timeout: 5000, killSignal: 'SIGKILL', maxBuffer: 1024 * 1024,
    });
    assert.equal(diagnosticTimeout, config.timeout);
    assert.equal(diagnosticMaxBuffer, config.maxBuffer);
    return { status: 0, stdout: xml };
  } }), { state: 'still attached', device });
  for (const result of [
    { error: Object.assign(new Error('injected timeout'), { code: 'ETIMEDOUT' }) },
    { error: Object.assign(new Error('injected buffer overflow'), { code: 'ENOBUFS' }) },
    { status: 1, stderr: 'unrelated details must not be printed' },
    { status: null, signal: 'SIGKILL' },
  ]) {
    assert.throws(() => inspectImage(image, { run: () => result }), error => {
      assert.ok(!error.message.includes('unrelated details'));
      return result.error ? error === result.error : /hdiutil info failed/u.test(error.message);
    });
  }
});

test('a diagnostic that never resolves times out and retains the original failure', async () => {
  const reports = [];
  await assert.rejects(detachWithDiagnostics(captured.mountpoint, {
    ...options, inspect: () => new Promise(() => {}), report: line => reports.push(line),
  }), error => error === busy);
  assert.equal(decode(reports[0]).state, 'unknown/unreadable');
  assert.equal(decode(reports[0]).observation_error, 'identity observation timed out');
});

test('diagnostic output is bounded and a failed reporter cannot mask the original error', async () => {
  const original = Object.freeze(Object.assign(new Error('x\n'.repeat(10000)), { status: 16 }));
  let line;
  await assert.rejects(detachWithDiagnostics(captured.mountpoint, {
    ...options, hdiutil: () => { throw original; },
    inspect: () => { throw new Error('y\n'.repeat(10000)); },
    report: message => { line = message; throw new Error('injected reporter failure'); },
  }), error => error === original);
  assert.ok(Buffer.byteLength(line) < 2048);
  assert.ok(!line.includes('\n'));
  assert.equal(decode(line).error.length, 256);
  assert.equal(decode(line).observation_error.length, 256);
});

test('successful detach and existing absence-based success emit no failure diagnostic', async () => {
  for (const alreadyGone of [false, true]) {
    let inspections = 0, reports = 0;
    await detachWithDiagnostics(captured.mountpoint, {
      ...options,
      hdiutil: () => { if (alreadyGone) throw busy; },
      info: () => ({ images: [] }),
      inspect: () => { inspections++; return { state: 'absent' }; },
      report: () => { reports++; },
    });
    assert.equal(inspections, 0, 'success must not inspect again');
    assert.equal(reports, 0, 'success must not report a failure');
  }
});

test('async reporter rejection is consumed and an unsettled reporter cannot delay failure', { timeout: 1000 }, async () => {
  for (const unsettled of [false, true]) {
    let reports = 0;
    await assert.rejects(detachWithDiagnostics(captured.mountpoint, {
      ...options, inspect: () => ({ state: 'absent' }),
      report: async () => {
        reports++;
        if (unsettled) return new Promise(() => {});
        throw new Error('injected async reporter failure');
      },
    }), error => error === busy);
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(reports, 1);
  }
});

test('all escaped variable fields together have a finite diagnostic output bound', async () => {
  const large = '\u0000'.repeat(10000);
  const original = Object.assign(new Error(large), {
    status: large, signal: large, code: large, stderr: captured.detach.stderr,
  });
  let line;
  await assert.rejects(detachWithDiagnostics(captured.mountpoint, {
    ...options, phase: large, hdiutil: () => { throw original; },
    inspect: () => { throw new Error(large); }, report: message => { line = message; },
  }), error => error === original);
  assert.ok(Buffer.byteLength(line) < 10 * 1024);
  assert.equal(decode(line).state, 'unknown/unreadable');
});

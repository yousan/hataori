import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { retryHdiutil } from '../scripts/hdiutil.mjs';
import { detach } from '../scripts/dmg-detach.mjs';

test('PATH hdiutil stub exercises busy retries and immediate failures', async t => {
  const root = await mkdtemp(path.join(tmpdir(), 'hataori-hdiutil-'));
  const keys = ['PATH', 'HDIUTIL_CALLS', 'HDIUTIL_FAILURES', 'HDIUTIL_STATUS', 'HDIUTIL_MESSAGE', 'HDIUTIL_PARTIAL_IMAGE'];
  const original = Object.fromEntries(keys.map(key => [key, process.env[key]]));
  t.after(async () => {
    for (const key of keys) {
      if (original[key] === undefined) delete process.env[key];
      else process.env[key] = original[key];
    }
    await rm(root, { recursive: true, force: true });
  });
  process.env.PATH = `${fileURLToPath(new URL('fixtures', import.meta.url))}${path.delimiter}${original.PATH}`;
  process.env.HDIUTIL_CALLS = path.join(root, 'calls.json');
  const args = ['image with spaces.dmg', '-o', 'output with spaces.dmg'];
  const scenarios = [
    { name: 'exit 16 twice then success', status: 16, message: 'busy', failures: 2, calls: 3 },
    { name: 'Resource busy twice then success', status: 1, message: 'hdiutil: Resource busy', failures: 2, calls: 3 },
    { name: 'busy exhaustion', status: 16, message: 'busy', failures: 9, calls: 4, error: true },
    { name: 'text busy exhaustion', status: 1, message: 'hdiutil: Resource busy', failures: 9, calls: 4, error: true },
    { name: 'other error fails immediately', status: 5, message: 'Input/output error', failures: 9, calls: 1, error: true },
    { name: 'first attempt succeeds', status: 5, message: '', failures: 0, calls: 1 },
  ];
  const captured = JSON.parse(await readFile(new URL('testdata/convert-eagain.json', import.meta.url), 'utf8'));
  const attachedImage = { images: [{ 'image-path': '/fixture/layout.dmg', 'system-entities': [{ 'dev-entry': '/dev/disk2' }] }] };
  for (const command of ['create', 'convert', 'detach', 'verify']) {
    const eagain = [
      { name: 'captured convert EAGAIN twice then success', status: captured.status, message: captured.stderr.trimEnd(), failures: 2, calls: command === 'convert' ? 3 : 1, error: command !== 'convert' },
      { name: 'captured convert EAGAIN exhaustion', status: captured.status, message: captured.stderr.trimEnd(), failures: 9, calls: command === 'convert' ? 4 : 1, error: true },
      { name: 'generic EAGAIN remains fatal', status: 1, message: 'Resource temporarily unavailable', failures: 9, calls: 1, error: true },
      { name: 'unrelated exit 1 remains fatal', status: 1, message: 'hdiutil: convert failed - Input/output error', failures: 9, calls: 1, error: true },
      { name: 'different exit with same text remains fatal', status: 5, message: captured.stderr.trimEnd(), failures: 9, calls: 1, error: true },
    ];
    for (const scenario of [...(command === 'verify' ? [] : scenarios), ...eagain]) {
      await t.test(`${command}: ${scenario.name}`, async () => {
        await writeFile(process.env.HDIUTIL_CALLS, '[]');
        process.env.HDIUTIL_FAILURES = String(scenario.failures);
        process.env.HDIUTIL_STATUS = String(scenario.status);
        process.env.HDIUTIL_MESSAGE = scenario.message;
        const delays = [], logs = [];
        const options = { sleep: async ms => { delays.push(ms); }, log: message => logs.push(message) };
        const operation = command === 'detach'
          ? detach(args[0], { ...options, image: '/fixture/layout.dmg', info: async () => attachedImage })
          : retryHdiutil([command, ...args], options);
        if (scenario.error) await assert.rejects(operation, error => error.status === scenario.status && error.stderr.includes(scenario.message));
        else await operation;
        const calls = JSON.parse(await readFile(process.env.HDIUTIL_CALLS, 'utf8'));
        assert.equal(calls.length, scenario.calls);
        assert.deepEqual(delays, [1000, 2000, 3000].slice(0, scenario.calls - 1));
        assert.equal(logs.length, scenario.calls - 1);
        for (const [index, call] of calls.entries()) {
          const force = command === 'detach' && index === 3;
          // A detach retry ejects the image's listed device, not the mount point.
          assert.deepEqual(call, command === 'detach'
            ? ['detach', ...(force ? ['-force'] : []), index === 0 ? args[0] : '/dev/disk2']
            : [command, ...args]);
        }
        logs.forEach((line, index) => {
          assert.match(line, new RegExp(`^hdiutil ${command}: busy; retry ${index + 2}/4`));
          assert.ok(line.endsWith(`in ${(index + 1) * 1000}ms`));
        });
        if (command === 'detach' && scenario.calls === 4) assert.match(logs[2], /with -force/u);
        t.diagnostic(`PASS ${command}: ${scenario.name}; calls=${calls.length}, retries=${logs.length}, delays=${delays.join(',') || 'none'}`);
      });
    }
  }
  await t.test('convert preserves a partial image and propagates the next fatal error', async () => {
    await writeFile(process.env.HDIUTIL_CALLS, '[]');
    process.env.HDIUTIL_STATUS = String(captured.status);
    process.env.HDIUTIL_MESSAGE = captured.stderr.trimEnd();
    process.env.HDIUTIL_FAILURES = '2';
    process.env.HDIUTIL_PARTIAL_IMAGE = path.join(root, 'partial.dmg');
    const delays = [], logs = [];
    await assert.rejects(retryHdiutil(['convert', ...args], {
      sleep: async ms => { delays.push(ms); }, log: message => logs.push(message),
    }), error => error.status === 1 && error.stderr === 'hdiutil: convert failed - File exists\n');
    assert.deepEqual(delays, [1000]);
    assert.equal(logs.length, 1);
    assert.equal(JSON.parse(await readFile(process.env.HDIUTIL_CALLS, 'utf8')).length, 2);
    assert.equal(await readFile(process.env.HDIUTIL_PARTIAL_IMAGE, 'utf8'), 'partial image sentinel');
  });
});

test('retries are chosen after each wait and may change arguments but not the command', async () => {
  const failBusy = () => { throw Object.assign(new Error('busy'), { status: 16 }); };
  const steps = [];
  await retryHdiutil(['detach', 'first'], {
    retryArgs: async () => { steps.push('choose'); return ['detach', 'later']; },
    run: (...args) => { steps.push(args); failBusy(); },
    onError: async () => steps.length === 4,
    sleep: async () => { steps.push('wait'); }, log: () => {},
  });
  assert.deepEqual(steps, [['detach', 'first'], 'wait', 'choose', ['detach', 'later']]);
  const calls = [];
  await retryHdiutil(['detach', 'first'], {
    retryArgs: async () => null,
    run: (...args) => { calls.push(args); failBusy(); },
    sleep: async () => {}, log: () => {},
  });
  assert.deepEqual(calls, [['detach', 'first']]);
  for (const retry of [['convert', 'later'], 'detach later', undefined]) {
    calls.length = 0;
    await assert.rejects(retryHdiutil(['detach', 'first'], {
      retryArgs: async () => retry,
      run: (...args) => { calls.push(args); failBusy(); },
      sleep: async () => {}, log: () => {},
    }), /same command/u);
    assert.deepEqual(calls, [['detach', 'first']]);
  }
});

test('unrelated hdiutil commands never retry even for busy', async () => {
  let calls = 0;
  await assert.rejects(retryHdiutil(['verify', 'image.dmg'], {
    run: () => { calls++; throw Object.assign(new Error('busy'), { status: 16 }); },
    sleep: () => assert.fail('verify must not retry'),
  }));
  assert.equal(calls, 1);
});

test('convert rejects diagnostic lookalikes and preserves the original fatal error', async () => {
  const diagnostic = 'hdiutil: convert failed - Resource temporarily unavailable\n';
  for (const fields of [
    { status: 1, stdout: diagnostic },
    { status: 1, stderr: `unrelated error\n${diagnostic}` },
    { status: 1, stderr: `${diagnostic}additional fatal error\n` },
    { status: null, stderr: diagnostic, signal: 'SIGTERM' },
  ]) {
    const fatal = Object.assign(new Error('original error'), fields);
    let calls = 0;
    await assert.rejects(retryHdiutil(['convert', 'source.dmg', '-o', 'output.dmg'], {
      run: () => { calls++; throw fatal; },
      sleep: () => assert.fail('unmatched error must not retry'),
      log: () => assert.fail('unmatched error must not log a retry'),
    }), error => error === fatal);
    assert.equal(calls, 1);
  }
});

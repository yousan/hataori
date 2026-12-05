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
  const keys = ['PATH', 'HDIUTIL_CALLS', 'HDIUTIL_FAILURES', 'HDIUTIL_STATUS', 'HDIUTIL_MESSAGE'];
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
  for (const command of ['create', 'convert', 'detach']) {
    for (const scenario of scenarios) {
      await t.test(`${command}: ${scenario.name}`, async () => {
        await writeFile(process.env.HDIUTIL_CALLS, '[]');
        process.env.HDIUTIL_FAILURES = String(scenario.failures);
        process.env.HDIUTIL_STATUS = String(scenario.status);
        process.env.HDIUTIL_MESSAGE = scenario.message;
        const delays = [], logs = [];
        const options = { sleep: async ms => { delays.push(ms); }, log: message => logs.push(message) };
        const operation = command === 'detach'
          ? detach(args[0], { ...options, mounted: async () => true })
          : retryHdiutil([command, ...args], options);
        if (scenario.error) await assert.rejects(operation, error => error.status === scenario.status && error.stderr.includes(scenario.message));
        else await operation;
        const calls = JSON.parse(await readFile(process.env.HDIUTIL_CALLS, 'utf8'));
        assert.equal(calls.length, scenario.calls);
        assert.deepEqual(delays, [1000, 2000, 3000].slice(0, scenario.calls - 1));
        assert.equal(logs.length, scenario.calls - 1);
        for (const [index, call] of calls.entries()) {
          const force = command === 'detach' && index === 3;
          assert.deepEqual(call, command === 'detach'
            ? ['detach', ...(force ? ['-force'] : []), args[0]]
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
});

test('unrelated hdiutil commands never retry even for busy', async () => {
  let calls = 0;
  await assert.rejects(retryHdiutil(['verify', 'image.dmg'], {
    run: () => { calls++; throw Object.assign(new Error('busy'), { status: 16 }); },
    sleep: () => assert.fail('verify must not retry'),
  }));
  assert.equal(calls, 1);
});

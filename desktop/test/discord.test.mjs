import test from 'node:test';
import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import { PassThrough } from 'node:stream';
import { DiscordConnection } from '../src/discord.mjs';
import { discordAction, origin } from '../src/policy.mjs';
import { installIPC } from '../src/ipc.mjs';

const nonce = 'a'.repeat(32), account = { id: '1000000000000000001', name: 'verified capture account' };
function fixture(consent = async () => true) {
  let valid = true, child, input = '', starts = 0;
  const frame = {}, context = { frame, valid: () => valid };
  const connection = new DiscordConnection({ binary: '/fixture/hataori', root: '/fixture/root', info: async () => ({ status: 'idle' }), consent,
    spawnChild(binary, args, options) {
      starts++; assert.equal(binary, '/fixture/hataori'); assert.deepEqual(args, ['desktop', 'discord', '--root', '/fixture/root']);
      assert.equal(JSON.stringify(options.env).includes('inert-fixture-token'), false); assert.equal(options.shell, false);
      child = Object.assign(new EventEmitter(), { stdin: new PassThrough(), stdout: new PassThrough() });
      child.stdin.on('data', data => { input += data; });
      child.stdin.on('finish', () => queueMicrotask(() => child.emit('close', 0)));
      return child;
    },
  });
  const event = value => child.stdout.write(JSON.stringify(value) + '\n');
  const spawned = async (expected = 1) => { for (let n = 0; n < 12 && starts < expected; n++) await Promise.resolve(); assert.equal(starts, expected); assert.ok(child); };
  const begin = async () => {
    const expected = starts + 1;
    const request = connection.request({ action: 'begin', token: 'inert-fixture-token', channel: '1000000000000000005' }, context);
    await spawned(expected);
    event({ event: 'challenge', nonce, challenge: '!hataori-connect ' + nonce, bot: '1000000000000000007', expires: Date.now() + 290000 });
    return request;
  };
  return { connection, context, begin, spawned, event, get child() { return child; }, get input() { return input; }, get starts() { return starts; }, invalidate() { valid = false; } };
}

test('verified account requires native consent; token is stdin-only and saved outcome is joined', async () => {
  let shown;
  const f = fixture(async value => { shown = value; return true; });
  assert.equal((await f.begin()).status, 'pending');
  assert.match(f.input, /inert-fixture-token/u);
  await assert.rejects(f.connection.request({ action: 'confirm', nonce }, f.context), /Unverified/u);
  f.event({ event: 'verified', nonce, account });
  const confirm = f.connection.request({ action: 'confirm', nonce }, f.context);
  await Promise.resolve(); assert.deepEqual(shown, account);
  assert.match(f.input, /"action":"confirm"/u); assert.match(f.input, /"account":"1000000000000000001"/u);
  let joined = false; confirm.then(() => { joined = true; });
  f.event({ event: 'saved', nonce, account });
  assert.equal(joined, false); f.child.emit('close', 0);
  assert.equal((await confirm).status, 'saved');
  await assert.rejects(f.connection.request({ action: 'confirm', nonce }, f.context));
});

test('saved outcome ends the helper stdin so confirm and Quit return without killing it', async () => {
  const f = fixture();
  await f.begin(); f.event({ event: 'verified', nonce, account });
  let killed = false; f.child.kill = () => { killed = true; };
  const confirm = f.connection.request({ action: 'confirm', nonce }, f.context);
  await Promise.resolve();
  f.event({ event: 'saved', nonce, account });
  // The fixture helper exits only once its stdin ends, like one blocked reading it.
  assert.equal((await confirm).status, 'saved'); assert.equal(f.child.stdin.writableEnded, true);
  await f.connection.cancel(); assert.equal(f.connection.attempt, undefined); assert.equal(killed, false);
});

test('cancellation before/after proof, native refusal, expiry and wrong frame grant nothing', async () => {
  for (const mode of ['before', 'after', 'native', 'expired', 'frame']) {
    const f = fixture(async () => false); await f.begin();
    if (mode !== 'before') f.event({ event: 'verified', nonce, account });
    if (mode === 'expired') f.connection.now = () => Date.now() + 400000;
    if (mode === 'frame') f.invalidate();
    if (mode === 'native') assert.equal((await f.connection.request({ action: 'confirm', nonce }, f.context)).status, 'idle');
    else {
      if (mode === 'expired' || mode === 'frame') await assert.rejects(f.connection.request({ action: 'confirm', nonce }, f.context));
      await f.connection.cancel();
    }
    assert.doesNotMatch(f.input, /"action":"confirm"/u);
  }
});

test('navigation while native consent is open refuses the account association', async () => {
  let answer;
  const f = fixture(() => new Promise(resolve => { answer = resolve; }));
  await f.begin(); f.event({ event: 'verified', nonce, account });
  const confirm = f.connection.request({ action: 'confirm', nonce }, f.context);
  f.invalidate(); await f.connection.cancel(); answer(true);
  await assert.rejects(confirm); assert.doesNotMatch(f.input, /"action":"confirm"/u);
});

test('changed frame refuses consent even before navigation cleanup reaches the helper', async () => {
  let answer;
  const f = fixture(() => new Promise(resolve => { answer = resolve; }));
  await f.begin(); f.event({ event: 'verified', nonce, account });
  const confirm = f.connection.request({ action: 'confirm', nonce }, f.context);
  f.invalidate(); answer(true);
  await assert.rejects(confirm); assert.doesNotMatch(f.input, /"action":"confirm"/u);
});

test('early stdin failure joins its owned helper before returning refusal', async () => {
  const f = fixture();
  const begin = f.connection.request({ action: 'begin', token: 'inert-fixture-token', channel: '1000000000000000005' }, f.context);
  await f.spawned(); f.child.stdin.removeAllListeners('finish');
  let settled = false; begin.catch(() => { settled = true; });
  f.child.stdin.emit('error', new Error('fixture EPIPE'));
  await Promise.resolve(); await Promise.resolve(); assert.equal(settled, false);
  f.child.emit('close', 1); await assert.rejects(begin); assert.equal(settled, true);
});

test('owning frame cancels after challenge even while its begin reply is held before React receives the nonce', async () => {
  const f = fixture(); let release, delivered = false;
  const held = new Promise(resolve => { release = resolve; });
  const begin = f.begin().then(async result => { await held; delivered = true; return result; });
  while (f.connection.attempt?.status !== 'pending') await Promise.resolve();
  const cancelled = await f.connection.request({ action: 'cancel', nonce: '' }, f.context);
  assert.equal(delivered, false); assert.equal(cancelled.status, 'idle'); assert.equal(f.connection.attempt, undefined);
  assert.doesNotMatch(f.input, /"action":"confirm"/u);
  release(); await begin;
});

test('one info read and reserved begin bound concurrency while cancellation bypasses the held read', async () => {
  const f = fixture(); let release, reads = 0;
  f.connection.info = () => { reads++; return new Promise(resolve => { release = resolve; }); };
  const first = f.connection.request({ action: 'begin', token: 'fixture', channel: '1000000000000000005' }, f.context);
  const rejected = assert.rejects(first);
  await Promise.resolve();
  for (let n = 0; n < 10; n++) assert.equal((await f.connection.request({ action: 'status' }, f.context)).status, 'opening');
  await assert.rejects(f.connection.request({ action: 'begin', token: 'fixture', channel: '1000000000000000005' }, f.context));
  assert.equal(reads, 1); assert.equal(f.starts, 0);
  assert.equal((await f.connection.request({ action: 'cancel', nonce: '' }, f.context)).status, 'idle');
  release({ status: 'idle' }); await rejected; assert.equal(f.starts, 0);
});

test('cancel retains reservation until old close joins and old ready cleanup cannot cancel a replacement', async () => {
  const f = fixture();
  const opening = f.connection.request({ action: 'begin', token: 'fixture', channel: '1000000000000000005' }, f.context);
  const refused = assert.rejects(opening);
  await f.spawned(); const old = f.child; old.stdin.removeAllListeners('finish');
  const closing = f.connection.cancel();
  await assert.rejects(f.connection.request({ action: 'begin', token: 'fixture', channel: '1000000000000000005' }, f.context));
  assert.equal(f.starts, 1); old.emit('close', 0); await closing;
  const replacement = f.begin(); await refused;
  assert.equal((await replacement).status, 'pending'); assert.equal(f.child.stdin.writableEnded, false);
  await f.connection.cancel();
});

test('old native consent return cannot cancel a newer attempt', async () => {
  let answer;
  const f = fixture(() => new Promise(resolve => { answer = resolve; }));
  await f.begin(); f.event({ event: 'verified', nonce, account });
  const oldConfirm = f.connection.request({ action: 'confirm', nonce }, f.context);
  const refused = assert.rejects(oldConfirm);
  await f.connection.cancel();
  await f.begin(); const replacement = f.connection.attempt;
  answer(true); await refused;
  assert.equal(f.connection.attempt, replacement); assert.equal(f.child.stdin.writableEnded, false);
  await f.connection.cancel();
});

test('connection IPC is exact-frame, fixed-field and cancels on navigation without generic credential authority', async () => {
  const handlers = new Map(), contents = Object.assign(new EventEmitter(), { mainFrame: { url: origin + '/' } });
  let cancelled = 0, context;
  const dispose = installIPC({ handle: (name, fn) => handlers.set(name, fn), removeHandler: name => handlers.delete(name) }, contents, {
    discord: async (_value, valueContext) => { context = valueContext; return { status: 'idle' }; }, cancelDiscord: () => { cancelled++; },
  });
  const invoke = (request, frame = contents.mainFrame) => handlers.get('hataori:discord:request')({ sender: contents, senderFrame: frame }, request);
  assert.throws(() => invoke({ action: 'status' }, { url: origin + '/' }));
  for (const request of [{ action: 'confirm', nonce, account: account.id }, { action: 'begin', token: 'fixture', channel: '/path' }, { action: 'status', root: '/other' }]) assert.throws(() => discordAction(request));
  await invoke({ action: 'status' }); assert.equal(context.valid(), true);
  contents.emit('did-start-navigation', {}, origin + '/', false, true);
  assert.equal(context.valid(), false); assert.equal(cancelled, 1); dispose();
});

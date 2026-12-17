import assert from 'node:assert/strict';
import { createHash, randomBytes } from 'node:crypto';
import { appendFile, mkdtemp, open, readFile, readdir, rename, rm, truncate, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { adoptUpdatePayloadFile } from '../src/update-file-reader.mjs';
import { verifyUpdatePayload, UPDATE_PAYLOAD_CHUNK_BYTES } from '../src/update-payload.mjs';

const digest = data => createHash('sha256').update(data).digest('hex');
// Compare large byte arrays by digest so a failure does not render a huge diff.
const sameBytes = (actual, wanted, message) => assert.equal(digest(actual), digest(wanted), message);
const expected = (data, signal = new AbortController().signal) => ({ sourceIdentity: 'disposable-payload',
  sha256: digest(data), byteLength: data.length, maxBytes: data.length + 1, signal });
const payload = randomBytes(UPDATE_PAYLOAD_CHUNK_BYTES * 3 + 17);
const unrelatedBytes = Buffer.from('unrelated file');

// A disposable directory holding the payload and an unrelated file. The
// returned handle is real; its read/close are wrapped only to record calls.
async function fixture(t, data = payload) {
  const dir = await mkdtemp(join(tmpdir(), 'hataori-update-file-reader-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const path = join(dir, 'payload.bin');
  const unrelated = join(dir, 'unrelated.bin');
  await writeFile(path, data);
  await writeFile(unrelated, unrelatedBytes);
  const handle = await open(path, 'r');
  t.after(() => handle.close().catch(() => {}));
  const calls = { reads: [], closes: 0 };
  const realRead = handle.read.bind(handle);
  const realClose = handle.close.bind(handle);
  handle.read = (...args) => { calls.reads.push(args[2]); return realRead(...args); };
  handle.close = () => { calls.closes++; return realClose(); };
  return { dir, path, unrelated, handle, calls };
}

async function assertUntouched(f, source = payload, names = ['payload.bin', 'unrelated.bin']) {
  sameBytes(await readFile(f.path), source, 'source changed');
  sameBytes(await readFile(f.unrelated), unrelatedBytes, 'unrelated file changed');
  assert.deepEqual((await readdir(f.dir)).sort(), names);
}

test('exact file bytes verify through bounded partial reads and release the descriptor once', async t => {
  const f = await fixture(t);
  const receipt = await verifyUpdatePayload(adoptUpdatePayloadFile(f.handle), expected(payload));
  assert.deepEqual(receipt, { sourceIdentity: 'disposable-payload', sha256: digest(payload), byteLength: payload.length,
    maxBytes: payload.length + 1 });
  // Several reads, none larger than one chunk: the file is never buffered whole.
  assert(f.calls.reads.length >= 5);
  assert(f.calls.reads.every(n => n > 0 && n <= UPDATE_PAYLOAD_CHUNK_BYTES));
  assert.equal(f.calls.closes, 1);
  assert.equal(f.handle.fd, -1);
  await assertUntouched(f);
});

test('reads honor maxBytes with actual partial reads at EOF', async t => {
  const data = Buffer.from('0123456789');
  const f = await fixture(t, data);
  const reader = adoptUpdatePayloadFile(f.handle);
  const signal = new AbortController().signal;
  const chunks = [];
  for (;;) {
    const { done, value } = await reader.read({ maxBytes: 4, signal });
    if (done) { assert.equal(value, undefined); break; }
    chunks.push(Buffer.from(value));
  }
  assert.deepEqual(chunks.map(String), ['0123', '4567', '89']);
  assert.deepEqual(f.calls.reads, [4, 4, 4, 4]);
  await reader.close();
  await reader.close();
  assert.equal(f.calls.closes, 1);
  await assert.rejects(reader.read({ maxBytes: 4, signal }), /Payload reader closed/u);
  assert.equal(f.calls.reads.length, 4);
  await assertUntouched(f, data);
});

test('the read bound is enforced on the descriptor, not only on returned bytes', async t => {
  const f = await fixture(t);
  const reader = adoptUpdatePayloadFile(f.handle);
  const signal = new AbortController().signal;
  const first = await reader.read({ maxBytes: 3, signal });
  assert.equal(first.value.length, 3);
  sameBytes(first.value, payload.subarray(0, 3));
  const second = await reader.read({ maxBytes: 5, signal });
  assert.equal(second.value.length, 5);
  sameBytes(second.value, payload.subarray(3, 8));
  assert.deepEqual(f.calls.reads, [3, 5]);
  for (const maxBytes of [0, -1, 1.5, UPDATE_PAYLOAD_CHUNK_BYTES + 1, '3', undefined]) {
    await assert.rejects(reader.read({ maxBytes, signal }), /Invalid payload read request/u);
  }
  await assert.rejects(reader.read({ maxBytes: 3 }), /Invalid payload read request/u);
  assert.equal(f.calls.reads.length, 2);
  await reader.close();
  assert.equal(f.calls.closes, 1);
});

test('replacing the original pathname cannot redirect an already opened reader', async t => {
  const f = await fixture(t);
  const replacement = Buffer.from('replacement written after the descriptor was opened');
  const staged = join(f.dir, 'staged.bin');
  await writeFile(staged, replacement);
  await rename(staged, f.path);
  const receipt = await verifyUpdatePayload(adoptUpdatePayloadFile(f.handle), expected(payload));
  assert.equal(receipt.sha256, digest(payload));
  assert.equal(f.calls.closes, 1);
  await assertUntouched(f, replacement);
});

test('truncation, growth and content changes through the open descriptor never verify', async t => {
  const mutations = {
    truncated: path => truncate(path, payload.length - 1),
    grown: path => appendFile(path, '!'),
    changed: async path => { const h = await open(path, 'r+'); await h.write(Uint8Array.of(payload[70000] ^ 1), 0, 1, 70000); await h.close(); },
  };
  for (const [name, mutate] of Object.entries(mutations)) {
    const f = await fixture(t);
    await mutate(f.path);
    const after = await readFile(f.path);
    await assert.rejects(verifyUpdatePayload(adoptUpdatePayloadFile(f.handle), expected(payload)),
      /Payload (length|checksum) mismatch/u, name);
    assert.equal(f.calls.closes, 1, name);
    assert.equal(f.handle.fd, -1, name);
    await assertUntouched(f, after);
  }
});

test('cancellation and deadlines stop further reads and release the descriptor once', async t => {
  for (const when of ['before', 'during', 'deadline']) {
    const f = await fixture(t);
    const controller = new AbortController();
    if (when === 'before') controller.abort();
    const wrapped = f.handle.read;
    f.handle.read = (...args) => {
      const result = wrapped(...args);
      if (when === 'during' && f.calls.reads.length === 2) controller.abort();
      return result;
    };
    const signal = controller.signal;
    if (when === 'deadline') {
      const realRead = f.handle.read;
      // A deadline armed by the first read expires while that read is still
      // pending. Arming it there keeps the expected read count independent of
      // setup time, and the referenced timer keeps the event loop alive.
      f.handle.read = async (...args) => {
        const result = await realRead(...args);
        await new Promise(resolve => {
          signal.addEventListener('abort', resolve, { once: true });
          setTimeout(() => controller.abort(new DOMException('payload read deadline', 'TimeoutError')), 20);
        });
        return result;
      };
    }
    const reader = adoptUpdatePayloadFile(f.handle);
    await assert.rejects(verifyUpdatePayload(reader, expected(payload, signal)), { name: when === 'deadline' ? 'TimeoutError' : 'AbortError' });
    const reads = f.calls.reads.length;
    if (when === 'before') assert.equal(reads, 0);
    if (when === 'during') assert.equal(reads, 2);
    if (when === 'deadline') assert.equal(reads, 1);
    await assert.rejects(reader.read({ maxBytes: 1, signal: new AbortController().signal }), /Payload reader closed/u);
    assert.equal(f.calls.reads.length, reads);
    assert.equal(f.calls.closes, 1, when);
    assert.equal(f.handle.fd, -1, when);
    await assertUntouched(f);
  }
});

test('close errors fail verification of exact bytes and are not retried', async t => {
  const f = await fixture(t);
  const realClose = f.handle.close;
  f.handle.close = async () => { await realClose(); throw new Error('close failed'); };
  const reader = adoptUpdatePayloadFile(f.handle);
  await assert.rejects(verifyUpdatePayload(reader, expected(payload)), /close failed/u);
  await assert.rejects(reader.close(), /close failed/u);
  assert.equal(f.calls.closes, 1);
  assert.equal(f.handle.fd, -1);
  await assertUntouched(f);
});

test('read errors stop the reader and still release the descriptor once', async t => {
  const f = await fixture(t);
  const realRead = f.handle.read;
  f.handle.read = async (...args) => {
    if (f.calls.reads.length === 0) { f.calls.reads.push(args[2]); throw new Error('read failed'); }
    return realRead(...args);
  };
  const reader = adoptUpdatePayloadFile(f.handle);
  const signal = new AbortController().signal;
  await assert.rejects(reader.read({ maxBytes: 8, signal }), /read failed/u);
  await assert.rejects(reader.read({ maxBytes: 8, signal }), /read failed/u);
  assert.equal(f.calls.reads.length, 1);
  await reader.close();
  assert.equal(f.calls.closes, 1);
  await assertUntouched(f);
});

test('a descriptor that is not a regular file is refused and released', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'hataori-update-file-reader-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const handle = await open(dir, 'r');
  t.after(() => handle.close().catch(() => {}));
  await assert.rejects(verifyUpdatePayload(adoptUpdatePayloadFile(handle), expected(payload)), /not a regular file/u);
  assert.equal(handle.fd, -1);
  assert.deepEqual(await readdir(dir), []);
});

test('ownership transfers once and only for an open descriptor', async t => {
  const f = await fixture(t);
  const reader = adoptUpdatePayloadFile(f.handle);
  assert.throws(() => adoptUpdatePayloadFile(f.handle), /already adopted/u);
  for (const value of [undefined, null, 3, '/path/to/payload', {}, { fd: 3 }]) {
    assert.throws(() => adoptUpdatePayloadFile(value), /Invalid payload file descriptor/u);
  }
  await reader.close();
  assert.equal(f.calls.closes, 1);
  // A closed handle (fd -1) cannot be adopted.
  const g = await fixture(t);
  await g.handle.close();
  assert.throws(() => adoptUpdatePayloadFile(g.handle), /Invalid payload file descriptor/u);
});

test('a receipt does not stop later external mutation of the source', async t => {
  const f = await fixture(t);
  const receipt = await verifyUpdatePayload(adoptUpdatePayloadFile(f.handle), expected(payload));
  await appendFile(f.path, 'later');
  assert.deepEqual(receipt, { sourceIdentity: 'disposable-payload', sha256: digest(payload), byteLength: payload.length,
    maxBytes: payload.length + 1 });
  assert.notEqual(digest(await readFile(f.path)), receipt.sha256);
});

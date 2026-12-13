import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { test } from 'node:test';
import { verifyUpdatePayload, UPDATE_PAYLOAD_CHUNK_BYTES } from '../src/update-payload.mjs';

const bytes = Buffer.from('normalized offline payload bytes');
const digest = data => createHash('sha256').update(data).digest('hex');
const expected = (data = bytes) => ({ sourceIdentity: 'candidate-A', sha256: digest(data), byteLength: data.length,
  maxBytes: data.length, signal: new AbortController().signal });
function source(data = bytes, partial = 3) {
  return { reads: 0, closes: 0, requests: [], offset: 0,
    async read({ maxBytes, signal }) {
      this.reads++; this.requests.push(maxBytes); signal.throwIfAborted();
      if (this.offset === data.length) return { done: true };
      const end = Math.min(data.length, this.offset + partial, this.offset + maxBytes);
      const value = data.subarray(this.offset, end); this.offset = end;
      return { done: false, value };
    },
    async close() { this.closes++; },
  };
}

test('complete exact bytes verify with bounded partial reads and a source-bound receipt', async () => {
  for (const size of [1, 3, UPDATE_PAYLOAD_CHUNK_BYTES]) {
    const data = Buffer.alloc(UPDATE_PAYLOAD_CHUNK_BYTES * 2 + 13, 7);
    const reader = source(data, size);
    const result = await verifyUpdatePayload(reader, expected(data));
    assert.deepEqual(result, { sourceIdentity: 'candidate-A', sha256: digest(data), byteLength: data.length, maxBytes: data.length });
    assert(Object.isFrozen(result));
    assert(reader.requests.every(n => n > 0 && n <= UPDATE_PAYLOAD_CHUNK_BYTES));
    assert.equal(reader.requests.at(-1), 1);
    assert.equal(reader.closes, 1);
    assert.equal(data[0], 7);
  }
});

test('empty, truncated, changed and growing streams never succeed', async () => {
  for (const data of [Buffer.alloc(0), bytes.subarray(0, -1), Buffer.from('x'.repeat(bytes.length)), Buffer.concat([bytes, Buffer.from('!')])]) {
    const reader = source(data);
    await assert.rejects(verifyUpdatePayload(reader, expected()));
    assert.equal(reader.closes, 1);
    assert(reader.offset <= bytes.length + 1);
  }
  const reader = source();
  await assert.rejects(verifyUpdatePayload(reader, { ...expected(), maxBytes: bytes.length - 1 }));
  assert.equal(reader.reads, 0);
  assert.equal(reader.closes, 1);
});

test('bytes on the end-of-stream read after a complete payload are refused', async () => {
  for (const extra of [Uint8Array.of(0), Buffer.from('!!')]) {
    const reader = source(bytes, bytes.length);
    reader.read = async function () {
      return this.reads++ === 0 ? { done: false, value: bytes } : { done: true, value: extra };
    };
    await assert.rejects(verifyUpdatePayload(reader, expected()), /Invalid payload EOF/u);
    assert.equal(reader.reads, 2);
    assert.equal(reader.closes, 1);
  }
});

test('matching digest cannot excuse a shorter stream than the declared length', async () => {
  const reader = source(bytes);
  await assert.rejects(verifyUpdatePayload(reader, { ...expected(), byteLength: bytes.length + 1, maxBytes: bytes.length + 1 }), /length mismatch/u);
  assert.equal(reader.closes, 1);
});

test('malformed expectations are refused before consumption and reader is released', async () => {
  for (const patch of [{ sha256: 'A'.repeat(64) }, { sha256: 1 }, { sha256: 'a'.repeat(63) }, { sourceIdentity: '' },
    { byteLength: 0 }, { byteLength: -1 }, { byteLength: 1.5 }, { byteLength: Number.MAX_SAFE_INTEGER + 1 },
    { maxBytes: Infinity }, { maxBytes: '100' }, { signal: undefined }]) {
    const reader = source();
    await assert.rejects(verifyUpdatePayload(reader, { ...expected(), ...patch }));
    assert.equal(reader.reads, 0);
    assert.equal(reader.closes, 1);
  }
});

test('invalid, stalled and oversized reader results stop consumption', async () => {
  for (const chunk of [null, {}, { done: 'false' }, { done: false, value: 'text' }, { done: false },
    { done: false, value: Buffer.alloc(0) }, { done: false, value: Buffer.alloc(UPDATE_PAYLOAD_CHUNK_BYTES + 1) },
    { done: true, value: bytes }]) {
    const reader = source(); reader.read = async function () { this.reads++; return chunk; };
    await assert.rejects(verifyUpdatePayload(reader, expected()));
    assert.equal(reader.reads, 1); assert.equal(reader.closes, 1);
  }
});

test('reader chunks larger than the requested bound are refused after one read', async () => {
  const data = Buffer.alloc(UPDATE_PAYLOAD_CHUNK_BYTES * 4, 7);
  const reader = source(data);
  reader.read = async function ({ maxBytes }) {
    this.requests.push(maxBytes);
    return this.reads++ === 0 ? { done: false, value: data } : { done: true };
  };
  await assert.rejects(verifyUpdatePayload(reader, expected(data)), /Payload length mismatch/u);
  assert.deepEqual(reader.requests, [UPDATE_PAYLOAD_CHUNK_BYTES]);
  assert.equal(reader.reads, 1);
  assert.equal(reader.closes, 1);
});

test('cancellation before, during and after reads cannot yield success', async () => {
  for (const when of ['before', 'read', 'eof', 'close']) {
    const controller = new AbortController();
    const reader = source(bytes, bytes.length);
    const read = reader.read.bind(reader);
    reader.read = async options => {
      const result = await read(options);
      if (when === 'read' || when === 'eof' && result.done) controller.abort();
      return result;
    };
    reader.close = async function () { this.closes++; if (when === 'close') controller.abort(); };
    if (when === 'before') controller.abort();
    await assert.rejects(verifyUpdatePayload(reader, { ...expected(), signal: controller.signal }), { name: 'AbortError' });
    assert.equal(reader.closes, 1);
    if (when === 'before') assert.equal(reader.reads, 0);
    if (when === 'read') assert.equal(reader.reads, 1);
  }
});

test('pending reads honor supplied deadline cancellation and are released', async () => {
  const controller = new AbortController();
  let entered;
  const reading = new Promise(resolve => { entered = resolve; });
  const reader = source();
  reader.read = ({ signal }) => new Promise((resolve, reject) => {
    signal.addEventListener('abort', () => reject(signal.reason), { once: true }); entered();
  });
  const result = verifyUpdatePayload(reader, { ...expected(), signal: controller.signal });
  await reading; controller.abort(new Error('deadline'));
  await assert.rejects(result, /deadline/u);
  assert.equal(reader.closes, 1);
});

test('source or close failures never produce a receipt', async () => {
  for (const operation of ['read', 'close']) {
    const reader = source();
    reader[operation] = async () => { throw new Error(operation + ' failed'); };
    await assert.rejects(verifyUpdatePayload(reader, expected()), new RegExp(operation + ' failed', 'u'));
    if (operation === 'read') assert.equal(reader.closes, 1);
  }
});

test('uses actual typed-array bytes rather than overridable size properties', async () => {
  class MisreportedBytes extends Uint8Array { get byteLength() { return 3; } }
  const value = new MisreportedBytes([1, 2]);
  const reader = source();
  reader.read = async function () { return this.reads++ === 0 ? { done: false, value } : { done: true }; };
  await assert.rejects(verifyUpdatePayload(reader, { ...expected(value), byteLength: 3, maxBytes: 3 }), /length mismatch/u);
  assert.equal(reader.closes, 1);
});

test('reads each result value once, keeping hashed bytes and counted bytes identical', async () => {
  const reader = source();
  reader.read = async function () {
    if (this.reads++) return { done: true };
    let accesses = 0;
    return { done: false, get value() { return accesses++ === 0 ? bytes : Buffer.from('different'); } };
  };
  assert.equal((await verifyUpdatePayload(reader, expected())).sha256, digest(bytes));
  assert.equal(reader.closes, 1);
});

test('expectation access failure still releases the transferred reader', async () => {
  const reader = source();
  await assert.rejects(verifyUpdatePayload(reader, { get sourceIdentity() { throw new Error('expectation failed'); } }), /expectation failed/u);
  assert.equal(reader.reads, 0); assert.equal(reader.closes, 1);
});

test('immediate finite reads yield to scheduled cancellation before completion', async () => {
  const controller = new AbortController();
  const data = Buffer.alloc(4096, 1);
  const reader = source(data, 1);
  const read = reader.read.bind(reader);
  reader.read = options => {
    if (!reader.reads) setImmediate(() => controller.abort(new Error('scheduled deadline')));
    return read(options);
  };
  await assert.rejects(verifyUpdatePayload(reader, { ...expected(data), signal: controller.signal }), /scheduled deadline/u);
  assert(reader.reads <= 64); assert.equal(reader.closes, 1);
});

test('shared backing cannot change the measured view during hashing', async () => {
  class HiddenSharedBytes extends Uint8Array { get buffer() { return new ArrayBuffer(1); } }
  for (const value of [new Uint8Array(new SharedArrayBuffer(1)),
    new Uint8Array(new SharedArrayBuffer(1, { maxByteLength: 2 })),
    new HiddenSharedBytes(new SharedArrayBuffer(1, { maxByteLength: 2 }))]) {
    const reader = source();
    reader.read = async function () { return this.reads++ === 0 ? { done: false, value } : { done: true }; };
    await assert.rejects(verifyUpdatePayload(reader, expected(value)), /Shared payload bytes refused/u);
    assert.equal(reader.closes, 1);
  }
});

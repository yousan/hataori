import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { decodeUpdateManifest } from '../src/update-manifest.mjs';
import { verifyUpdatePayload, UPDATE_PAYLOAD_CHUNK_BYTES } from '../src/update-payload.mjs';
import { updateReleaseIdentity } from '../src/update-compatibility.mjs';

const names = ['hataori', 'hataori-desktop-transport'];
const digest = bytes => createHash('sha256').update(bytes).digest('hex');
const encode = manifest => Buffer.from(JSON.stringify(manifest));

// Generated local domain fixtures, not captured service output or executables.
// Equal lengths ensure file swaps fail on the digest, not an incidental size.
// These unsigned bytes prove no provenance: maintainer-only manual delivery
// and external signing/distribution gates remain outside this test's scope.
function fixture(arch = 'arm64') {
  const byteLength = UPDATE_PAYLOAD_CHUNK_BYTES * 2 + 17;
  const inputs = Object.fromEntries(names.map((name, index) => [name, {
    bytes: Buffer.from(Array.from({ length: byteLength }, (_, i) => (i * 13 + index * 71) % 256)),
    byteLength, maxBytes: byteLength, sourceIdentity: `offline-${arch}-${name}`,
  }]));
  const manifest = { format: 1, version: '1.2.3', commit: 'a'.repeat(40), platform: 'darwin', arch,
    schema: 7, control_protocol: '4.8', host_capability: 'input-batch-v1',
    files: Object.fromEntries(names.map(name => [name, digest(inputs[name].bytes)])) };
  return { manifest: decodeUpdateManifest(encode(manifest)), inputs };
}

function source(bytes, { eof = async () => {}, close = async () => {}, read = () => {} } = {}) {
  return { offset: 0, requests: [], eof: false, closes: 0, closed: false,
    async read({ maxBytes, signal }) {
      signal.throwIfAborted();
      this.requests.push(maxBytes);
      read(this);
      if (this.offset === bytes.length) {
        await eof();
        this.eof = true;
        return { done: true };
      }
      const end = Math.min(bytes.length, this.offset + maxBytes, this.offset + 19001);
      const value = bytes.subarray(this.offset, end);
      this.offset = end;
      return { done: false, value };
    },
    async close() { this.closes++; await close(); this.closed = true; },
  };
}

// Test composition only: receipts are recorded after the real verifier returns.
// The result describes byte equality for this exact candidate, never signature
// verification, installation authority or #1530's compatibility decision.
async function checkFiles(manifest, inputs, readers, receipts = new Map(), verify = verifyUpdatePayload,
  signal = new AbortController().signal) {
  for (const name of names) {
    const { sourceIdentity, byteLength, maxBytes } = inputs[name];
    const receipt = await verify(readers[name], { sourceIdentity, byteLength, maxBytes, signal,
      sha256: manifest.files[name] });
    receipts.set(name, receipt);
  }
  return { releaseIdentity: updateReleaseIdentity(manifest), receipts };
}

const readersFor = inputs => Object.fromEntries(names.map(name => [name, source(inputs[name].bytes)]));

for (const arch of ['arm64', 'x64']) test(`decoded ${arch} manifest binds both files to bounded source receipts`, async () => {
  const { manifest, inputs } = fixture(arch);
  const readers = readersFor(inputs);
  const result = await checkFiles(manifest, inputs, readers);
  assert.equal(result.releaseIdentity, updateReleaseIdentity(manifest));
  assert.notEqual(result.releaseIdentity, null);
  assert.equal(result.receipts.size, 2);
  for (const name of names) {
    const { sourceIdentity, byteLength, maxBytes, bytes } = inputs[name];
    const receipt = result.receipts.get(name), reader = readers[name];
    assert.deepEqual(receipt, { sourceIdentity, byteLength, maxBytes, sha256: digest(bytes) });
    assert.equal(receipt.sha256, manifest.files[name]);
    assert(Object.isFrozen(receipt));
    assert.equal(reader.offset, byteLength);
    assert.equal(reader.eof, true);
    assert.equal(reader.closed, true);
    assert.equal(reader.closes, 1);
    assert(reader.requests.every(n => n > 0 && n <= UPDATE_PAYLOAD_CHUNK_BYTES));
    assert.equal(reader.requests.at(-1), 1);
  }
});

test('no file receipt before exact EOF and successful close, and no candidate after only one file', { timeout: 5000 }, async () => {
  const { manifest, inputs } = fixture();
  const receipts = new Map(), readers = readersFor(inputs);
  const atEOF = Promise.withResolvers(), releaseEOF = Promise.withResolvers();
  const atClose = Promise.withResolvers(), releaseClose = Promise.withResolvers();
  const atSecondClose = Promise.withResolvers(), releaseSecondClose = Promise.withResolvers();
  readers[names[0]] = source(inputs[names[0]].bytes, {
    eof: async () => { atEOF.resolve(); await releaseEOF.promise; },
    close: async () => { atClose.resolve(); await releaseClose.promise; },
  });
  readers[names[1]] = source(inputs[names[1]].bytes, {
    close: async () => { atSecondClose.resolve(); await releaseSecondClose.promise; },
  });
  let candidate;
  const pending = checkFiles(manifest, inputs, readers, receipts).then(result => { candidate = result; });
  try {
    await atEOF.promise;
    assert.equal(readers[names[0]].offset, inputs[names[0]].byteLength);
    assert.equal(receipts.size, 0);
    assert.equal(candidate, undefined);
    releaseEOF.resolve();
    await atClose.promise;
    assert.equal(readers[names[0]].eof, true);
    assert.equal(receipts.size, 0);
    assert.equal(candidate, undefined);
    releaseClose.resolve();
    await atSecondClose.promise;
    assert.deepEqual([...receipts.keys()], [names[0]]);
    assert.equal(candidate, undefined);
  } finally {
    releaseEOF.resolve(); releaseClose.resolve(); releaseSecondClose.resolve();
    await pending;
  }
  assert.equal(candidate.receipts.size, 2);
});

async function rejectsChangedFile(name, change, verify = verifyUpdatePayload) {
  const { manifest, inputs } = fixture();
  const readers = readersFor(inputs), receipts = new Map();
  const controller = new AbortController();
  const { candidate = manifest, error } = change({ manifest, inputs, readers, controller }) ?? {};
  let result;
  await assert.rejects(async () => {
    result = await checkFiles(candidate, inputs, readers, receipts, verify, controller.signal);
  }, error);
  assert.equal(result, undefined);
  assert.equal(receipts.has(name), false);
  assert.equal(readers[name].closes, 1);
  if (name === names[1]) assert.deepEqual([...receipts.keys()], [names[0]]);
  return { inputs, readers };
}

const otherName = name => names.find(other => other !== name);
const swapPayload = name => ({ inputs, readers }) => {
  readers[name] = source(inputs[otherName(name)].bytes);
  return { error: /Payload checksum mismatch/u };
};
const swapDigest = name => ({ manifest }) => ({
  candidate: decodeUpdateManifest(encode({ ...manifest, files: {
    ...manifest.files, [name]: manifest.files[otherName(name)],
  } })), error: /Payload checksum mismatch/u,
});

for (const name of names) {
  test(`${name}: swapped payload rejected against its decoded manifest digest`, () => rejectsChangedFile(name, swapPayload(name)));
  test(`${name}: other file's expected digest rejected`, () => rejectsChangedFile(name, swapDigest(name)));
  test(`${name}: same-length tampering rejected`, () => rejectsChangedFile(name, ({ inputs, readers }) => {
    const bytes = Buffer.from(inputs[name].bytes); bytes[bytes.length - 1] ^= 1;
    readers[name] = source(bytes);
    return { error: /Payload checksum mismatch/u };
  }));
  test(`${name}: truncation rejected with independently supplied length`, () => rejectsChangedFile(name, ({ inputs, readers }) => {
    readers[name] = source(inputs[name].bytes.subarray(0, -1));
    return { error: /Payload length mismatch/u };
  }));
  test(`${name}: growth rejected by bounded EOF probe`, async () => {
    const { inputs, readers } = await rejectsChangedFile(name, ({ inputs, readers }) => {
      readers[name] = source(Buffer.concat([inputs[name].bytes, Buffer.from([0])]));
      return { error: /Payload length mismatch/u };
    });
    assert.equal(readers[name].offset, inputs[name].byteLength + 1);
    assert(readers[name].requests.every(n => n > 0 && n <= UPDATE_PAYLOAD_CHUNK_BYTES));
  });
  for (const when of ['read', 'eof', 'close']) {
    test(`${name}: cancellation at ${when} leaves no receipt`, () => rejectsChangedFile(name, ({ inputs, readers, controller }) => {
      readers[name] = source(inputs[name].bytes, {
        [when]: () => controller.abort(new Error('cancelled local source')),
      });
      return { error: /cancelled local source/u };
    }));
  }
  test(`${name}: close failure after matching bytes and EOF leaves no receipt`, async () => {
    const { readers } = await rejectsChangedFile(name, ({ inputs, readers }) => {
      readers[name] = source(inputs[name].bytes, { close: () => { throw new Error('source close failed'); } });
      return { error: /source close failed/u };
    });
    assert.equal(readers[name].eof, true);
    assert.equal(readers[name].closed, false);
  });
}

for (const field of ['version', 'commit', 'arch', ...names]) {
  test(`changed ${field} cannot reuse the previous candidate's byte verification identity`, async () => {
    const { manifest, inputs } = fixture();
    const previous = await checkFiles(manifest, inputs, readersFor(inputs));
    const next = structuredClone(manifest);
    if (field === 'version') next.version = '1.2.4';
    else if (field === 'commit') next.commit = 'b'.repeat(40);
    else if (field === 'arch') next.arch = 'x64';
    else {
      // A self-consistent replacement still establishes byte equality only.
      const bytes = Buffer.from(inputs[field].bytes); bytes[0] ^= 1;
      inputs[field] = { ...inputs[field], bytes };
      next.files[field] = digest(bytes);
    }
    const candidate = decodeUpdateManifest(encode(next));
    const current = await checkFiles(candidate, inputs, readersFor(inputs));
    assert.notEqual(current.releaseIdentity, previous.releaseIdentity);
    assert.equal(current.releaseIdentity, updateReleaseIdentity(candidate));
    assert.equal(previous.releaseIdentity, updateReleaseIdentity(manifest));
    assert.equal(current.receipts.size, 2);
    assert.equal(candidate.verified, undefined);
    assert.equal(current.verifiedIdentity, undefined);
  });
}

test('negative controls: bypassing digest comparison or selecting the other digest fails named rejection tests', async () => {
  const original = await readFile(new URL('../src/update-payload.mjs', import.meta.url), 'utf8');
  const comparison = "if (digest !== sha256) throw new Error('Payload checksum mismatch');";
  assert.equal(original.split(comparison).length, 2, 'locate exactly one real checksum guard');
  const bypassed = original.replace(comparison, '');
  const mutant = await import(`data:text/javascript;base64,${Buffer.from(bypassed).toString('base64')}`);
  for (const name of names) {
    await assert.rejects(rejectsChangedFile(name, swapPayload(name), mutant.verifyUpdatePayload),
      assert.AssertionError, `${name}: swapped payload rejected against its decoded manifest digest`);
    await assert.rejects(rejectsChangedFile(name, swapDigest(name), mutant.verifyUpdatePayload),
      assert.AssertionError, `${name}: other file's expected digest rejected`);
    // Deliberately misbind the expectation while retaining the real verifier.
    // If the named swapped-payload test accepts this, its assertion must fail.
    const { manifest } = fixture();
    const wrongDigest = (reader, expected) => verifyUpdatePayload(reader, {
      ...expected, sha256: manifest.files[otherName(name)],
    });
    await assert.rejects(rejectsChangedFile(name, swapPayload(name), wrongDigest),
      assert.AssertionError, `${name}: swapped payload rejected against its decoded manifest digest (wrong expected digest)`);
  }
});

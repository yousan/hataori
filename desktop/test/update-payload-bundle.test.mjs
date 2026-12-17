import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { updateReleaseIdentity } from '../src/update-compatibility.mjs';
import { decodeUpdateManifest } from '../src/update-manifest.mjs';
import { verifyUpdatePayloadBundle, UPDATE_PAYLOAD_BUNDLE_FILES } from '../src/update-payload-bundle.mjs';
import { UPDATE_PAYLOAD_CHUNK_BYTES } from '../src/update-payload.mjs';

const names = ['hataori', 'hataori-desktop-transport'];
const otherName = name => names.find(other => other !== name);
const digest = bytes => createHash('sha256').update(bytes).digest('hex');
const encode = manifest => Buffer.from(JSON.stringify(manifest));

// Generated local domain fixtures, not captured service output or executables.
// Equal lengths make a file swap fail on the digest, not an incidental size.
// These unsigned bytes prove no provenance: maintainer-only manual delivery
// and external signing/distribution gates remain outside this test's scope.
function fixture({ arch = 'arm64', version = '1.2.3' } = {}) {
  const byteLength = UPDATE_PAYLOAD_CHUNK_BYTES * 2 + 17;
  const inputs = Object.fromEntries(names.map((name, index) => [name, {
    bytes: Buffer.from(Array.from({ length: byteLength }, (_, i) => (i * 13 + index * 71) % 256)),
    byteLength, maxBytes: byteLength, sourceIdentity: `offline-${arch}-${name}`,
  }]));
  const manifest = { format: 1, version, commit: 'a'.repeat(40), platform: 'darwin', arch,
    schema: 7, control_protocol: '4.8', host_capability: 'input-batch-v1',
    files: Object.fromEntries(names.map(name => [name, digest(inputs[name].bytes)])) };
  return { manifest, manifestBytes: encode(manifest), inputs };
}

// An in-memory reader. It keeps its own copy of the bytes so a test can prove
// that verification never changed the source.
function source(bytes, { eof = async () => {}, close = async () => {}, read = () => {} } = {}) {
  const original = Buffer.from(bytes);
  return { bytes, original, offset: 0, requests: [], eof: false, closes: 0, closed: false,
    async read({ maxBytes, signal }) {
      signal.throwIfAborted();
      this.requests.push(maxBytes);
      await read(this);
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

const readersFor = inputs => Object.fromEntries(names.map(name => [name, source(inputs[name].bytes)]));
const payloadsFor = (inputs, readers) => Object.fromEntries(names.map(name => {
  const { sourceIdentity, byteLength, maxBytes } = inputs[name];
  return [name, { reader: readers[name], sourceIdentity, byteLength, maxBytes }];
}));

// Every supplied reader is released exactly once and left unchanged.
function assertReleased(readers) {
  for (const reader of new Set(Object.values(readers))) {
    assert.equal(reader.closes, 1, 'each acquired reader is closed exactly once');
    assert.deepEqual(reader.bytes, reader.original, 'source bytes unchanged');
  }
}

// Runs one bundle verification that must fail. The caller's change gets the
// inputs before the call; everything acquired must be released afterwards.
async function rejectsBundle(change, error, verify = verifyUpdatePayloadBundle) {
  const f = fixture();
  const readers = readersFor(f.inputs);
  const controller = new AbortController();
  const call = { manifestBytes: f.manifestBytes, payloads: payloadsFor(f.inputs, readers), signal: controller.signal };
  change({ ...f, readers, call, controller });
  let result;
  await assert.rejects(async () => { result = await verify(call); }, error);
  assert.equal(result, undefined, 'no bundle result');
  assertReleased(readers);
  return { ...f, readers };
}

async function goodBundle(arch, verify = verifyUpdatePayloadBundle) {
  const { manifest, manifestBytes, inputs } = fixture({ arch });
  const readers = readersFor(inputs);
  const result = await verify({ manifestBytes, payloads: payloadsFor(inputs, readers), signal: new AbortController().signal });
  const decoded = decodeUpdateManifest(manifestBytes);
  assert.notEqual(updateReleaseIdentity(decoded), null);
  assert.equal(result.releaseIdentity, updateReleaseIdentity(decoded));
  assert.deepEqual(result.manifest, decoded);
  assert(Object.isFrozen(result) && Object.isFrozen(result.receipts) && Object.isFrozen(result.manifest));
  assert.deepEqual(Object.keys(result.receipts), names);
  assert.equal(result.verifiedIdentity, undefined, 'byte checks alone never set verifiedIdentity');
  for (const name of names) {
    const { sourceIdentity, byteLength, maxBytes } = inputs[name];
    assert.deepEqual(result.receipts[name], { sourceIdentity, byteLength, maxBytes, sha256: manifest.files[name] });
    assert(Object.isFrozen(result.receipts[name]));
    assert.equal(readers[name].offset, byteLength);
    assert.equal(readers[name].eof, true);
    assert.equal(readers[name].closed, true);
  }
  assertReleased(readers);
}

for (const arch of ['arm64', 'x64']) {
  test(`good ${arch} bundle binds both files to their manifest keys and digests`, () => goodBundle(arch));
}

test('exports exactly the two manifest file keys in order', () => {
  assert.deepEqual(UPDATE_PAYLOAD_BUNDLE_FILES, names);
  assert(Object.isFrozen(UPDATE_PAYLOAD_BUNDLE_FILES));
});

test('no bundle result before both readers reach exact EOF and close successfully', { timeout: 5000 }, async () => {
  const { manifestBytes, inputs } = fixture();
  const gates = names.map(() => ({ atEOF: Promise.withResolvers(), eof: Promise.withResolvers(),
    atClose: Promise.withResolvers(), close: Promise.withResolvers() }));
  const readers = Object.fromEntries(names.map((name, i) => [name, source(inputs[name].bytes, {
    eof: async () => { gates[i].atEOF.resolve(); await gates[i].eof.promise; },
    close: async () => { gates[i].atClose.resolve(); await gates[i].close.promise; },
  })]));
  let result;
  const pending = verifyUpdatePayloadBundle({ manifestBytes, payloads: payloadsFor(inputs, readers),
    signal: new AbortController().signal }).then(value => { result = value; });
  try {
    for (const [i, name] of names.entries()) {
      await gates[i].atEOF.promise;
      assert.equal(readers[name].offset, inputs[name].byteLength);
      assert.equal(result, undefined, `${name}: no result at EOF`);
      gates[i].eof.resolve();
      await gates[i].atClose.promise;
      assert.equal(readers[name].eof, true);
      assert.equal(result, undefined, `${name}: no result before close completes`);
      if (i === 0) assert.equal(readers[names[1]].requests.length, 0, 'second file is read after the first');
      gates[i].close.resolve();
    }
  } finally {
    for (const gate of gates) { gate.eof.resolve(); gate.close.resolve(); }
    await pending;
  }
  assert.deepEqual(Object.keys(result.receipts), names);
});

// Named regressions. The negative controls below run these same bodies
// against mutated sources and require each to fail.
const regressions = {};
const regression = (title, body) => {
  regressions[title] = body;
  test(title, () => body());
};

for (const name of names) {
  regression(`${name}: bad payload with a good ${otherName(name)} yields no bundle`, (verify) =>
    rejectsBundle(({ inputs, readers, call }) => {
      const bytes = Buffer.from(inputs[name].bytes); bytes[bytes.length - 1] ^= 1;
      readers[name] = source(bytes);
      call.payloads[name].reader = readers[name];
    }, /Payload checksum mismatch/u, verify));
}

regression('swapped equal-length binaries yield no bundle', (verify) =>
  rejectsBundle(({ readers, call }) => {
    [readers[names[0]], readers[names[1]]] = [readers[names[1]], readers[names[0]]];
    for (const name of names) call.payloads[name].reader = readers[name];
  }, /Payload checksum mismatch/u, verify));

regression('swapped whole entries yield no bundle', (verify) =>
  rejectsBundle(({ call }) => {
    const { payloads } = call;
    call.payloads = { [names[0]]: payloads[names[1]], [names[1]]: payloads[names[0]] };
  }, /Payload checksum mismatch/u, verify));

for (const name of names) {
  regression(`${name}: good bundle verifies under its own manifest digest`, (verify) => goodBundle('arm64', verify));

  test(`${name}: missing file yields no bundle and releases the other reader unread`, async () => {
    const { readers } = await rejectsBundle(({ readers, call }) => {
      delete call.payloads[name];
      delete readers[name];
    }, /Invalid payload bundle/u);
    assert.equal(readers[otherName(name)].requests.length, 0);
  });

  test(`${name}: entry carrying its own digest is refused unread`, async () => {
    const { readers } = await rejectsBundle(({ manifest, call }) => {
      call.payloads[name].sha256 = manifest.files[name];
    }, /Invalid payload bundle/u);
    for (const other of names) assert.equal(readers[other].requests.length, 0);
  });

  test(`${name}: truncated payload yields no bundle`, () => rejectsBundle(({ inputs, readers, call }) => {
    readers[name] = source(inputs[name].bytes.subarray(0, -1));
    call.payloads[name].reader = readers[name];
  }, /Payload length mismatch/u));

  test(`${name}: grown payload yields no bundle`, async () => {
    const { readers, inputs } = await rejectsBundle(({ inputs, readers, call }) => {
      readers[name] = source(Buffer.concat([inputs[name].bytes, Buffer.from([0])]));
      call.payloads[name].reader = readers[name];
    }, /Payload length mismatch/u);
    assert.equal(readers[name].offset, inputs[name].byteLength + 1, 'bounded one-byte EOF probe');
  });

  test(`${name}: independently supplied length mismatch yields no bundle`, () => rejectsBundle(({ call }) => {
    call.payloads[name].byteLength -= 1;
    call.payloads[name].maxBytes -= 1;
  }, /Payload length mismatch/u));

  for (const when of ['read', 'eof', 'close']) {
    test(`${name}: cancellation at ${when} yields no bundle`, async () => {
      const { readers } = await rejectsBundle(({ inputs, readers, call, controller }) => {
        readers[name] = source(inputs[name].bytes, { [when]: () => controller.abort(new Error('cancelled local source')) });
        call.payloads[name].reader = readers[name];
      }, /cancelled local source/u);
      if (name === names[0]) assert.equal(readers[names[1]].requests.length, 0, 'second file never read');
    });
  }

  test(`${name}: close failure after matching bytes and EOF yields no bundle`, async () => {
    const { readers } = await rejectsBundle(({ inputs, readers, call }) => {
      readers[name] = source(inputs[name].bytes, { close: () => { throw new Error('source close failed'); } });
      call.payloads[name].reader = readers[name];
    }, /source close failed/u);
    assert.equal(readers[name].eof, true);
    assert.equal(readers[name].closed, false);
  });
}

for (const name of names) {
  for (const field of ['sourceIdentity', 'byteLength', 'maxBytes']) {
    test(`${name}: failing ${field} access still releases both readers unread`, async () => {
      const { readers } = await rejectsBundle(({ call }) => {
        const entry = call.payloads[name];
        call.payloads[name] = { ...entry, get [field]() { throw new Error('entry metadata failed'); } };
      }, /entry metadata failed/u);
      for (const other of names) assert.equal(readers[other].requests.length, 0);
    });
  }
}

test('cancellation before the call releases both readers unread', async () => {
  const { readers } = await rejectsBundle(({ controller }) => controller.abort(new Error('cancelled early')), /cancelled early/u);
  for (const name of names) assert.equal(readers[name].requests.length, 0);
});

test('one reader supplied for both files is refused and closed once', async () => {
  const { readers } = await rejectsBundle(({ readers, call }) => {
    readers[names[1]] = readers[names[0]];
    call.payloads[names[1]].reader = readers[names[0]];
  }, /Duplicate payload bundle source/u);
  assert.equal(readers[names[0]].requests.length, 0);
});

test('one source identity supplied for both files is refused unread', async () => {
  const { readers } = await rejectsBundle(({ call }) => {
    call.payloads[names[1]].sourceIdentity = call.payloads[names[0]].sourceIdentity;
  }, /Duplicate payload bundle source/u);
  for (const name of names) assert.equal(readers[name].requests.length, 0);
});

test('an extra file is refused and its reader released too', async () => {
  const extra = source(Buffer.from([1]));
  await rejectsBundle(({ readers, call }) => {
    readers.extra = extra;
    call.payloads.extra = { reader: extra, sourceIdentity: 'offline-extra', byteLength: 1, maxBytes: 1 };
  }, /Invalid payload bundle/u);
  assert.equal(extra.requests.length, 0);
});

test('an invalid manifest releases both readers unread', async () => {
  const { readers } = await rejectsBundle(({ manifest, call }) => {
    call.manifestBytes = encode({ ...manifest, platform: 'linux' });
  }, /Invalid desktop update manifest/u);
  for (const name of names) assert.equal(readers[name].requests.length, 0);
});

test('candidate substitution: another candidate manifest refuses these payloads', () =>
  rejectsBundle(({ call }) => {
    const other = fixture({ version: '1.2.4' });
    // Same shape and lengths, different digests: bytes for one release are
    // not accepted under another release's manifest.
    other.inputs[names[0]].bytes[0] ^= 1;
    call.manifestBytes = encode({ ...other.manifest, files: {
      ...other.manifest.files, [names[0]]: digest(other.inputs[names[0]].bytes) } });
  }, /Payload checksum mismatch/u));

test('candidate substitution: changing manifest bytes during reads keeps the decoded candidate', { timeout: 5000 }, async () => {
  const { manifestBytes, inputs } = fixture();
  const expected = updateReleaseIdentity(decodeUpdateManifest(manifestBytes));
  const replacement = encode({ ...decodeUpdateManifest(manifestBytes), version: '9.9.9' });
  assert.equal(replacement.length, manifestBytes.length);
  const readers = readersFor(inputs);
  readers[names[0]] = source(inputs[names[0]].bytes, { read: () => replacement.copy(manifestBytes) });
  const result = await verifyUpdatePayloadBundle({ manifestBytes, payloads: payloadsFor(inputs, readers),
    signal: new AbortController().signal });
  assert.equal(decodeUpdateManifest(manifestBytes).version, '9.9.9');
  assert.equal(result.releaseIdentity, expected);
  assert.equal(result.manifest.version, '1.2.3');
  assertReleased(readers);
});

test('candidate substitution: the same bytes under another release give another identity, never a reused one', async () => {
  const results = [];
  for (const version of ['1.2.3', '1.2.4']) {
    const { manifestBytes, inputs } = fixture({ version });
    results.push(await verifyUpdatePayloadBundle({ manifestBytes, payloads: payloadsFor(inputs, readersFor(inputs)),
      signal: new AbortController().signal }));
  }
  assert.deepEqual(results[0].receipts, results[1].receipts);
  assert.notEqual(results[0].releaseIdentity, results[1].releaseIdentity);
  for (const result of results) assert.equal(result.releaseIdentity, updateReleaseIdentity(result.manifest));
});

// Behavioral negative controls: the production module with one file check or
// one key/digest binding removed still loads and runs, and the named
// regressions above must fail against it.
const moduleURL = text => `data:text/javascript;base64,${Buffer.from(text).toString('base64')}`;
async function mutant(edits = []) {
  let text = await readFile(new URL('../src/update-payload-bundle.mjs', import.meta.url), 'utf8');
  for (const [from, to] of edits) {
    assert.equal(text.split(from).length, 2, `locate exactly one site: ${from}`);
    text = text.replace(from, to);
  }
  // A data: module cannot resolve relative imports; point them at the real files.
  text = text.replace(/from '\.\/([a-z-]+\.mjs)'/gu, (_, file) => `from '${new URL(`../src/${file}`, import.meta.url).href}'`);
  return (await import(moduleURL(text))).verifyUpdatePayloadBundle;
}

const fileLoop = 'const { source, sourceIdentity, byteLength, maxBytes } = entries.get(name);';
const binding = 'sha256: manifest.files[name] }';
const mutations = {
  [`drop the ${names[0]} check`]: {
    edits: [[fileLoop, `if (name === '${names[0]}') continue; ${fileLoop}`]],
    fail: [`${names[0]}: bad payload with a good ${names[1]} yields no bundle`],
  },
  [`drop the ${names[1]} check`]: {
    edits: [[fileLoop, `if (name === '${names[1]}') continue; ${fileLoop}`]],
    fail: [`${names[1]}: bad payload with a good ${names[0]} yields no bundle`],
  },
  [`bind ${names[0]} to the other digest`]: {
    edits: [[binding, `sha256: manifest.files[name === '${names[0]}' ? '${names[1]}' : name] }`]],
    fail: [`${names[0]}: good bundle verifies under its own manifest digest`],
  },
  [`bind ${names[1]} to the other digest`]: {
    edits: [[binding, `sha256: manifest.files[name === '${names[1]}' ? '${names[0]}' : name] }`]],
    fail: [`${names[1]}: good bundle verifies under its own manifest digest`],
  },
  'cross both key/digest bindings': {
    edits: [[binding, `sha256: manifest.files[name === '${names[0]}' ? '${names[1]}' : '${names[0]}'] }`]],
    fail: ['swapped equal-length binaries yield no bundle', 'swapped whole entries yield no bundle'],
  },
};

test('negative control: the unmutated loaded module passes every named regression', async () => {
  const verify = await mutant();
  for (const body of Object.values(regressions)) await body(verify);
});

for (const [change, { edits, fail }] of Object.entries(mutations)) {
  test(`negative control: ${change} fails a named regression`, async () => {
    const verify = await mutant(edits);
    for (const title of fail) {
      await assert.rejects(regressions[title](verify), title);
    }
  });
}

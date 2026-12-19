import assert from 'node:assert/strict';
import { createHash, randomBytes } from 'node:crypto';
import { mkdtemp, open, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { updateReleaseIdentity } from '../src/update-compatibility.mjs';
import { adoptUpdatePayloadFile } from '../src/update-file-reader.mjs';
import { decodeUpdateManifest } from '../src/update-manifest.mjs';
import { verifyUpdatePayloadBundle } from '../src/update-payload-bundle.mjs';
import { UPDATE_PAYLOAD_CHUNK_BYTES } from '../src/update-payload.mjs';

// The merged file reader and the merged bundle verifier, composed on real
// descriptors: two disposable files are opened, each descriptor is adopted
// once, and the bundle verifier consumes both readers.

const names = ['hataori', 'hataori-desktop-transport'];
const digest = bytes => createHash('sha256').update(bytes).digest('hex');
const encode = manifest => Buffer.from(JSON.stringify(manifest));
// Equal lengths make swapped descriptors fail on the digest, not on the size.
const byteLength = UPDATE_PAYLOAD_CHUNK_BYTES * 2 + 17;
const sentinelBytes = Buffer.from('sentinel: the verifier must never touch this file');
const real = { adopt: adoptUpdatePayloadFile, verify: verifyUpdatePayloadBundle };

// A disposable directory with the two payload files and an unrelated sentinel.
// Random bytes are generated local fixtures, not captured release payloads;
// the manifest is application-owned test data and proves no provenance.
//
// Each file is opened here, before the test acts, and its descriptor stays the
// real FileHandle: read and close are wrapped only to count calls and to let a
// test inject cancellation or a failure. Length and digest come from the bytes
// the test wrote, and the source identity from the opened descriptor's
// fstat, never from what the verifier read.
async function fixture(t) {
  const dir = await mkdtemp(join(tmpdir(), 'hataori-update-file-bundle-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  await writeFile(join(dir, 'sentinel.bin'), sentinelBytes);
  const files = {};
  for (const name of names) {
    const bytes = randomBytes(byteLength);
    const path = join(dir, `${name}.bin`);
    await writeFile(path, bytes);
    const handle = await open(path, 'r');
    const realRead = handle.read.bind(handle);
    const realClose = handle.close.bind(handle);
    // A control that skips cleanup must not leak the descriptor past the test.
    t.after(() => realClose().catch(() => {}));
    const info = await handle.stat();
    assert.equal(info.size, bytes.length);
    const file = { bytes, path, handle, sha256: digest(bytes), byteLength: info.size,
      sourceIdentity: `disposable:${info.dev}:${info.ino}:${name}`,
      reads: 0, closes: 0, onRead: async () => {}, onClosed: async () => {} };
    handle.read = async (...args) => {
      file.reads++;
      await file.onRead(file.reads);
      return realRead(...args);
    };
    handle.close = async () => {
      file.closes++;
      await realClose();
      await file.onClosed();
    };
    files[name] = file;
  }
  assert.notEqual(files[names[0]].sha256, files[names[1]].sha256);
  const manifest = { format: 1, version: '1.2.3', commit: 'a'.repeat(40), platform: 'darwin', arch: 'arm64',
    schema: 7, control_protocol: '4.8', host_capability: 'input-batch-v1',
    files: Object.fromEntries(names.map(name => [name, files[name].sha256])) };
  const controller = new AbortController();
  return { dir, files, manifest, controller };
}

// Adopts each descriptor exactly once and builds the bundle call. Ownership of
// both handles passes to the readers here; the test never reads or closes them.
function bundleCall(f, adopt, { handles = names } = {}) {
  const payloads = Object.fromEntries(names.map((name, i) => {
    const { sourceIdentity, byteLength } = f.files[name];
    return [name, { reader: adopt(f.files[handles[i]].handle), sourceIdentity, byteLength, maxBytes: byteLength }];
  }));
  return { manifestBytes: encode(f.manifest), payloads, signal: f.controller.signal };
}

// Every file in the directory, by name and content digest.
async function snapshot(dir) {
  const entries = (await readdir(dir)).sort();
  return Object.fromEntries(await Promise.all(entries.map(async name => [name, digest(await readFile(join(dir, name)))])));
}

// Each adopted descriptor was released exactly once, read or not.
function assertReleased(f) {
  for (const name of names) {
    assert.equal(f.files[name].closes, 1, `${name}: descriptor closed exactly once`);
    assert.equal(f.files[name].handle.fd, -1, `${name}: descriptor released`);
  }
}

async function rejectsBundle(f, call, error, { verify }) {
  const before = await snapshot(f.dir);
  let result;
  await assert.rejects(async () => { result = await verify(call); }, error);
  assert.equal(result, undefined, 'no bundle result');
  assertReleased(f);
  assert.deepEqual(await snapshot(f.dir), before, 'the verifier wrote, moved or deleted nothing');
}

// A success records byte equality of what was read for this decoded manifest
// and nothing more: the result carries no signature, compatibility,
// installation or verified-identity claim.
async function verifiesBundle(f, call, { verify }) {
  const before = await snapshot(f.dir);
  const result = await verify(call);
  const decoded = decodeUpdateManifest(call.manifestBytes);
  assert.deepEqual(Reflect.ownKeys(result).sort(), ['manifest', 'receipts', 'releaseIdentity']);
  assert.equal(result.verifiedIdentity, undefined, 'byte equality never sets verifiedIdentity');
  assert.equal(result.releaseIdentity, updateReleaseIdentity(decoded));
  assert.deepEqual(result.manifest, decoded);
  assert.deepEqual(Reflect.ownKeys(result.receipts), names);
  for (const name of names) {
    const file = f.files[name];
    // The receipt for this key carries this file's own independently computed
    // length, digest and source identity, and that digest is the manifest's
    // entry under the same key.
    assert.deepEqual(result.receipts[name], { sourceIdentity: file.sourceIdentity, sha256: file.sha256,
      byteLength: file.byteLength, maxBytes: file.byteLength });
    assert.equal(result.receipts[name].sha256, result.manifest.files[name]);
    assert(Object.isFrozen(result.receipts[name]));
    assert(file.reads >= 3, `${name}: read in bounded chunks`);
  }
  assert(Object.isFrozen(result) && Object.isFrozen(result.receipts));
  assertReleased(f);
  assert.deepEqual(await snapshot(f.dir), before, 'the verifier wrote, moved or deleted nothing');
  return result;
}

// Named regressions. The negative controls below run these same bodies
// against mutated production modules and require each listed one to fail.
const regressions = {};
const regression = (title, body) => {
  regressions[title] = body;
  test(title, t => body(t, real));
};

const good = 'two adopted descriptors verify as one bundle and each closes once';
regression(good, async (t, impl) => {
  const f = await fixture(t);
  await verifiesBundle(f, bundleCall(f, impl.adopt), impl);
});

const renamed = 'replacing or moving the original pathnames after open cannot redirect reads';
regression(renamed, async (t, impl) => {
  const f = await fixture(t);
  const call = bundleCall(f, impl.adopt);
  // Replace the first pathname with other bytes, and move the second away
  // and put other bytes at its old name, after both descriptors were opened.
  const staged = join(f.dir, 'staged.bin');
  await writeFile(staged, randomBytes(byteLength));
  await rename(staged, f.files[names[0]].path);
  await rename(f.files[names[1]].path, join(f.dir, 'moved.bin'));
  await writeFile(f.files[names[1]].path, randomBytes(byteLength));
  const replaced = await snapshot(f.dir);
  for (const name of names) assert.notEqual(replaced[`${name}.bin`], f.files[name].sha256);
  await verifiesBundle(f, call, impl);
  assert.deepEqual(await snapshot(f.dir), replaced);
  assert.equal(replaced['sentinel.bin'], digest(sentinelBytes));
  assert.equal(replaced['moved.bin'], f.files[names[1]].sha256);
});

const swapped = 'descriptors swapped between manifest entries yield no bundle';
regression(swapped, async (t, impl) => {
  const f = await fixture(t);
  await rejectsBundle(f, bundleCall(f, impl.adopt, { handles: [names[1], names[0]] }), /Payload checksum mismatch/u, impl);
});

const invalidManifest = 'an invalid manifest yields no bundle and closes both descriptors unread';
regression(invalidManifest, async (t, impl) => {
  const f = await fixture(t);
  f.manifest.platform = 'linux';
  await rejectsBundle(f, bundleCall(f, impl.adopt), /Invalid desktop update manifest/u, impl);
  for (const name of names) assert.equal(f.files[name].reads, 0, `${name}: never read`);
});

const [first, second] = names;
// Checks the second descriptor was never read when the first file failed.
const unreadAfter = (f, name) => {
  if (name === first) assert.equal(f.files[second].reads, 0, 'second descriptor closed unread');
};

for (const name of names) {
  regression(`${name}: wrong manifest digest yields no bundle`, async (t, impl) => {
    const f = await fixture(t);
    f.manifest.files[name] = digest(Buffer.concat([f.files[name].bytes, Buffer.from([0])]));
    await rejectsBundle(f, bundleCall(f, impl.adopt), /Payload checksum mismatch/u, impl);
    unreadAfter(f, name);
  });

  for (const delta of [-1, 1]) {
    regression(`${name}: supplied length ${delta < 0 ? 'short' : 'long'} by one byte yields no bundle`, async (t, impl) => {
      const f = await fixture(t);
      const call = bundleCall(f, impl.adopt);
      call.payloads[name].byteLength += delta;
      call.payloads[name].maxBytes += delta;
      await rejectsBundle(f, call, /Payload length mismatch/u, impl);
      unreadAfter(f, name);
    });
  }

  for (const at of [1, 2]) {
    regression(`${name}: cancellation during descriptor read ${at} yields no bundle`, async (t, impl) => {
      const f = await fixture(t);
      f.files[name].onRead = async n => {
        if (n === at) f.controller.abort(new Error('cancelled local read'));
      };
      await rejectsBundle(f, bundleCall(f, impl.adopt), /cancelled local read/u, impl);
      assert.equal(f.files[name].reads, at, 'no read after cancellation');
      unreadAfter(f, name);
    });
  }

  regression(`${name}: descriptor read failure yields no bundle`, async (t, impl) => {
    const f = await fixture(t);
    f.files[name].onRead = async n => {
      if (n === 2) throw new Error('descriptor read failed');
    };
    await rejectsBundle(f, bundleCall(f, impl.adopt), /descriptor read failed/u, impl);
    unreadAfter(f, name);
  });

  regression(`${name}: descriptor close failure after matching bytes yields no bundle`, async (t, impl) => {
    const f = await fixture(t);
    f.files[name].onClosed = async () => { throw new Error('descriptor close failed'); };
    await rejectsBundle(f, bundleCall(f, impl.adopt), /descriptor close failed/u, impl);
    unreadAfter(f, name);
  });
}

// Behavioral negative controls: a production module with descriptor cleanup
// skipped, or with both receipts bound to one manifest entry, still loads and
// runs, and the listed regressions must fail against it.
const moduleURL = text => `data:text/javascript;base64,${Buffer.from(text).toString('base64')}`;
async function mutant(file, edits = []) {
  let text = await readFile(new URL(`../src/${file}`, import.meta.url), 'utf8');
  for (const [from, to] of edits) {
    assert.equal(text.split(from).length, 2, `locate exactly one site: ${from}`);
    text = text.replace(from, to);
  }
  // A data: module cannot resolve relative imports; point them at the real files.
  text = text.replace(/from '\.\/([a-z-]+\.mjs)'/gu, (_, name) => `from '${new URL(`../src/${name}`, import.meta.url).href}'`);
  return import(moduleURL(text));
}
const readerMutant = async edits => ({ ...real, adopt: (await mutant('update-file-reader.mjs', edits)).adoptUpdatePayloadFile });
const bundleMutant = async edits => ({ ...real, verify: (await mutant('update-payload-bundle.mjs', edits)).verifyUpdatePayloadBundle });

const digestBinding = 'sha256: manifest.files[name] }';
const mutations = {
  'the file reader never releases its descriptor': {
    load: () => readerMutant([['await release();', 'void release;']]),
    fail: [good, invalidManifest],
  },
  'the bundle skips closing readers it did not verify': {
    load: () => bundleMutant([['if (source.closed) continue;', 'continue;']]),
    fail: [invalidManifest, `${first}: cancellation during descriptor read 1 yields no bundle`,
      `${first}: descriptor read failure yields no bundle`],
  },
  [`both receipts are checked against the ${first} entry`]: {
    load: () => bundleMutant([[digestBinding, `sha256: manifest.files[UPDATE_PAYLOAD_BUNDLE_FILES[0]] }`]]),
    fail: [good, renamed],
  },
  [`both receipts are checked against the ${second} entry`]: {
    load: () => bundleMutant([[digestBinding, `sha256: manifest.files[UPDATE_PAYLOAD_BUNDLE_FILES[1]] }`]]),
    fail: [good, renamed],
  },
  [`both receipts are recorded under the ${first} entry`]: {
    load: () => bundleMutant([['receipts[name] = await', 'receipts[UPDATE_PAYLOAD_BUNDLE_FILES[0]] = await']]),
    fail: [good],
  },
};

test('negative control: the unmutated loaded modules pass every named regression', async t => {
  const impl = { adopt: (await readerMutant()).adopt, verify: (await bundleMutant()).verify };
  assert.notEqual(impl.adopt, real.adopt);
  assert.notEqual(impl.verify, real.verify);
  for (const body of Object.values(regressions)) await body(t, impl);
});

for (const [change, { load, fail }] of Object.entries(mutations)) {
  test(`negative control: ${change} fails a named regression`, async t => {
    const impl = await load();
    for (const title of fail) {
      assert(regressions[title], `known regression: ${title}`);
      await assert.rejects(regressions[title](t, impl), title);
    }
  });
}

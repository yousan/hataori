import assert from 'node:assert/strict';
import { test } from 'node:test';
import { decodeUpdateManifest, UPDATE_MANIFEST_MAX_BYTES } from '../src/update-manifest.mjs';

// Normalized format-1 domain data, not service or agent wire captures.
const manifest = () => ({ format: 1, version: '1.02.3-dev.' + 'a'.repeat(40), commit: 'b'.repeat(40),
  platform: 'darwin', arch: 'arm64', schema: 7, control_protocol: '4.08', host_capability: 'input-batch-v1',
  files: { hataori: 'c'.repeat(64), 'hataori-desktop-transport': 'd'.repeat(64) } });
const encode = value => Buffer.from(JSON.stringify(value));

test('preserves exact format-1 identities for both supported architectures', () => {
  for (const arch of ['arm64', 'x64']) {
    const input = { ...manifest(), arch };
    const output = decodeUpdateManifest(encode(input));
    assert.deepEqual(output, input);
    assert(Object.isFrozen(output));
    assert(Object.isFrozen(output.files));
    assert.equal(output.verified, undefined);
  }
});

test('rejects duplicate keys including escaped and nested digest members', () => {
  const original = JSON.stringify(manifest());
  for (const text of [
    original.replace('"format":1', '"format":1,"format":1'),
    original.replace('"hataori":', '"hataori":"' + 'c'.repeat(64) + '","hataori":'),
    original.replace('"hataori":', '"hataori":"' + 'c'.repeat(64) + '","hataor\\u0069":'),
    original.replace('"format":1', '"extra":{"inner":{"a":1,"a":2}},"format":1'),
    original.replace('"format":1', '"extra":[{"a":1,"a":2}],"format":1'),
  ]) assert.throws(() => decodeUpdateManifest(Buffer.from(text)));
});

test('refuses unknown, missing and invalid fields without coercion', () => {
  for (const key of Object.keys(manifest())) {
    const input = manifest(); delete input[key];
    assert.throws(() => decodeUpdateManifest(encode(input)), key);
  }
  for (const [key, values] of Object.entries({ format: [0, 2, '1', null], version: ['', 'v1.2.3', '1.2.3\n', 123],
    commit: ['A'.repeat(40), 'b'.repeat(39), null], platform: ['linux', 'Darwin', null], arch: ['amd64', 'ARM64', null],
    schema: [0, -1, 1.5, Number.MAX_SAFE_INTEGER + 1, '7'], control_protocol: ['0.1', '4', '4.1\n', 4],
    host_capability: ['input-batch-v2', '', null], files: [null, [], {}, { ...manifest().files, extra: 'c'.repeat(64) }] })) {
    for (const value of values) assert.throws(() => decodeUpdateManifest(encode({ ...manifest(), [key]: value })), key);
  }
  for (const name of Object.keys(manifest().files)) {
    for (const digest of ['', 'a'.repeat(63), 'A'.repeat(64), 1]) {
      const input = manifest(); input.files[name] = digest;
      assert.throws(() => decodeUpdateManifest(encode(input)));
    }
  }
  assert.throws(() => decodeUpdateManifest(encode({ ...manifest(), extra: true })));
});

test('accepts only a 40-digit lowercase hex dev suffix on a version', () => {
  const hex = '0123456789abcdef'.repeat(3);
  for (const version of ['1.2.3', '1.2.3-dev.' + hex.slice(0, 40)]) {
    const input = { ...manifest(), version };
    assert.deepEqual(decodeUpdateManifest(encode(input)), input, version);
  }
  for (const version of ['1.2.3-beta', '1.2.3+build', '1.2.3-dev.' + hex.slice(0, 39), '1.2.3-dev.' + hex.slice(0, 41)]) {
    assert.throws(() => decodeUpdateManifest(encode({ ...manifest(), version })), version);
  }
});

test('enforces UTF-8, complete JSON, and inclusive byte bound', () => {
  const data = encode(manifest());
  assert.deepEqual(decodeUpdateManifest(Buffer.concat([data, Buffer.alloc(UPDATE_MANIFEST_MAX_BYTES - data.length, 32)])), manifest());
  for (const input of [Buffer.concat([data, Buffer.alloc(UPDATE_MANIFEST_MAX_BYTES - data.length + 1, 32)]),
    Buffer.alloc(0), Buffer.from([0xff]), Buffer.concat([data, Buffer.from([0xc3])]),
    Buffer.concat([Buffer.from([0xef, 0xbb, 0xbf]), data]), Buffer.from('{} {}'), Buffer.from('null'),
    Buffer.from('[]'), Buffer.from('"text"'), Buffer.concat([data, Buffer.from('false')]), data.subarray(0, -1),
    Buffer.from('{"a":01}'), Buffer.from('{"a":1,}'), Buffer.from('[1,]'), Buffer.from('['.repeat(18) + ']'.repeat(18)),
  ]) assert.throws(() => decodeUpdateManifest(input));
  assert.throws(() => decodeUpdateManifest(data.toString()));
});

test('checks numeric tokens before conversion can round invalid identities', () => {
  const text = JSON.stringify(manifest());
  for (const [key, original] of [['format', '1'], ['schema', '7']]) {
    for (const value of [original + '.0000000000000000001', original + '.0', original + 'e0', '-0', '9007199254740993']) {
      assert.throws(() => decodeUpdateManifest(Buffer.from(text.replace(`"${key}":${original}`, `"${key}":${value}`))), value);
    }
  }
});

test('bounds actual bytes and refuses backing that can grow concurrently', () => {
  class MisreportedBytes extends Uint8Array { get byteLength() { return 1; } }
  const padded = Buffer.concat([encode(manifest()), Buffer.alloc(UPDATE_MANIFEST_MAX_BYTES, 32)]);
  assert.throws(() => decodeUpdateManifest(new MisreportedBytes(padded)));
  assert.deepEqual(decodeUpdateManifest(new MisreportedBytes(encode(manifest()))), manifest());
  class HiddenSharedBytes extends Uint8Array { get buffer() { return new ArrayBuffer(1); } }
  for (const value of [new Uint8Array(new SharedArrayBuffer(UPDATE_MANIFEST_MAX_BYTES)),
    new Uint8Array(new SharedArrayBuffer(UPDATE_MANIFEST_MAX_BYTES, { maxByteLength: UPDATE_MANIFEST_MAX_BYTES * 2 })),
    new HiddenSharedBytes(new SharedArrayBuffer(UPDATE_MANIFEST_MAX_BYTES))]) {
    value.set(encode(manifest()));
    value.fill(32, encode(manifest()).length);
    assert.throws(() => decodeUpdateManifest(value));
  }
});

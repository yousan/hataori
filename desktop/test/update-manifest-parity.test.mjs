import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import { decodeUpdateManifest } from '../src/update-manifest.mjs';

// The corpus shared with internal/desktopmanifest/parity_test.go. See its README.md.
const dir = new URL('../../internal/desktopmanifest/testdata/parity/', import.meta.url);
const cases = JSON.parse(readFileSync(new URL('cases.json', dir), 'utf8'));
const input = name => new Uint8Array(readFileSync(new URL('inputs/' + name, dir)));

test('parity corpus lists every input exactly once', () => {
  assert.deepEqual(Object.keys(cases).sort(), ['accepted', 'rejected']);
  assert(cases.accepted.length > 0 && cases.rejected.length > 0);
  const listed = [...cases.accepted, ...cases.rejected].map(entry => entry.input);
  assert.equal(new Set(listed).size, listed.length);
  assert.deepEqual([...listed].sort(), readdirSync(new URL('inputs/', dir)).sort());
});

for (const { input: name, manifest } of cases.accepted) {
  test(`parity accepts ${name}`, () => {
    // Plain copies, so the comparison covers values and keys but not freezing.
    const decoded = decodeUpdateManifest(input(name));
    assert.deepEqual({ ...decoded, files: { ...decoded.files } }, manifest);
  });
}

for (const { input: name, why } of cases.rejected) {
  test(`parity rejects ${name}`, () => {
    let decoded;
    assert.throws(() => { decoded = decodeUpdateManifest(input(name)); }, Error, why);
    assert.equal(decoded, undefined);
  });
}

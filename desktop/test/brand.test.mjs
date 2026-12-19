import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFile } from 'node:fs/promises';
import { inflateSync } from 'node:zlib';
import { createHash } from 'node:crypto';
import { desktopIcon, iconPNG } from '../scripts/icon.mjs';
import { desktopBrand } from '../../web/src/desktop-brand.ts';

test('the committed ICNS is generated from the same knot as the native window', async () => {
  const actual = await readFile(new URL('../brand/hataori.icns', import.meta.url));
  const digest = bytes => createHash('sha256').update(bytes).digest('hex');
  assert.equal(digest(actual), digest(desktopIcon()), 'Committed icon does not match canonical mark');
  assert.equal(actual.toString('ascii', 0, 4), 'icns');
  assert.equal(actual.readUInt32BE(4), actual.length);
  const sizes = new Map([['icp4', 16], ['icp5', 32], ['icp6', 64], ['ic07', 128], ['ic08', 256], ['ic09', 512], ['ic10', 1024]]);
  let offset = 8;
  while (offset < actual.length) {
    const kind = actual.toString('ascii', offset, offset + 4), length = actual.readUInt32BE(offset + 4);
    const size = sizes.get(kind);
    assert.ok(size); sizes.delete(kind);
    const png = actual.subarray(offset + 8, offset + length);
    assert.equal(png.readUInt32BE(16), size); assert.equal(png.readUInt32BE(20), size);
    assert.equal(png[25], 6); // RGBA, including transparent rounded corners.
    offset += length;
  }
  assert.equal(offset, actual.length); assert.equal(sizes.size, 0);
});

test('the exported knot retains indigo, yellow-orange and transparent corners', () => {
  const png = iconPNG(128);
  let offset = 8; const data = [];
  while (offset < png.length) {
    const size = png.readUInt32BE(offset), type = png.toString('ascii', offset + 4, offset + 8);
    if (type === 'IDAT') data.push(png.subarray(offset + 8, offset + 8 + size));
    offset += size + 12;
  }
  const scan = inflateSync(Buffer.concat(data));
  assert.equal(scan.length, (128 * 4 + 1) * 128); assert.equal(scan[4], 0);
  const counts = new Map();
  for (let y = 0; y < 128; y++) for (let x = 0; x < 128; x++) {
    const i = y * 513 + 1 + x * 4;
    if (scan[i + 3] === 255) {
      const color = '#' + scan.subarray(i, i + 3).toString('hex');
      counts.set(color, (counts.get(color) ?? 0) + 1);
    }
  }
  assert.ok(counts.get(desktopBrand.background) > 5000);
  assert.ok(counts.get(desktopBrand.foreground) > 2000);
  assert.throws(() => iconPNG(2048), /Unsupported icon size/u);
});

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createHash } from 'node:crypto';
import { mkdtemp, mkdir, writeFile, readFile, rename, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { inflateSync } from 'node:zlib';
import { desktopBrand } from '../../web/src/desktop-brand.ts';
import { backgroundPNG, backgroundScale, namePlate, palette, plateColor } from '../scripts/dmg-background.mjs';
import {
  assertDmgRoot, backgroundFile, dmgLayout, hiddenMembers, systemHiddenMembers, verifyFinderLayout, visibleMembers, writeFinderLayout,
} from '../scripts/dmg-layout.mjs';
import {
  Real, decodeAlias, decodeBinaryPlist, decodeDSStore, encodeAlias, encodeBinaryPlist, encodeDSStore, iconLocation,
} from '../scripts/ds-store.mjs';

// The scratch directory may be on APFS (64-bit inodes); an HFS+ volume's catalog IDs are 32-bit.
const catalogId = ino => Number(BigInt(ino) % 4294967296n);
const everyMember = [...visibleMembers, ...hiddenMembers];

test('the root allows exactly two visible items and an enumerated set of hidden ones', () => {
  assert.deepEqual([...visibleMembers], ['Applications', 'hataori.app']);
  assert.deepEqual([...hiddenMembers], ['.DS_Store', '.background']);
  assertDmgRoot(everyMember, { required: hiddenMembers });
  assertDmgRoot([...visibleMembers, '.background'], { required: ['.background'] });
});

test('the root refuses an unexpected visible item, an unexpected hidden item and missing members', () => {
  for (const extra of ['install.command', 'README.txt', 'Install hataori.pkg', 'Licenses', 'Applications 2']) {
    assert.throws(() => assertDmgRoot([...everyMember, extra]), /exactly Applications and hataori\.app/u, extra);
  }
  assert.throws(() => assertDmgRoot(['Applications', ...hiddenMembers]), /exactly/u);
  assert.throws(() => assertDmgRoot(['hataori.app', ...hiddenMembers]), /exactly/u);
  for (const extra of ['.hidden-installer', '.VolumeIcon.icns', '.background2', '._hataori.app']) {
    assert.throws(() => assertDmgRoot([...everyMember, extra]), /Unexpected hidden DMG member/u, extra);
  }
  assert.throws(() => assertDmgRoot(visibleMembers, { required: ['.background'] }), /missing \.background/u);
  // macOS's own volume directories are accepted only where the caller says a mounted volume may hold them.
  assert.throws(() => assertDmgRoot([...everyMember, '.fseventsd']), /Unexpected hidden/u);
  assertDmgRoot([...everyMember, ...systemHiddenMembers], { required: hiddenMembers, tolerated: systemHiddenMembers });
  assert.throws(() => assertDmgRoot([...everyMember, '.fseventsd', '.other'], { tolerated: systemHiddenMembers }), /\.other/u);
});

async function mountFixture(t) {
  const mount = await mkdtemp(join(tmpdir(), 'hataori-dmg-layout-'));
  t.after(() => rm(mount, { recursive: true, force: true }));
  await mkdir(join(mount, 'hataori.app'));
  await writeFile(join(mount, 'Applications'), '');
  await mkdir(join(mount, '.background'));
  await writeFile(join(mount, backgroundFile), backgroundPNG());
  return mount;
}

test('the Finder layout places both icons, sizes the window and names the packaged background', async t => {
  const mount = await mountFixture(t);
  await writeFinderLayout(mount, { catalogId });
  const entries = decodeDSStore(await readFile(join(mount, '.DS_Store')));
  const record = (name, code) => entries.find(entry => entry.name === name && entry.code === code).value;
  assert.equal(entries.length, 6);
  const bounds = decodeBinaryPlist(record('.', 'bwsp'));
  assert.equal(bounds.WindowBounds, '{{160, 120}, {660, 428}}');
  assert.equal(bounds.ShowToolbar, false);
  assert.equal(bounds.ShowSidebar, false);
  assert.equal(bounds.ShowStatusBar, false);
  assert.equal(bounds.ShowPathbar, false);
  const view = decodeBinaryPlist(record('.', 'icvp'));
  assert.equal(view.backgroundType, 2);
  assert.equal(view.iconSize, 128);
  assert.equal(view.arrangeBy, 'none');
  const alias = decodeAlias(view.backgroundImageAlias);
  assert.equal(alias.volume.name, 'hataori');
  assert.equal(alias.volume.mount, '/Volumes/hataori');
  assert.equal(alias.target.path, '/.background/background.png');
  assert.equal(alias.target.name, 'background.png');
  const app = record('hataori.app', 'Iloc'), applications = record('Applications', 'Iloc');
  assert.deepEqual([app.readUInt32BE(0), app.readUInt32BE(4)], [180, 200]);
  assert.deepEqual([applications.readUInt32BE(0), applications.readUInt32BE(4)], [480, 200]);
  // The app sits left of the shortcut on one row, so the drag runs left to right.
  assert.ok(app.readUInt32BE(0) < applications.readUInt32BE(0));
  assert.equal(app.readUInt32BE(4), applications.readUInt32BE(4));
  await verifyFinderLayout(mount, { catalogId });
  await assert.rejects(() => writeFinderLayout(mount, { catalogId }), { code: 'EEXIST' });
});

test('layout verification refuses an extra visible item, an unexpected hidden item, a replaced background or another layout', async t => {
  const mount = await mountFixture(t);
  await writeFinderLayout(mount, { catalogId });
  await verifyFinderLayout(mount, { catalogId });
  await writeFile(join(mount, 'install.command'), '');
  await assert.rejects(() => verifyFinderLayout(mount, { catalogId }), /exactly Applications and hataori\.app/u);
  await rm(join(mount, 'install.command'));
  await writeFile(join(mount, '.hidden-extra'), '');
  await assert.rejects(() => verifyFinderLayout(mount, { catalogId }), /Unexpected hidden DMG member \.hidden-extra/u);
  await rm(join(mount, '.hidden-extra'));
  await verifyFinderLayout(mount, { catalogId });
  // A different file at the background path has other identifiers than the alias records.
  await writeFile(join(mount, '.background/replacement'), 'replaced');
  await rename(join(mount, '.background/replacement'), join(mount, backgroundFile));
  await assert.rejects(() => verifyFinderLayout(mount, { catalogId }), /alias does not identify/u);
  const other = await mountFixture(t);
  await writeFinderLayout(other, { catalogId });
  await rm(join(other, '.DS_Store'));
  const entries = [{ name: '.', code: 'vSrn', type: 'long', value: 1 }];
  await writeFile(join(other, '.DS_Store'), encodeDSStore(entries));
  await assert.rejects(() => verifyFinderLayout(other, { catalogId }), /unexpected records/u);
});

test('an alias refuses identifiers an HFS+ catalog cannot hold', async t => {
  const mount = await mountFixture(t);
  await assert.rejects(() => writeFinderLayout(mount, { catalogId: () => 2 ** 33 }), /32-bit HFS\+ catalog node IDs/u);
});

test('the DS_Store writer is deterministic and byte-identical to the verified reference output', () => {
  const alias = encodeAlias(
    { name: 'hataori', created: new Date('2026-12-01T01:02:03Z'), mount: '/Volumes/hataori' },
    { name: 'background.png', folderName: '.background', path: '/.background/background.png', cnid: 21, folderCnid: 20, cnidPath: [20], created: new Date('2026-12-01T01:02:04Z') },
  );
  // Confirmed equal to what the mac_alias library emits for the same fields.
  assert.equal(createHash('sha256').update(alias).digest('hex'), 'e082a12d7e15af12a01d1cf79c21efa5fc77ea8de689fd2e73bb06158b4832f8');
  const entries = [
    { name: 'hataori.app', code: 'Iloc', type: 'blob', value: iconLocation(180, 200) },
    { name: '.', code: 'icvp', type: 'blob', value: encodeBinaryPlist({ iconSize: new Real(128), name: 'é', yes: true, n: 7, blob: alias }) },
    { name: '.', code: 'vSrn', type: 'long', value: 1 },
  ];
  const file = encodeDSStore(entries);
  assert.deepEqual(file, encodeDSStore([...entries].reverse()));
  assert.equal(file.length, 8196);
  assert.deepEqual(decodeDSStore(file).map(entry => [entry.name, entry.code]), [['.', 'icvp'], ['.', 'vSrn'], ['hataori.app', 'Iloc']]);
  assert.deepEqual(decodeBinaryPlist(decodeDSStore(file)[0].value), { iconSize: 128, name: 'é', yes: true, n: 7, blob: alias });
  assert.throws(() => encodeDSStore([entries[0], entries[0]]), /Duplicate/u);
});

function decodePNG(png) {
  assert.deepEqual(png.subarray(0, 8), Buffer.from('89504e470d0a1a0a', 'hex'));
  const chunks = {};
  for (let at = 8; at < png.length;) {
    const length = png.readUInt32BE(at), type = png.toString('latin1', at + 4, at + 8);
    (chunks[type] ??= []).push(png.subarray(at + 8, at + 8 + length));
    at += 12 + length;
  }
  const [header] = chunks.IHDR, width = header.readUInt32BE(0), height = header.readUInt32BE(4);
  assert.deepEqual([header[8], header[9]], [8, 2]);
  const raw = inflateSync(Buffer.concat(chunks.IDAT)), stride = width * 3 + 1;
  const pixels = Buffer.alloc(width * height * 3);
  for (let y = 0; y < height; y++) {
    assert.equal(raw[y * stride], 0);
    raw.copy(pixels, y * width * 3, y * stride + 1, (y + 1) * stride);
  }
  return { width, height, pixels, density: chunks.pHYs?.[0], pixel: (x, y) => [...pixels.subarray((y * width + x) * 3, (y * width + x) * 3 + 3)] };
}

const luminance = rgb => {
  const [r, g, b] = rgb.map(v => { const c = v / 255; return c <= .03928 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4; });
  return .2126 * r + .7152 * g + .0722 * b;
};
const contrast = (a, b) => { const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x); return (hi + .05) / (lo + .05); };

test('the background is the deterministic, brand-palette image the window layout expects', () => {
  const png = backgroundPNG();
  assert.deepEqual(png, backgroundPNG());
  const image = decodePNG(png);
  const { window } = dmgLayout;
  assert.equal(image.width, window.width * backgroundScale);
  assert.equal(image.height, window.height * backgroundScale);
  // 144 dpi, so Finder lays the picture out at 660 by 428 points.
  assert.equal(image.density.readUInt32BE(0), 5669);
  assert.equal(image.density.readUInt32BE(4), 5669);
  assert.equal(image.density[8], 1);
  const hex = value => [1, 3, 5].map(i => parseInt(value.slice(i, i + 2), 16));
  assert.deepEqual(palette.indigo, hex(desktopBrand.background));
  assert.deepEqual(palette.sun, hex(desktopBrand.foreground));
  const seen = new Set();
  for (let at = 0; at < image.pixels.length; at += 3) {
    const key = image.pixels.readUIntBE(at, 3);
    if (seen.size < 5000) seen.add(key);
  }
  for (const color of [palette.indigo, palette.sun, palette.paper, plateColor]) assert.ok(seen.has(Buffer.from(color).readUIntBE(0, 3)));
  // The headline's ink is the brand indigo on the paper tone, well above reading contrast.
  assert.ok(contrast(palette.indigo, palette.paper) > 10);
});

test('icon boxes are empty and each name plate reads in both Finder label appearances', () => {
  const image = decodePNG(backgroundPNG());
  const scale = backgroundScale, half = dmgLayout.iconSize / 2;
  for (const item of [dmgLayout.app, dmgLayout.applications]) {
    // Nothing is drawn behind the 128-point icon, so the app icon and the shortcut arrow stay unobstructed.
    for (let y = (item.y - half) * scale; y < (item.y + half) * scale; y += 3) {
      for (let x = (item.x - half) * scale; x < (item.x + half) * scale; x += 3) assert.deepEqual(image.pixel(x, y), palette.paper, `${item.name} ${x},${y}`);
    }
    const labelY = (item.y + namePlate.centerOffset) * scale;
    assert.deepEqual(image.pixel(item.x * scale, labelY), plateColor);
    assert.ok(contrast(plateColor, [0, 0, 0]) >= 4.5, 'black label');
    assert.ok(contrast(plateColor, [255, 255, 255]) >= 4.5, 'white label');
  }
  // The arrow lies between the two icons, at their height, pointing at the shortcut.
  const arrowY = dmgLayout.app.y * scale;
  const inkAt = x => image.pixel(x, arrowY).join() === palette.indigo.join();
  const first = (() => { for (let x = 0; x < image.width; x++) if (inkAt(x)) return x; })();
  assert.ok(first > (dmgLayout.app.x + half) * scale);
  // Its tip stops short of the shortcut's icon box, which the loop above proved empty.
  const last = (() => { for (let x = image.width - 1; x >= 0; x--) if (inkAt(x)) return x; })();
  assert.ok(last < (dmgLayout.applications.x - half) * scale);
  assert.ok(last > (dmgLayout.applications.x - half - 40) * scale);
  assert.ok(!inkAt((dmgLayout.app.x) * scale));
});

test('the background carries a short install instruction centred above the icons', () => {
  const image = decodePNG(backgroundPNG());
  const scale = backgroundScale;
  const columns = [];
  for (let x = 0; x < image.width; x++) {
    for (let y = 60 * scale; y < 110 * scale; y++) {
      if (image.pixel(x, y).join() === palette.indigo.join()) { columns.push(x); break; }
    }
  }
  const centre = (columns[0] + columns.at(-1)) / 2 / scale;
  assert.ok(Math.abs(centre - dmgLayout.window.width / 2) < 4, `headline centre ${centre}`);
  assert.equal(dmgLayout.headline, 'Drag to Applications');
  assert.ok(columns.length > 100 * scale);
});

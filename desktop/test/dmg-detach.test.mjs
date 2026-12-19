import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtemp, mkdir, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { attachedDevice, confirmAttached, detach } from '../scripts/dmg-detach.mjs';
import { ownedDevice, parsePlist } from '../scripts/hdiutil-info.mjs';

const busy = Object.assign(new Error('fake detach failure'), { status: 16 });
const captured = JSON.parse(await readFile(new URL('testdata/detach-eject-busy.json', import.meta.url), 'utf8'));
const device = attachedDevice(captured.attach.stdout, captured.mountpoint);
// Constructed, not captured: see the comment in the file.
const constructed = await readFile(new URL('testdata/hdiutil-info-constructed.plist', import.meta.url), 'utf8');
const image = path.join(path.dirname(captured.mountpoint), 'layout.dmg');
const foreign = '/fixture/someone-else.dmg';
const recorded = JSON.parse(await readFile(new URL('testdata/detach-busy-missing.json', import.meta.url), 'utf8'));
const [recordedBusy, missing] = recorded.failures.map(fields => Object.assign(new Error('recorded detach failure'), fields));

// An image listing as `hdiutil info -plist` reports it, parsed.
const listing = (...images) => ({
  images: images.map(([imagePath, disk]) => ({
    'image-path': imagePath,
    'system-entities': [{ 'dev-entry': disk }, { 'dev-entry': `${disk}s1` }],
  })),
});
const ours = listing([image, device]);
const none = listing();
// Our image ejected late and an unrelated image took the same device name.
const reused = listing([foreign, device]);

test('the captured attach output names the whole disk holding the mount point', () => {
  assert.equal(device, '/dev/disk2');
  assert.throws(() => attachedDevice(captured.attach.stdout, '/fixture/other'), /did not report one device/u);
  assert.throws(() => attachedDevice('', captured.mountpoint), /did not report one device/u);
  const twice = captured.attach.stdout + captured.attach.stdout.replaceAll('disk2', 'disk3');
  assert.throws(() => attachedDevice(twice, captured.mountpoint), /did not report one device/u);
});

test('the image listing ties a device to the image path, and attach must agree', async () => {
  const info = parsePlist(constructed);
  assert.equal(ownedDevice(info, image), device);
  assert.equal(ownedDevice(info, '/Library/Developer/CoreSimulator/Images/Runtime & Tools.dmg'), '/dev/disk3');
  assert.equal(ownedDevice(info, foreign), null);
  assert.equal(info.images[0]['owner-uid'], 0);
  assert.equal(info.images[1].writeable, true);
  await confirmAttached(image, device, { info: async () => info });
  await assert.rejects(confirmAttached(image, '/dev/disk3', { info: async () => info }), /lists .* at \/dev\/disk2, attach reported \/dev\/disk3/u);
  await assert.rejects(confirmAttached(foreign, device, { info: async () => info }), /at no device/u);
});

test('an image listing that cannot be read with certainty is an error, never "not attached"', () => {
  const broken = [
    constructed.replace('<true/>', '<maybe/>'),
    constructed.replace('&amp;', '&nbsp;'),
    constructed.replace('</plist>', ''),
    constructed.replace('</plist>', '</plist><plist/>'),
    constructed.replace('<key>revision</key>', '<key>vendor</key>'),
    constructed.replace('<key>framework</key>', 'stray<key>framework</key>'),
    constructed.replace('<integer>0</integer>', '<integer>zero</integer>'),
    '',
  ];
  for (const xml of broken) assert.throws(() => parsePlist(xml), /^Error: plist: /u);
  for (const info of [{}, { images: {} }, { images: [{}] }, { images: [{ 'image-path': image }] }]) {
    assert.throws(() => ownedDevice(info, image), /^Error: hdiutil info: /u);
  }
  assert.throws(() => ownedDevice(listing([image, device], [image, '/dev/disk4']), image), /more than once/u);
  assert.throws(() => ownedDevice({ images: [{ 'image-path': image, 'system-entities': [{ 'dev-entry': '/dev/disk2s1' }] }] }, image), /one whole-disk/u);
});

test('an unmounted volume whose image failed to eject is not detached', async t => {
  // The captured failure: the volume is unmounted, so the mount point is an
  // ordinary directory, but the image is still attached.
  const root = await mkdtemp(path.join(tmpdir(), 'hataori-dmg-detach-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  const mountpoint = path.join(root, 'mount');
  await mkdir(mountpoint);
  const ejectBusy = Object.assign(new Error('hdiutil detach failed (16)'), captured.detach);
  const calls = [], delays = [];
  await assert.rejects(detach(mountpoint, {
    image,
    hdiutil: (...args) => { calls.push(args); throw ejectBusy; },
    info: async () => ours,
    sleep: async ms => { delays.push(ms); },
    log: () => {},
  }), error => error === ejectBusy);
  assert.deepEqual(calls, [
    ['detach', mountpoint],
    ['detach', device],
    ['detach', device],
    ['detach', '-force', device],
  ]);
  assert.deepEqual(delays, [1000, 2000, 3000]);
});

test('a device name reused before a retry is never detached', async () => {
  // The listing is read after the failure (still ours), then the image ejects
  // late and an unrelated image attaches as the same /dev/diskN during the wait.
  const calls = [];
  let state = ours;
  await detach('/fixture/mount', {
    image,
    hdiutil: (...args) => { calls.push(args); throw busy; },
    info: async () => state,
    sleep: async () => { state = reused; },
    log: () => {},
  });
  assert.deepEqual(calls, [['detach', '/fixture/mount']]);
});

test('a device name reused before the final force is never forced', async () => {
  const calls = [];
  let state = ours, waits = 0;
  await detach('/fixture/mount', {
    image,
    hdiutil: (...args) => { calls.push(args); throw busy; },
    info: async () => state,
    sleep: async () => { if (++waits === 3) state = reused; },
    log: () => {},
  });
  assert.deepEqual(calls, [['detach', '/fixture/mount'], ['detach', device], ['detach', device]]);
});

test('a retry targets the device the listing names now', async () => {
  const calls = [];
  let state = ours;
  await detach('/fixture/mount', {
    image,
    hdiutil: (...args) => { calls.push(args); if (calls.length === 1) throw busy; },
    info: async () => state,
    sleep: async () => { state = listing([foreign, device], [image, '/dev/disk4']); },
    log: () => {},
  });
  assert.deepEqual(calls, [['detach', '/fixture/mount'], ['detach', '/dev/disk4']]);
});

test('a busy detach succeeds once the listing no longer has the image', async () => {
  const calls = [];
  let reads = 0;
  await detach('/fixture/mount', {
    image,
    hdiutil: (...args) => { calls.push(args); throw busy; },
    info: async () => ++reads <= 2 ? ours : reused,
    sleep: async () => {},
    log: () => {},
  });
  // Read after failure 1, before retry 2, after failure 2 (gone).
  assert.equal(reads, 3);
  assert.deepEqual(calls, [['detach', '/fixture/mount'], ['detach', device]]);
});

test('force detach may report failure after the image has gone', async () => {
  let reads = 0;
  const calls = [];
  await detach('/fixture/mount', {
    image,
    hdiutil: (...args) => { calls.push(args); throw busy; },
    info: async () => ++reads <= 6 ? ours : none,
    sleep: async () => {},
    log: () => {},
  });
  assert.equal(reads, 7);
  assert.deepEqual(calls.at(-1), ['detach', '-force', device]);
});

// One image whose path is written as pathText inside an otherwise complete listing.
const listingXml = pathText => `<plist><dict><key>images</key><array><dict>
<key>image-path</key><string>${pathText}</string>
<key>system-entities</key><array><dict>
<key>dev-entry</key><string>/dev/disk2</string>
</dict></array></dict></array></dict></plist>`;

test('entities in the listing decode exactly, whitespace kept', () => {
  for (const written of ['/fixture/a&amp;.dmg', '/fixture/a&#38;.dmg', '/fixture/a&#x26;.dmg']) {
    assert.equal(ownedDevice(parsePlist(listingXml(written)), '/fixture/a&.dmg'), device, written);
  }
  assert.equal(ownedDevice(parsePlist(listingXml('/fixture/a&#x2A;&#x2a;.dmg')), '/fixture/a**.dmg'), device);
  assert.equal(ownedDevice(parsePlist(listingXml('/fixture/&lt;a&gt; &quot;b&apos;.dmg')), '/fixture/<a> "b\'.dmg'), device);
  assert.equal(ownedDevice(parsePlist(listingXml(' /fixture/a\tb .dmg ')), ' /fixture/a\tb .dmg '), device);
  assert.equal(ownedDevice(parsePlist(listingXml(' /fixture/a\tb .dmg ')), '/fixture/a\tb .dmg'), null);
});

test('malformed entity text in the listing is refused, never read as the image being gone', async () => {
  const image = '/fixture/a&.dmg';
  for (const written of ['/fixture/a&amp.dmg', '/fixture/a&.dmg', '/fixture/a&#38.dmg', '/fixture/a&#;.dmg',
    '/fixture/a&#x;.dmg', '/fixture/a&#xZZ;.dmg', '/fixture/a& amp;.dmg', '/fixture/a&AMP;.dmg', '/fixture/a&#0;.dmg',
    '/fixture/a&#xD800;.dmg', '/fixture/a&#x110000;.dmg']) {
    assert.throws(() => parsePlist(listingXml(written)), /^Error: plist: /u, written);
    const calls = [];
    await assert.rejects(detach('/fixture/mount', {
      image,
      hdiutil: (...args) => { calls.push(args); throw busy; },
      info: async () => parsePlist(listingXml(written)),
      sleep: () => assert.fail('an unreadable listing must not lead to a retry'),
      log: () => {},
    }), /^Error: plist: /u, written);
    assert.deepEqual(calls, [['detach', '/fixture/mount']], written);
  }
});

test('the recorded busy then missing sequence succeeds when the image ejects', async () => {
  const calls = [];
  let reads = 0;
  await detach('/fixture/mount', {
    image,
    hdiutil: (...args) => { calls.push(args); throw calls.length === 1 ? recordedBusy : missing; },
    // Read after failure 1 and before retry 2 (still ours); after failure 2 (gone).
    info: async () => ++reads <= 2 ? ours : none,
    sleep: async () => {},
    log: () => {},
  });
  assert.equal(reads, 3);
  assert.deepEqual(calls, [['detach', '/fixture/mount'], ['detach', device]]);
});

test('force detach may fail with a missing-image diagnostic after the image has gone', async () => {
  let reads = 0;
  const calls = [];
  await detach('/fixture/mount', {
    image,
    hdiutil: (...args) => { calls.push(args); throw calls.length === 4 ? missing : recordedBusy; },
    info: async () => ++reads <= 6 ? ours : none,
    sleep: async () => {},
    log: () => {},
  });
  assert.equal(reads, 7);
  assert.deepEqual(calls[3], ['detach', '-force', device]);
});

test('a listing that fails or cannot be read stops detach before any further command', async () => {
  const unavailable = Object.assign(new Error('fake hdiutil info failure'), { status: 1 });
  for (const at of [1, 2, 4, 6]) {
    // Read 1 follows the first failure; reads 2, 4 and 6 precede retries 2-4.
    for (const failure of [() => { throw unavailable; }, () => ({ images: [{}] })]) {
      const calls = [];
      let reads = 0;
      await assert.rejects(detach('/fixture/mount', {
        image,
        hdiutil: (...args) => { calls.push(args); throw busy; },
        info: async () => ++reads === at ? failure() : ours,
        sleep: async () => {},
        log: () => {},
      }), error => error === unavailable || /^hdiutil info: /u.test(error.message));
      assert.equal(calls.length, Math.ceil(at / 2), `inspection ${at} must stop the next command`);
    }
  }
});

test('detach refuses to run without the absolute path of the attached image', async () => {
  for (const missing of [undefined, '', 'layout.dmg', 42]) {
    await assert.rejects(detach('/fixture/mount', {
      image: missing,
      hdiutil: () => assert.fail('detach must not run without an image'),
    }), /absolute path of the attached image/u);
  }
});

test('successful detach needs no retry or listing', async () => {
  await detach('/fixture/mount', {
    image,
    hdiutil: (...args) => assert.deepEqual(args, ['detach', '/fixture/mount']),
    info: () => assert.fail('successful detach needs no listing'),
    sleep: () => assert.fail('successful detach needs no retry'),
  });
});

test('any detach failure succeeds when the listing no longer has the image', async () => {
  const failures = [missing, Object.assign(new Error('permission denied'), { status: 1 }),
    Object.assign(new Error('spawn failed'), { code: 'ENOENT' })];
  for (const failure of failures) {
    let calls = 0, reads = 0;
    await detach('/fixture/mount', {
      image,
      hdiutil: () => { calls++; throw failure; },
      info: async () => { reads++; return none; },
      sleep: () => assert.fail('already detached must not retry'),
      log: () => {},
    });
    assert.equal(calls, 1);
    assert.equal(reads, 1);
  }
});

test('a non-busy detach failure is immediate while the image is still listed', async () => {
  const denied = Object.assign(new Error('permission denied'), { status: 1 });
  let calls = 0, reads = 0;
  await assert.rejects(detach('/fixture/mount', {
    image,
    hdiutil: () => { calls++; throw denied; },
    info: async () => { reads++; return ours; },
    sleep: () => assert.fail('non-busy failure must not retry'),
    log: () => {},
  }), error => error === denied);
  assert.equal(calls, 1);
  assert.equal(reads, 1);
});

test('a non-busy forced detach failure propagates while the image is still listed', async () => {
  let calls = 0, reads = 0;
  await assert.rejects(detach('/fixture/mount', {
    image,
    hdiutil: (...args) => {
      calls++;
      if (calls === 4) assert.deepEqual(args, ['detach', '-force', device]);
      throw calls === 4 ? missing : recordedBusy;
    },
    info: async () => { reads++; return ours; },
    sleep: async () => {},
    log: () => {},
  }), error => error === missing);
  assert.equal(calls, 4);
  // After each of the four failures and before each of the three retries.
  assert.equal(reads, 7);
});

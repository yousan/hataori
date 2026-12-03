import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtemp, mkdir, writeFile, symlink, readlink, readFile, readdir, cp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { stageDmgSource } from '../scripts/dmg-source.mjs';
import { backgroundPNG } from '../scripts/dmg-background.mjs';

test('DMG source has exactly the app and Applications shortcut visible; drag-copy preserves framework links', async t => {
  const scratch = await mkdtemp(join(tmpdir(), 'hataori-dmg-test-'));
  t.after(() => rm(scratch, { recursive: true, force: true }));
  const app = join(scratch, 'hataori.app');
  const versions = join(app, 'Contents/Frameworks/Fixture.framework/Versions');
  await mkdir(join(versions, 'A'), { recursive: true });
  await writeFile(join(versions, 'A/Fixture'), 'inert framework');
  await symlink('A', join(versions, 'Current'));
  await symlink('Versions/Current/Fixture', join(versions, '../Fixture'));
  const staged = await stageDmgSource(app, scratch);
  const members = (await readdir(staged.directory)).sort();
  assert.deepEqual(members.filter(name => !name.startsWith('.')), ['Applications', 'hataori.app']);
  // The only hidden member is the background folder; Finder's .DS_Store is written once the image is mounted.
  assert.deepEqual(members.filter(name => name.startsWith('.')), ['.background']);
  assert.deepEqual(await readdir(join(staged.directory, '.background')), ['background.png']);
  assert.deepEqual(await readFile(join(staged.directory, '.background/background.png')), backgroundPNG());
  assert.equal(await readlink(join(staged.directory, 'Applications')), '/Applications');
  assert.equal(staged.app, join(staged.directory, 'hataori.app'));
  const copied = join(staged.app, 'Contents/Frameworks/Fixture.framework');
  assert.equal(await readlink(join(copied, 'Versions/Current')), 'A');
  assert.equal(await readlink(join(copied, 'Fixture')), 'Versions/Current/Fixture');
  // The mounted app must still work after the source build tree disappears.
  await rm(app, { recursive: true });
  assert.equal(await readFile(join(copied, 'Fixture'), 'utf8'), 'inert framework');
  const installed = join(scratch, 'installed', 'hataori.app');
  await cp(staged.app, installed, { recursive: true, verbatimSymlinks: true });
  await rm(staged.directory, { recursive: true });
  assert.equal(await readFile(join(installed, 'Contents/Frameworks/Fixture.framework/Fixture'), 'utf8'), 'inert framework');
});

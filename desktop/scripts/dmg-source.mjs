import { cp, mkdir, mkdtemp, readdir, symlink, writeFile } from 'node:fs/promises';
import { basename, join } from 'node:path';
import { backgroundPNG } from './dmg-background.mjs';
import { assertDmgRoot, backgroundFile } from './dmg-layout.mjs';

// The folder `hdiutil` turns into the image: the app, the Applications
// shortcut and the hidden background picture. Finder's own `.DS_Store` is
// written later, once the image is mounted and the picture has real identifiers.
export async function stageDmgSource(app, output) {
  const directory = await mkdtemp(join(output, 'dmg-source-'));
  const copiedApp = join(directory, basename(app));
  await cp(app, copiedApp, { recursive: true, verbatimSymlinks: true });
  await symlink('/Applications', join(directory, 'Applications'));
  await mkdir(join(directory, '.background'));
  await writeFile(join(directory, backgroundFile), backgroundPNG(), { flag: 'wx' });
  assertDmgRoot(await readdir(directory), { required: ['.background'] });
  return { directory, app: copiedApp };
}

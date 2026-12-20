// Run only on a disposable standard hosted macOS runner. Build outputs stay
// local to that runner; this script has no publication or credential API.
import { packager } from '@electron/packager';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { readFile, realpath, writeFile, mkdir, mkdtemp, cp, rm } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { verifyManifest } from '../src/manifest.mjs';
import { stageDmgSource } from './dmg-source.mjs';
import { attachedDevice, confirmAttached } from './dmg-detach.mjs';
import { detachWithDiagnostics } from './dmg-detach-diagnostics.mjs';
import { retryHdiutil } from './hdiutil.mjs';
import { dmgLayout, verifyFinderLayout, writeFinderLayout } from './dmg-layout.mjs';

if (process.platform !== 'darwin' || process.env.CI !== 'true') throw new Error('Disposable hosted macOS CI required');
const desktop = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const repository = path.dirname(desktop);
const commit = execFileSync('git', ['rev-parse', 'HEAD'], { cwd: repository, encoding: 'utf8' }).trim();
if (!/^[0-9a-f]{40}$/u.test(commit)) throw new Error('Invalid source SHA');
const tag = process.env.GITHUB_REF_TYPE === 'tag' ? process.env.GITHUB_REF_NAME : '';
if (tag && !/^v\d+\.\d+\.\d+$/u.test(tag)) throw new Error('Expected one stable release tag');
const version = tag ? tag.slice(1) : `0.0.0-dev.${commit}`;
const arch = process.arch;
if (!['x64', 'arm64'].includes(arch)) throw new Error('Unsupported runner architecture');
const resources = path.join(desktop, 'resources');
await mkdir(resources, { recursive: true, mode: 0o700 });
const manifest = { format: 1, version, commit, platform: 'darwin', arch, files: {} };
for (const [name, command] of [['hataori', './cmd/hataori'], ['hataori-desktop-transport', './cmd/hataori-desktop-transport']]) {
  const target = path.join(resources, name);
  execFileSync('go', ['build', '-trimpath', '-ldflags', `-X github.com/yousan/hataori/internal/version.Version=${version}`, '-o', target, command], {
    cwd: repository, env: { ...process.env, CGO_ENABLED: '1' }, stdio: 'inherit',
  });
  manifest.files[name] = createHash('sha256').update(await readFile(target)).digest('hex');
}
const metadata = JSON.parse(execFileSync(path.join(resources, 'hataori'), ['desktop', 'metadata'], { encoding: 'utf8' }));
if (metadata.version !== version || metadata.commit !== commit) throw new Error('Daemon build identity mismatch');
Object.assign(manifest, { schema: metadata.schema, control_protocol: metadata.control_protocol, host_capability: metadata.host_capability });
await writeFile(path.join(resources, 'desktop-manifest.json'), JSON.stringify(manifest, null, 2) + '\n', { mode: 0o600, flag: 'wx' });
await verifyManifest(resources, version, arch);
const pkg = JSON.parse(await readFile(path.join(desktop, 'package.json'), 'utf8'));
// Electron reads package.json.version at runtime. appVersion alone only stamps
// platform metadata, so stamp a private package copy from the same value too.
await mkdir(path.join(desktop, 'out'), { recursive: true });
const staged = await mkdtemp(path.join(desktop, 'out', 'source-'));
await cp(path.join(desktop, 'src'), path.join(staged, 'src'), { recursive: true });
await mkdir(path.join(staged, 'node_modules'), { recursive: true });
await cp(path.join(desktop, 'node_modules/ws'), path.join(staged, 'node_modules/ws'), { recursive: true });
const stagedPackage = { ...pkg, version };
delete stagedPackage.devDependencies;
delete stagedPackage.scripts;
await writeFile(path.join(staged, 'package.json'), JSON.stringify(stagedPackage, null, 2) + '\n', { flag: 'wx' });
const output = await packager({ dir: staged, name: 'hataori', platform: 'darwin', arch,
  icon: path.join(desktop, 'brand', 'hataori.icns'),
  out: path.join(desktop, 'out'), appVersion: version, buildVersion: tag ? version : '0.0.0',
  electronVersion: pkg.devDependencies.electron, appBundleId: 'io.hataori.desktop',
  asar: true, prune: false, osxSign: false, osxNotarize: false,
  extraResource: ['hataori', 'hataori-desktop-transport', 'desktop-manifest.json'].map(name => path.join(resources, name)),
  ignore: [/^\/out(?:\/|$)/u, /^\/resources(?:\/|$)/u, /^\/test(?:\/|$)/u, /^\/scripts(?:\/|$)/u],
});
if (output.length !== 1) throw new Error('Expected one architecture-specific app');
const app = path.join(output[0], 'hataori.app');
const image = await stageDmgSource(app, path.join(desktop, 'out'));
await verifyManifest(path.join(image.app, 'Contents/Resources'), version, arch);
const runtimeVersion = execFileSync(path.join(image.app, 'Contents/MacOS/hataori'), ['--desktop-build-version'], { encoding: 'utf8' }).trim();
if (runtimeVersion !== version) throw new Error('Packaged runtime/package/manifest version mismatch');
const dmg = path.join(desktop, 'out', `hataori-${version}-${arch}.dmg`);
const hdiutil = (...args) => execFileSync('/usr/bin/hdiutil', args, { stdio: 'inherit' });
// Mount image (a resolved path, as the image listing reports it) privately at
// mountpoint, run use, and detach it again. The image counts as detached only
// when the image listing no longer has it; the check right after attaching
// proves the listing names it by this path.
const mounted = async (image, mode, use) => {
  const stdout = execFileSync('/usr/bin/hdiutil',
    ['attach', mode, '-noverify', '-noautoopen', '-nobrowse', '-mountpoint', mountpoint, image],
    { encoding: 'utf8', stdio: ['inherit', 'pipe', 'inherit'] });
  process.stdout.write(stdout);
  try {
    await confirmAttached(image, attachedDevice(stdout, mountpoint));
    await use();
  } finally {
    await detachWithDiagnostics(mountpoint, {
      image, phase: mode === '-readwrite' ? 'writable-layout' : 'final-readonly',
    });
  }
};
// Finder keeps the window layout in the image's own root, so build a writable
// image, mount it privately, write the layout beside the staged background and
// compress it. The temporary image and mount point live in one directory that
// is removed only after both have been detached.
const work = await realpath(await mkdtemp(path.join(desktop, 'out', 'dmg-layout-')));
const writable = path.join(work, 'layout.dmg'), mountpoint = path.join(work, 'mount');
const kilobytes = Number(execFileSync('/usr/bin/du', ['-sk', image.directory], { encoding: 'utf8' }).split(/\s/u)[0]);
await retryHdiutil(['create', '-volname', dmgLayout.volumeName, '-srcfolder', image.directory, '-fs', 'HFS+', '-format', 'UDRW',
  '-size', `${Math.ceil(kilobytes / 1024) + 32}m`, writable]);
await mkdir(mountpoint);
await mounted(writable, '-readwrite', async () => {
  await writeFinderLayout(mountpoint);
  execFileSync('/bin/sync');
});
// mounted returned, so the writable image is no longer attached.
await retryHdiutil(['convert', writable, '-format', 'UDZO', '-o', dmg]);
hdiutil('verify', dmg);
// The shipped image, not the writable one, must carry exactly the allowed members and layout.
await mounted(await realpath(dmg), '-readonly', () => verifyFinderLayout(mountpoint));
await rm(work, { recursive: true });
const digest = createHash('sha256').update(await readFile(dmg)).digest('hex');
await writeFile(dmg + '.sha256', `${digest}  ${path.basename(dmg)}\n`, { flag: 'wx' });
console.log(`Built ${path.basename(dmg)} from ${commit}; unsigned, unpublished, no artifact upload`);

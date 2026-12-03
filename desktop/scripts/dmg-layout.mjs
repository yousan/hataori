// The install window's geometry, its exact list of root members and the Finder
// metadata that applies it. No process or network API: the packager calls
// these helpers on a directory it owns, and the tests call them on a scratch one.
import { readFile, readdir, stat, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { Real, decodeAlias, decodeBinaryPlist, decodeDSStore, encodeAlias, encodeBinaryPlist, encodeDSStore, iconLocation } from './ds-store.mjs';

// Points. The window's content area is 660x400 on current macOS; its outer
// height adds a 28-point title bar. The background is as tall as the outer
// window so an older, shorter title bar never uncovers an unpainted strip.
export const dmgLayout = Object.freeze({
  volumeName: 'hataori',
  window: Object.freeze({ x: 160, y: 120, width: 660, height: 428 }),
  content: Object.freeze({ width: 660, height: 400 }),
  iconSize: 128,
  textSize: 13,
  // Icon centres inside the content area.
  app: Object.freeze({ name: 'hataori.app', x: 180, y: 200 }),
  applications: Object.freeze({ name: 'Applications', x: 480, y: 200 }),
  headline: 'Drag to Applications',
});

export const backgroundFile = '.background/background.png';

// The complete set of root members. Exactly two are visible; Finder's layout
// and background are hidden, inert data. Anything else is refused.
export const visibleMembers = Object.freeze(['Applications', 'hataori.app']);
export const hiddenMembers = Object.freeze(['.DS_Store', '.background']);
// Directories macOS itself may add when it mounts or indexes a volume. They are
// not packaged and never carry presentation data.
export const systemHiddenMembers = Object.freeze(['.DocumentRevisions-V100', '.Spotlight-V100', '.TemporaryItems', '.Trashes', '.fseventsd']);

// `names` are the root directory's entries. `required` hidden members must be
// present; `tolerated` extra hidden names (macOS's own) are accepted.
export function assertDmgRoot(names, { required = [], tolerated = [] } = {}) {
  const visible = names.filter(name => !name.startsWith('.')).sort();
  if (visible.length !== visibleMembers.length || visible.some((name, i) => name !== visibleMembers[i])) {
    throw new Error(`DMG root must show exactly ${visibleMembers.join(' and ')}; found ${visible.join(', ') || 'nothing'}`);
  }
  const allowed = new Set([...hiddenMembers, ...tolerated]);
  for (const name of names.filter(name => name.startsWith('.'))) {
    if (!allowed.has(name)) throw new Error(`Unexpected hidden DMG member ${name}`);
  }
  for (const name of required) {
    if (!names.includes(name)) throw new Error(`DMG root is missing ${name}`);
  }
}

function finderEntries(alias) {
  const { window, iconSize, textSize } = dmgLayout;
  const bounds = `{{${window.x}, ${window.y}}, {${window.width}, ${window.height}}}`;
  const bwsp = {
    ShowStatusBar: false, WindowBounds: bounds, ContainerShowSidebar: false, PreviewPaneVisibility: false,
    SidebarWidth: 180, ShowTabView: false, ShowToolbar: false, ShowPathbar: false, ShowSidebar: false,
  };
  const icvp = {
    viewOptionsVersion: 1, backgroundType: 2, backgroundImageAlias: alias,
    backgroundColorRed: new Real(1), backgroundColorGreen: new Real(1), backgroundColorBlue: new Real(1),
    gridOffsetX: new Real(0), gridOffsetY: new Real(0), gridSpacing: new Real(100), arrangeBy: 'none',
    showIconPreview: false, showItemInfo: false, labelOnBottom: true, textSize: new Real(textSize), iconSize: new Real(iconSize),
    scrollPositionX: new Real(0), scrollPositionY: new Real(0),
  };
  return [
    { name: '.', code: 'vSrn', type: 'long', value: 1 },
    { name: '.', code: 'bwsp', type: 'blob', value: encodeBinaryPlist(bwsp) },
    { name: '.', code: 'icvp', type: 'blob', value: encodeBinaryPlist(icvp) },
    { name: '.', code: 'icvl', type: 'type', value: 'icnv' },
    ...[dmgLayout.app, dmgLayout.applications].map(item => ({ name: item.name, code: 'Iloc', type: 'blob', value: iconLocation(item.x, item.y) })),
  ];
}

// An HFS+ volume reports its 32-bit catalog node IDs as inode numbers, which is
// what the alias must hold. `catalogId` exists so tests on a scratch directory
// (APFS has 64-bit inodes) can supply a stand-in mapping; the packager never does.
const identity = id => id;

// Writes `.DS_Store` into the root of a mounted, writable image whose
// `.background/background.png` is already in place. The background alias
// records that file's real identifiers, which is why this runs after mounting.
// `aliasMount` is where Finder will find the volume, not where it is mounted now.
export async function writeFinderLayout(mount, { volumeName = dmgLayout.volumeName, aliasMount = `/Volumes/${volumeName}`, catalogId = identity } = {}) {
  const folder = join(mount, '.background'), file = join(mount, backgroundFile);
  const [volume, parent, target] = await Promise.all([stat(mount), stat(folder), stat(file)]);
  const alias = encodeAlias(
    { name: volumeName, created: volume.birthtime, mount: aliasMount },
    { name: 'background.png', folderName: '.background', path: `/${backgroundFile}`, cnid: catalogId(target.ino), folderCnid: catalogId(parent.ino), cnidPath: [catalogId(parent.ino)], created: target.birthtime },
  );
  await writeFile(join(mount, '.DS_Store'), encodeDSStore(finderEntries(alias)), { flag: 'wx', mode: 0o644 });
}

// Proves a root's `.DS_Store` carries this layout and nothing else.
export async function verifyFinderLayout(mount, { volumeName = dmgLayout.volumeName, catalogId = identity } = {}) {
  const entries = decodeDSStore(await readFile(join(mount, '.DS_Store')));
  const find = (name, code) => {
    const found = entries.filter(entry => entry.name === name && entry.code === code);
    if (found.length !== 1) throw new Error(`DS_Store must hold exactly one ${code} record for ${name}`);
    return found[0].value;
  };
  if (entries.length !== 6) throw new Error('DS_Store holds unexpected records');
  const { window } = dmgLayout;
  const bwsp = decodeBinaryPlist(find('.', 'bwsp'));
  if (bwsp.WindowBounds !== `{{${window.x}, ${window.y}}, {${window.width}, ${window.height}}}` || bwsp.ShowToolbar || bwsp.ShowSidebar) {
    throw new Error('DS_Store window settings differ from the install layout');
  }
  const icvp = decodeBinaryPlist(find('.', 'icvp'));
  const alias = decodeAlias(icvp.backgroundImageAlias);
  if (icvp.backgroundType !== 2 || icvp.iconSize !== dmgLayout.iconSize || alias.target.path !== `/${backgroundFile}` || alias.volume.name !== volumeName) {
    throw new Error('DS_Store background or icon settings differ from the install layout');
  }
  for (const item of [dmgLayout.app, dmgLayout.applications]) {
    const place = find(item.name, 'Iloc');
    if (place.length !== 16 || place.readUInt32BE(0) !== item.x || place.readUInt32BE(4) !== item.y) {
      throw new Error(`DS_Store places ${item.name} elsewhere`);
    }
  }
  const background = await stat(join(mount, backgroundFile));
  if (alias.target.cnid !== catalogId(background.ino)) throw new Error('DS_Store background alias does not identify the packaged background file');
  assertDmgRoot(await readdir(mount), { required: hiddenMembers, tolerated: systemHiddenMembers });
}

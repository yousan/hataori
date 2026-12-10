import { spawnSync } from 'node:child_process';

// `hdiutil info -plist` lists every attached image with its image path and
// devices. It is the one source that ties a /dev/diskN name to an image file:
// device names are reused by whatever attaches next.
export function hdiutilInfo() {
  const result = spawnSync('hdiutil', ['info', '-plist'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
  if (result.error) throw result.error;
  if (result.status !== 0) {
    throw Object.assign(new Error(`hdiutil info failed (${result.signal ?? result.status})`), {
      status: result.status, stdout: result.stdout, stderr: result.stderr,
    });
  }
  return parsePlist(result.stdout);
}

const entities = { amp: '&', lt: '<', gt: '>', quot: '"', apos: "'" };
const entity = /&(?:#x([0-9a-fA-F]+)|#([0-9]+)|([A-Za-z]+));/uy;

// Every & must start one complete, known entity. Anything else (a bare &, a
// missing ;, an unknown name) is an error: left as literal text it would make
// a path that matches nothing, and that reads as "not attached".
function text(raw) {
  let decoded = '', from = 0;
  for (let at = raw.indexOf('&'); at !== -1; at = raw.indexOf('&', from)) {
    entity.lastIndex = at;
    const match = entity.exec(raw);
    if (!match) throw new Error(`plist: malformed entity at ${JSON.stringify(raw.slice(at, at + 12))}`);
    const [whole, hex, decimal, name] = match;
    let value;
    if (name !== undefined) {
      if (!Object.hasOwn(entities, name)) throw new Error(`plist: unknown entity ${whole}`);
      value = entities[name];
    } else {
      const code = hex !== undefined ? parseInt(hex, 16) : Number(decimal);
      if (!(code > 0 && code <= 0x10ffff) || (code >= 0xd800 && code <= 0xdfff)) throw new Error(`plist: invalid character reference ${whole}`);
      value = String.fromCodePoint(code);
    }
    decoded += raw.slice(from, at) + value;
    from = at + whole.length;
  }
  return decoded + raw.slice(from);
}

// A strict reader for XML property lists. Anything it does not know is an
// error, so an unexpected listing is never read as "not attached".
export function parsePlist(xml) {
  const tokens = [];
  const pattern = /<\?[^>]*\?>|<!DOCTYPE[^>]*>|<!--[\s\S]*?-->|<(\/?)([a-z]+)\b[^>]*?(\/?)>|([^<]+)/giu;
  let end = 0;
  for (const match of xml.matchAll(pattern)) {
    if (match.index !== end) throw new Error('plist: malformed markup');
    end = match.index + match[0].length;
    if (match[2]) tokens.push({ close: match[1] === '/', name: match[2], empty: match[3] === '/' });
    else if (match[4] !== undefined) tokens.push({ text: match[4] });
  }
  if (end !== xml.length) throw new Error('plist: malformed markup');
  let at = 0;
  // Whitespace between elements is layout; text anywhere else is an error.
  const next = () => {
    while (tokens[at]?.text !== undefined && !tokens[at].text.trim()) at++;
    if (at >= tokens.length) throw new Error('plist: truncated');
    return tokens[at++];
  };
  const peekClose = name => {
    while (tokens[at]?.text !== undefined && !tokens[at].text.trim()) at++;
    return tokens[at]?.close && tokens[at].name === name;
  };
  const close = name => {
    const token = next();
    if (!token.close || token.name !== name) throw new Error(`plist: expected </${name}>`);
  };
  // A scalar's text is kept exactly, whitespace included.
  const scalar = name => {
    let raw = '';
    if (tokens[at]?.text !== undefined) raw = tokens[at++].text;
    const token = tokens[at++];
    if (!token?.close || token.name !== name) throw new Error(`plist: expected </${name}>`);
    return text(raw);
  };
  const value = () => {
    const token = next();
    if (token.text !== undefined || token.close) throw new Error('plist: expected a value');
    switch (token.name) {
      case 'true': case 'false':
        if (!token.empty) close(token.name);
        return token.name === 'true';
      case 'string': case 'data': case 'date':
        return token.empty ? '' : scalar(token.name);
      case 'integer': case 'real': {
        const number = Number(scalar(token.name).trim());
        if (!Number.isFinite(number)) throw new Error(`plist: invalid <${token.name}>`);
        return number;
      }
      case 'array': {
        const items = [];
        if (token.empty) return items;
        while (!peekClose('array')) items.push(value());
        at++;
        return items;
      }
      case 'dict': {
        const dict = Object.create(null);
        if (token.empty) return dict;
        while (!peekClose('dict')) {
          const key = next();
          if (key.name !== 'key' || key.close || key.empty) throw new Error('plist: expected <key>');
          const name = scalar('key');
          if (Object.hasOwn(dict, name)) throw new Error(`plist: duplicate key ${name}`);
          dict[name] = value();
        }
        at++;
        return dict;
      }
      default:
        throw new Error(`plist: unexpected <${token.name}>`);
    }
  };
  const root = next();
  if (root.name !== 'plist' || root.close || root.empty) throw new Error('plist: expected <plist>');
  const result = value();
  close('plist');
  while (tokens[at]?.text !== undefined && !tokens[at].text.trim()) at++;
  if (at !== tokens.length) throw new Error('plist: trailing content');
  return result;
}

const wholeDisk = /^\/dev\/disk\d+$/u;

// The whole-disk device of image, or null when info lists no such image.
// Any listing it cannot read with certainty is an error, never null.
export function ownedDevice(info, image) {
  if (!info || !Array.isArray(info.images)) throw new Error('hdiutil info: no image list');
  const devices = [];
  for (const entry of info.images) {
    if (!entry || typeof entry['image-path'] !== 'string') throw new Error('hdiutil info: image without a path');
    if (entry['image-path'] !== image) continue;
    if (!Array.isArray(entry['system-entities'])) throw new Error(`hdiutil info: ${image} has no devices`);
    const disks = entry['system-entities']
      .map(entity => entity?.['dev-entry'])
      .filter(device => typeof device === 'string' && wholeDisk.test(device));
    if (disks.length !== 1) throw new Error(`hdiutil info: ${image} does not have one whole-disk device`);
    devices.push(disks[0]);
  }
  if (devices.length > 1) throw new Error(`hdiutil info: ${image} is attached more than once`);
  return devices[0] ?? null;
}

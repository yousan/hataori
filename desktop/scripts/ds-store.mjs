// Dependency-free writer, and verifying reader, for the one Finder `.DS_Store`
// the DMG packager emits: a single-leaf tree inside Finder's buddy allocator
// file, with binary-plist and alias values. It has no process, network or
// native API; it only turns data into bytes and back.
//
// Layout (all offsets are relative to file byte 4, as Finder reads them):
//   [0, 32)       header: "Bud1", root block offset and size, 16 bytes of flags
//   [32, 64)      block 1: DSDB superblock
//   [2048, 4096)  block 0: allocator root (offset table, TOC, free lists)
//   [4096, 8192)  block 2: the only tree node (one 4 KiB page)
const PAGE = 4096;
const ROOT_OFFSET = 2048;
const DSDB_OFFSET = 32;
const NODE_OFFSET = 4096;
// Finder writes these sixteen bytes after the root address in every store.
const HEADER_FLAGS = Buffer.from('0000100c000000870000200b00000000', 'hex');

function u32(value) {
  const out = Buffer.alloc(4);
  out.writeUInt32BE(value);
  return out;
}

function ustr(text) {
  const bytes = Buffer.from(text, 'utf16le').swap16();
  return Buffer.concat([u32(bytes.length / 2), bytes]);
}

function typedValue(entry) {
  switch (entry.type) {
    case 'bool': return Buffer.from([entry.value ? 1 : 0]);
    case 'long': case 'shor': return u32(entry.value);
    case 'type': return Buffer.from(entry.value, 'latin1');
    case 'ustr': return ustr(entry.value);
    case 'blob': return Buffer.concat([u32(entry.value.length), entry.value]);
    default: throw new Error(`Unsupported DS_Store value type ${entry.type}`);
  }
}

function record(entry) {
  if (!/^[\x20-\x7e]{4}$/u.test(entry.code)) throw new Error('DS_Store structure id must be four ASCII characters');
  const type = entry.type;
  if (type.length !== 4) throw new Error('DS_Store type must be four characters');
  return Buffer.concat([ustr(entry.name), Buffer.from(entry.code, 'latin1'), Buffer.from(type, 'latin1'), typedValue(entry)]);
}

function compare(a, b) {
  const x = a.name.toLowerCase(), y = b.name.toLowerCase();
  if (x !== y) return x < y ? -1 : 1;
  return a.code === b.code ? 0 : a.code < b.code ? -1 : 1;
}

// Entries are { name, code, type, value }: type is bool, long, shor, type, ustr
// or blob (a Buffer). They are written in Finder's order.
export function encodeDSStore(entries) {
  const sorted = [...entries].sort(compare);
  for (let i = 1; i < sorted.length; i++) {
    if (compare(sorted[i - 1], sorted[i]) === 0) throw new Error('Duplicate DS_Store record');
  }
  const body = Buffer.concat([u32(0), u32(sorted.length), ...sorted.map(record)]);
  if (body.length > PAGE) throw new Error('DS_Store records do not fit one page');

  // Buddy free lists: every power-of-two region below 2 GiB that none of the
  // four allocations above occupies.
  const free = [];
  for (let width = 0; width < 32; width++) free.push((width >= 6 && width <= 10) || (width >= 13 && width <= 30) ? [2 ** width] : []);
  const freeLists = Buffer.concat(free.map(list => Buffer.concat([u32(list.length), ...list.map(u32)])));
  const offsets = Buffer.alloc(256 * 4);
  [ROOT_OFFSET | 11, DSDB_OFFSET | 5, NODE_OFFSET | 12].forEach((address, i) => offsets.writeUInt32BE(address, i * 4));
  const root = Buffer.concat([u32(3), u32(0), offsets, u32(1), Buffer.from([4]), Buffer.from('DSDB'), u32(1), freeLists]);
  if (root.length > ROOT_OFFSET) throw new Error('DS_Store allocator root does not fit');

  const file = Buffer.alloc(4 + NODE_OFFSET + PAGE);
  file.writeUInt32BE(1, 0);
  file.write('Bud1', 4, 'latin1');
  file.writeUInt32BE(ROOT_OFFSET, 8);
  file.writeUInt32BE(ROOT_OFFSET, 12);
  file.writeUInt32BE(ROOT_OFFSET, 16);
  HEADER_FLAGS.copy(file, 20);
  // DSDB: root node block, tree levels, record count, node count, page size.
  Buffer.concat([u32(2), u32(0), u32(sorted.length), u32(1), u32(PAGE)]).copy(file, 4 + DSDB_OFFSET);
  root.copy(file, 4 + ROOT_OFFSET);
  body.copy(file, 4 + NODE_OFFSET);
  return file;
}

function block(file, address) {
  const offset = (address & ~0x1f) >>> 0, size = 2 ** (address & 0x1f);
  if (4 + offset + size > file.length) throw new Error('DS_Store block lies outside the file');
  return file.subarray(4 + offset, 4 + offset + size);
}

// Reads any well-formed .DS_Store tree (not only ours) into the same entry shape.
export function decodeDSStore(file) {
  if (file.length < 36 || file.readUInt32BE(0) !== 1 || file.toString('latin1', 4, 8) !== 'Bud1') throw new Error('Not a DS_Store file');
  const rootAddress = file.readUInt32BE(8);
  if (rootAddress !== file.readUInt32BE(16)) throw new Error('DS_Store root addresses differ');
  const rootSize = file.readUInt32BE(12);
  const root = file.subarray(4 + rootAddress, 4 + rootAddress + rootSize);
  const count = root.readUInt32BE(0);
  const table = [];
  for (let i = 0; i < count; i++) table.push(root.readUInt32BE(8 + i * 4));
  let at = 8 + 4 * ((count + 255) & ~255);
  const names = root.readUInt32BE(at); at += 4;
  const toc = new Map();
  for (let i = 0; i < names; i++) {
    const length = root[at++];
    toc.set(root.toString('latin1', at, at + length), root.readUInt32BE(at + length));
    at += length + 4;
  }
  if (!toc.has('DSDB')) throw new Error('DS_Store has no DSDB superblock');
  const superblock = block(file, table[toc.get('DSDB')]);
  const [rootNode, , records] = [0, 4, 8].map(i => superblock.readUInt32BE(i));
  const out = [];
  const readRecord = (page, at) => {
    const chars = page.readUInt32BE(at); at += 4;
    const name = Buffer.from(page.subarray(at, at + chars * 2)).swap16().toString('utf16le'); at += chars * 2;
    const code = page.toString('latin1', at, at + 4), type = page.toString('latin1', at + 4, at + 8); at += 8;
    let value;
    switch (type) {
      case 'bool': value = page[at] === 1; at += 1; break;
      case 'long': case 'shor': value = page.readUInt32BE(at); at += 4; break;
      case 'type': value = page.toString('latin1', at, at + 4); at += 4; break;
      case 'comp': case 'dutc': value = page.readBigUInt64BE(at); at += 8; break;
      case 'ustr': {
        const n = page.readUInt32BE(at); at += 4;
        value = Buffer.from(page.subarray(at, at + n * 2)).swap16().toString('utf16le'); at += n * 2; break;
      }
      case 'blob': {
        const n = page.readUInt32BE(at); at += 4;
        value = Buffer.from(page.subarray(at, at + n)); at += n; break;
      }
      default: throw new Error(`Unknown DS_Store value type ${type}`);
    }
    out.push({ name, code, type, value });
    return at;
  };
  const visit = number => {
    const page = block(file, table[number]);
    const next = page.readUInt32BE(0), n = page.readUInt32BE(4);
    let at = 8;
    for (let i = 0; i < n; i++) {
      if (next) { visit(page.readUInt32BE(at)); at += 4; }
      at = readRecord(page, at);
    }
    if (next) visit(next);
  };
  visit(rootNode);
  if (out.length !== records) throw new Error('DS_Store record count differs from its superblock');
  return out;
}

// A number that must be stored as a property-list real even when it is whole
// (icon size 128.0, grid spacing 100.0).
export class Real {
  constructor(value) {
    if (!Number.isFinite(value)) throw new Error('A property list real must be finite');
    this.value = value;
  }
}

// Binary property list (bplist00) for the dictionaries Finder stores: string,
// boolean, integer, real, data and nested dictionary values.
export function encodeBinaryPlist(root) {
  const objects = [];
  const add = value => {
    const index = objects.length;
    objects.push(null);
    let encoded;
    if (typeof value === 'boolean') encoded = { marker: value ? 0x09 : 0x08 };
    else if (Buffer.isBuffer(value)) encoded = { marker: 0x40, length: value.length, bytes: value };
    else if (typeof value === 'string') {
      encoded = /^[\x00-\x7f]*$/u.test(value)
        ? { marker: 0x50, length: value.length, bytes: Buffer.from(value, 'latin1') }
        : { marker: 0x60, length: value.length, bytes: Buffer.from(value, 'utf16le').swap16() };
    } else if (typeof value === 'number' && Number.isInteger(value) && value >= 0 && value < 2 ** 31) {
      encoded = { marker: 0x12, bytes: u32(value) };
    } else if (value instanceof Real) {
      const bytes = Buffer.alloc(8);
      bytes.writeDoubleBE(value.value);
      encoded = { marker: 0x23, bytes };
    } else if (value && typeof value === 'object') {
      const keys = Object.keys(value);
      encoded = { marker: 0xd0, length: keys.length, refs: [...keys.map(add), ...keys.map(key => add(value[key]))] };
    } else throw new Error('Unsupported property list value');
    objects[index] = encoded;
    return index;
  };
  const top = add(root);
  const refSize = objects.length < 256 ? 1 : 2;
  const chunks = [], offsets = [];
  let position = 8;
  for (const object of objects) {
    const parts = [];
    if (object.length === undefined) parts.push(Buffer.from([object.marker]));
    else if (object.length < 15) parts.push(Buffer.from([object.marker | object.length]));
    else parts.push(Buffer.from([object.marker | 0xf, 0x12]), u32(object.length));
    if (object.refs) for (const ref of object.refs) parts.push(refSize === 1 ? Buffer.from([ref]) : Buffer.from([ref >> 8, ref & 255]));
    if (object.bytes) parts.push(object.bytes);
    const bytes = Buffer.concat(parts);
    offsets.push(position);
    position += bytes.length;
    chunks.push(bytes);
  }
  const offsetSize = position < 256 ? 1 : position < 65536 ? 2 : 4;
  const table = Buffer.alloc(offsets.length * offsetSize);
  offsets.forEach((offset, i) => table.writeUIntBE(offset, i * offsetSize, offsetSize));
  const trailer = Buffer.alloc(32);
  trailer[6] = offsetSize; trailer[7] = refSize;
  trailer.writeBigUInt64BE(BigInt(objects.length), 8);
  trailer.writeBigUInt64BE(BigInt(top), 16);
  trailer.writeBigUInt64BE(BigInt(position), 24);
  return Buffer.concat([Buffer.from('bplist00'), ...chunks, table, trailer]);
}


export function decodeBinaryPlist(bytes) {
  if (bytes.toString('latin1', 0, 8) !== 'bplist00') throw new Error('Not a binary property list');
  const trailer = bytes.subarray(bytes.length - 32);
  const offsetSize = trailer[6], refSize = trailer[7];
  const count = Number(trailer.readBigUInt64BE(8)), top = Number(trailer.readBigUInt64BE(16)), tableAt = Number(trailer.readBigUInt64BE(24));
  const offsetOf = i => bytes.readUIntBE(tableAt + i * offsetSize, offsetSize);
  const lengthAt = (at, marker) => {
    let length = marker & 0xf;
    if (length !== 0xf) return { length, at: at + 1 };
    const size = 2 ** (bytes[at + 1] & 0xf);
    return { length: bytes.readUIntBE(at + 2, size), at: at + 2 + size };
  };
  const read = index => {
    if (index >= count) throw new Error('Property list reference out of range');
    const at = offsetOf(index), marker = bytes[at];
    switch (marker >> 4) {
      case 0x0: if (marker === 8) return false; if (marker === 9) return true; throw new Error('Unsupported property list constant');
      case 0x1: return bytes.readUIntBE(at + 1, 2 ** (marker & 0xf));
      case 0x2: return marker === 0x23 ? bytes.readDoubleBE(at + 1) : bytes.readFloatBE(at + 1);
      case 0x4: { const { length, at: start } = lengthAt(at, marker); return Buffer.from(bytes.subarray(start, start + length)); }
      case 0x5: { const { length, at: start } = lengthAt(at, marker); return bytes.toString('latin1', start, start + length); }
      case 0x6: { const { length, at: start } = lengthAt(at, marker); return Buffer.from(bytes.subarray(start, start + length * 2)).swap16().toString('utf16le'); }
      case 0xd: {
        const { length, at: start } = lengthAt(at, marker);
        const ref = n => bytes.readUIntBE(start + n * refSize, refSize);
        const out = {};
        for (let i = 0; i < length; i++) out[read(ref(i))] = read(ref(length + i));
        return out;
      }
      default: throw new Error('Unsupported property list object');
    }
  };
  return read(top);
}

const MAC_EPOCH_OFFSET = 2082844800;

function pascal(text, width) {
  const bytes = Buffer.from(text, 'utf8');
  if (bytes.length > width - 1) throw new Error('Alias name is too long');
  const out = Buffer.alloc(width);
  out[0] = bytes.length;
  bytes.copy(out, 1);
  return out;
}

function tag(id, bytes, even = true) {
  const head = Buffer.alloc(4);
  head.writeInt16BE(id, 0); head.writeInt16BE(bytes.length, 2);
  return Buffer.concat([head, bytes, ...(even && bytes.length & 1 ? [Buffer.alloc(1)] : [])]);
}

function macSeconds(date) {
  return Math.floor(date.getTime() / 1000) + MAC_EPOCH_OFFSET;
}

// A version 2 Alias Manager record, the form Finder reads for a window's
// background picture. `volume` is { name, created: Date, mount: '/Volumes/…' };
// `target` is { name, folderName, path: '/.background/background.png',
// cnid, folderCnid, cnidPath: [number], created: Date }.
export function encodeAlias(volume, target) {
  for (const id of [target.cnid, target.folderCnid, ...target.cnidPath]) {
    if (!Number.isInteger(id) || id < 0 || id > 0xffffffff) throw new RangeError('An alias needs 32-bit HFS+ catalog node IDs');
  }
  const volumeSeconds = macSeconds(volume.created), targetSeconds = macSeconds(target.created);
  const fixed = Buffer.alloc(150 - 8);
  let at = 0;
  fixed.writeInt16BE(0, at); at += 2;                                   // a file, not a folder
  pascal(volume.name, 28).copy(fixed, at); at += 28;
  fixed.writeUInt32BE(volumeSeconds, at); at += 4;
  fixed.write('H+', at, 'latin1'); at += 2;                             // HFS Plus volume signature
  fixed.writeInt16BE(0, at); at += 2;                                   // fixed disk
  fixed.writeUInt32BE(target.folderCnid, at); at += 4;
  pascal(target.name, 64).copy(fixed, at); at += 64;
  fixed.writeUInt32BE(target.cnid, at); at += 4;
  fixed.writeUInt32BE(targetSeconds, at); at += 4;
  at += 8;                                                               // file creator and type: none
  fixed.writeInt16BE(-1, at); at += 2;                                   // levels from and to: unknown
  fixed.writeInt16BE(-1, at); at += 2;
  at += 4 + 2 + 10;                                                      // volume flags, fs id, reserved
  const highResolution = seconds => {
    const out = Buffer.alloc(8);
    out.writeBigUInt64BE(BigInt(seconds) * 65536n);
    return out;
  };
  const cnidPath = Buffer.alloc(target.cnidPath.length * 4);
  target.cnidPath.forEach((id, i) => cnidPath.writeUInt32BE(id, i * 4));
  const utf16 = text => {
    const bytes = Buffer.from(text, 'utf16le').swap16(), head = Buffer.alloc(2);
    head.writeUInt16BE(bytes.length / 2);
    return Buffer.concat([head, bytes]);
  };
  const carbonPath = `${volume.name}:${target.folderName}:\0${target.name}`;
  const tags = Buffer.concat([
    tag(0, Buffer.from(target.folderName, 'utf8')),
    tag(16, highResolution(volumeSeconds)),
    tag(17, highResolution(targetSeconds)),
    tag(1, cnidPath),
    tag(2, Buffer.from(carbonPath, 'utf8')),
    tag(14, utf16(target.name)),
    tag(15, utf16(volume.name)),
    tag(18, Buffer.from(target.path, 'utf8')),
    tag(19, Buffer.from(volume.mount, 'utf8')),
    tag(-1, Buffer.alloc(0)),
  ]);
  const header = Buffer.alloc(8);
  header.writeInt16BE(2, 6);                                             // version 2
  const record = Buffer.concat([header, fixed, tags]);
  record.writeInt16BE(record.length, 4);
  return record;
}

export function decodeAlias(bytes) {
  if (bytes.readInt16BE(6) !== 2 || bytes.readInt16BE(4) !== bytes.length) throw new Error('Unsupported alias record');
  const pascalAt = at => bytes.toString('utf8', at + 1, at + 1 + bytes[at]);
  const out = {
    volume: { name: pascalAt(10), mount: '', created: new Date((bytes.readUInt32BE(38) - MAC_EPOCH_OFFSET) * 1000) },
    target: { name: pascalAt(50), cnid: bytes.readUInt32BE(114), folderCnid: bytes.readUInt32BE(46), path: '',
      created: new Date((bytes.readUInt32BE(118) - MAC_EPOCH_OFFSET) * 1000) },
  };
  let at = 150;
  while (at + 4 <= bytes.length) {
    const id = bytes.readInt16BE(at), length = bytes.readInt16BE(at + 2);
    if (id === -1) return out;
    const data = bytes.subarray(at + 4, at + 4 + length);
    if (id === 18) out.target.path = data.toString('utf8');
    if (id === 19) out.volume.mount = data.toString('utf8');
    if (id === 0) out.target.folderName = data.toString('utf8');
    if (id === 1) out.target.cnidPath = Array.from({ length: length / 4 }, (_, i) => data.readUInt32BE(i * 4));
    at += 4 + length + (length & 1);
  }
  throw new Error('Alias record has no end tag');
}

// The 16-byte icon location value: centre x and y in points, then Finder's
// fixed "no label offset" marker words.
export function iconLocation(x, y) {
  return Buffer.concat([u32(x), u32(y), u32(0xffffffff), u32(0xffff0000)]);
}

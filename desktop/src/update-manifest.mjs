import { types } from 'node:util';

export const UPDATE_MANIFEST_MAX_BYTES = 16384;
const typedArray = Object.getPrototypeOf(Uint8Array.prototype);
const actualByteLength = Object.getOwnPropertyDescriptor(typedArray, 'byteLength').get;
const actualBuffer = Object.getOwnPropertyDescriptor(typedArray, 'buffer').get;

// Supplied bytes only. Decoding establishes neither provenance nor compatibility.
// Keep duplicate detection before JSON.parse can discard ambiguous members.
export function decodeUpdateManifest(bytes) {
  if (!(bytes instanceof Uint8Array)) throw new Error('Invalid manifest bytes');
  const length = actualByteLength.call(bytes);
  // A subclass may override byteLength/buffer. Shared backing could grow
  // between measuring and decoding, so only an unshared view is accepted.
  if (length === 0 || length > UPDATE_MANIFEST_MAX_BYTES || types.isSharedArrayBuffer(actualBuffer.call(bytes))) throw new Error('Invalid manifest byte length');
  const text = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(bytes);
  let pos = 0;
  const fail = () => { throw new Error('Invalid desktop update manifest'); };
  const space = () => { while (/[\x20\t\r\n]/u.test(text[pos] ?? '') && pos < text.length) pos++; };
  const string = () => {
    const start = pos++;
    while (pos < text.length) {
      const char = text[pos++];
      if (char === '"') return JSON.parse(text.slice(start, pos));
      if (char === '\\') pos++;
    }
    return fail();
  };
  const value = (depth = 0) => {
    if (depth > 16) return fail();
    space();
    if (text[pos] === '"') return string();
    if (text[pos] === '{') {
      pos++;
      const object = Object.create(null);
      space();
      if (text[pos] === '}') { pos++; return object; }
      for (;;) {
        space();
        if (text[pos] !== '"') return fail();
        const key = string();
        if (Object.hasOwn(object, key)) return fail();
        space();
        if (text[pos++] !== ':') return fail();
        object[key] = value(depth + 1);
        space();
        const next = text[pos++];
        if (next === '}') return object;
        if (next !== ',') return fail();
      }
    }
    if (text[pos] === '[') {
      pos++;
      const array = [];
      space();
      if (text[pos] === ']') { pos++; return array; }
      for (;;) {
        array.push(value(depth + 1));
        space();
        const next = text[pos++];
        if (next === ']') return array;
        if (next !== ',') return fail();
      }
    }
    const token = /^(?:true|false|null|-?(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?)/u.exec(text.slice(pos));
    if (!token) return fail();
    pos += token[0].length;
    // The existing numeric fields are positive integers. Validate the token
    // before Number conversion can round a fractional or oversized identity.
    if (/^[-0-9]/u.test(token[0]) && (!/^(?:0|[1-9][0-9]*)$/u.test(token[0]) || !Number.isSafeInteger(Number(token[0])))) return fail();
    return JSON.parse(token[0]);
  };
  const manifest = value();
  space();
  if (pos !== text.length) return fail();
  const keys = ['format', 'version', 'commit', 'platform', 'arch', 'schema', 'control_protocol', 'host_capability', 'files'];
  const exactKeys = (object, names) => object !== null && typeof object === 'object' && !Array.isArray(object) &&
    Object.keys(object).length === names.length && names.every(name => Object.hasOwn(object, name));
  const matches = (pattern, input) => typeof input === 'string' && pattern.test(input);
  if (!exactKeys(manifest, keys) || manifest.format !== 1 ||
      !matches(/^[0-9]+\.[0-9]+\.[0-9]+(?:-dev\.[0-9a-f]{40})?$/u, manifest.version) ||
      !matches(/^[0-9a-f]{40}$/u, manifest.commit) || manifest.platform !== 'darwin' ||
      !['arm64', 'x64'].includes(manifest.arch) || !Number.isSafeInteger(manifest.schema) || manifest.schema < 1 ||
      !matches(/^[1-9][0-9]*\.[0-9]+$/u, manifest.control_protocol) || manifest.host_capability !== 'input-batch-v1' ||
      !exactKeys(manifest.files, ['hataori', 'hataori-desktop-transport']) ||
      !Object.values(manifest.files).every(digest => matches(/^[0-9a-f]{64}$/u, digest))) return fail();
  // Copy into ordinary frozen records, preserving every supplied identity byte.
  return Object.freeze({ ...manifest, files: Object.freeze({ ...manifest.files }) });
}

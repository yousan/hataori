import { updateReleaseIdentity } from './update-compatibility.mjs';
import { decodeUpdateManifest } from './update-manifest.mjs';
import { verifyUpdatePayload } from './update-payload.mjs';

// The manifest keys this bundle verifies, in verification order.
export const UPDATE_PAYLOAD_BUNDLE_FILES = Object.freeze(['hataori', 'hataori-desktop-transport']);
const entryKeys = ['reader', 'sourceIdentity', 'byteLength', 'maxBytes'];

const exactKeys = (object, names) => object !== null && typeof object === 'object' && !Array.isArray(object) &&
  Reflect.ownKeys(object).length === names.length && names.every(name => Object.hasOwn(object, name));
// Supplied bytes only. Decode one manifest with the strict decoder and verify
// exactly its two named payloads with the bounded verifier, each against the
// digest under its own manifest key:
//
//   verifyUpdatePayloadBundle({ manifestBytes, signal, payloads: {
//     hataori: { reader, sourceIdentity, byteLength, maxBytes },
//     'hataori-desktop-transport': { reader, sourceIdentity, byteLength, maxBytes } } })
//
// Every reader follows verifyUpdatePayload's contract, and the caller
// transfers all of them: each one supplied is closed exactly once, whether or
// not it was read, and none is written to. sourceIdentity, byteLength and
// maxBytes come independently from the caller, never from payload text; the
// expected digest comes only from the manifest, so an entry cannot carry one.
//
// The result exists only after both readers reached exact EOF with matching
// bytes and closed successfully. It records byte equality for this exact
// decoded candidate: not signature or provenance, compatibility, selection or
// installation authority. It deliberately has no verifiedIdentity; only an
// authoritative caller may set that after its own verification.
export async function verifyUpdatePayloadBundle({ manifestBytes, payloads, signal } = {}) {
  // Read every supplied entry once, before anything can fail, so that each
  // acquired reader can be released even when the bundle is refused. A reader
  // is registered before any other property is read, and one failing entry
  // does not stop the others from being collected.
  const readers = new Map();
  const entries = new Map();
  const acquire = reader => {
    if (reader === null || (typeof reader !== 'object' && typeof reader !== 'function')) return undefined;
    let source = readers.get(reader);
    if (source) return source;
    let closed = false;
    let read;
    let close;
    source = {
      valid: false,
      get closed() { return closed; },
      read: options => read.call(reader, options),
      close: async () => {
        if (closed) return;
        closed = true;
        if (typeof close === 'function') await close.call(reader);
      },
    };
    readers.set(reader, source);
    close = reader.close;
    read = reader.read;
    source.valid = typeof read === 'function' && typeof close === 'function';
    return source;
  };
  let failure;
  const fail = error => { failure ??= { error }; };
  let keys = [];
  try {
    if (payloads !== null && typeof payloads === 'object') keys = Reflect.ownKeys(payloads);
  } catch (error) {
    fail(error);
  }
  for (const key of keys) {
    try {
      const entry = payloads[key];
      if (entry === null || typeof entry !== 'object') {
        entries.set(key, undefined);
        continue;
      }
      const reader = entry.reader;
      const source = acquire(reader);
      const { sourceIdentity, byteLength, maxBytes } = entry;
      entries.set(key, { keys: Reflect.ownKeys(entry), source, sourceIdentity, byteLength, maxBytes });
    } catch (error) {
      fail(error);
    }
  }

  let result;
  try {
    if (failure) throw failure.error;
    // Decoded before the first await: later changes to manifestBytes cannot
    // substitute another candidate for the one these payloads are checked against.
    const manifest = decodeUpdateManifest(manifestBytes);
    const releaseIdentity = updateReleaseIdentity(manifest);
    if (releaseIdentity === null) throw new Error('Invalid desktop update manifest');
    if (!(signal instanceof AbortSignal)) throw new Error('Invalid payload bundle signal');
    // Exactly the two manifest keys, each with one distinct reader and source.
    // A missing, extra, duplicated or digest-carrying entry is refused unread.
    const validEntry = entry => entry !== undefined && entry.source?.valid === true &&
      entry.keys.length === entryKeys.length && entryKeys.every(key => entry.keys.includes(key));
    if (!exactKeys(payloads, UPDATE_PAYLOAD_BUNDLE_FILES) ||
        !UPDATE_PAYLOAD_BUNDLE_FILES.every(name => validEntry(entries.get(name)))) {
      throw new Error('Invalid payload bundle');
    }
    const [first, second] = UPDATE_PAYLOAD_BUNDLE_FILES.map(name => entries.get(name));
    if (first.source === second.source || first.sourceIdentity === second.sourceIdentity) {
      throw new Error('Duplicate payload bundle source');
    }
    signal.throwIfAborted();
    const receipts = {};
    for (const name of UPDATE_PAYLOAD_BUNDLE_FILES) {
      const { source, sourceIdentity, byteLength, maxBytes } = entries.get(name);
      receipts[name] = await verifyUpdatePayload(source, { sourceIdentity, byteLength, maxBytes, signal,
        sha256: manifest.files[name] });
    }
    result = Object.freeze({ releaseIdentity, manifest, receipts: Object.freeze(receipts) });
  } catch (error) {
    fail(error);
  }

  // Release every reader not already closed by its verification: those after
  // a failed file, and all of them when the bundle was refused before reading.
  // A release failure is never a successful bundle; on an earlier failure the
  // first error is kept.
  for (const source of readers.values()) {
    if (source.closed) continue;
    try {
      await source.close();
    } catch (error) {
      fail(error);
    }
  }
  if (failure) throw failure.error;
  signal.throwIfAborted();
  return result;
}

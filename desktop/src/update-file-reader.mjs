import { UPDATE_PAYLOAD_CHUNK_BYTES } from './update-payload.mjs';

// Handles already adopted by a reader; a second adoption would mean two owners.
const adopted = new WeakSet();

// adoptUpdatePayloadFile turns an already opened regular-file FileHandle
// (node:fs/promises open) into the reader verifyUpdatePayload consumes.
//
// Ownership transfers when this returns: from then on only the reader may use
// the handle, and reader.close() (which verifyUpdatePayload always calls)
// releases it exactly once on every outcome. The caller must not read, close
// or adopt the handle again. If this throws, nothing was adopted.
//
// The reader only reads through the supplied descriptor, from offset 0 with
// explicit positions, at most maxBytes per call into a fresh buffer. It never
// opens a pathname, so renaming or replacing the original path after opening
// cannot redirect it, and it never writes, truncates or removes anything. It
// selects no artifact and makes no network call. Bytes are not buffered beyond
// the current read.
//
// The descriptor reads the file as it is at each read: a receipt from
// verifyUpdatePayload proves byte equality of what was read, not that the
// expected digest came from a trusted manifest, and nothing prevents another
// process from changing the file after (or while) it was read.
export function adoptUpdatePayloadFile(handle) {
  if (!handle || typeof handle !== 'object' || !Number.isSafeInteger(handle.fd) || handle.fd < 0 ||
      typeof handle.read !== 'function' || typeof handle.stat !== 'function' ||
      typeof handle.close !== 'function') throw new Error('Invalid payload file descriptor');
  if (adopted.has(handle)) throw new Error('Payload file descriptor already adopted');
  adopted.add(handle);
  const read = handle.read.bind(handle);
  const stat = handle.stat.bind(handle);
  const release = handle.close.bind(handle);

  let position = 0;
  let checked = false;
  let failed = null;
  let pending = null;
  let closing = null;

  async function readOnce(maxBytes, signal) {
    if (!checked) {
      const info = await stat();
      signal.throwIfAborted();
      if (!info.isFile()) throw new Error('Payload descriptor is not a regular file');
      checked = true;
    }
    const buffer = new Uint8Array(maxBytes);
    const { bytesRead } = await read(buffer, 0, maxBytes, position);
    signal.throwIfAborted();
    if (!Number.isSafeInteger(bytesRead) || bytesRead < 0 || bytesRead > maxBytes) throw new Error('Invalid payload file read');
    if (bytesRead === 0) return { done: true };
    position += bytesRead;
    return { done: false, value: buffer.subarray(0, bytesRead) };
  }

  return Object.freeze({
    async read({ maxBytes, signal } = {}) {
      if (closing) throw new Error('Payload reader closed');
      if (failed) throw failed;
      if (pending) throw new Error('Concurrent payload read');
      if (!Number.isSafeInteger(maxBytes) || maxBytes <= 0 || maxBytes > UPDATE_PAYLOAD_CHUNK_BYTES ||
          !(signal instanceof AbortSignal)) throw new Error('Invalid payload read request');
      signal.throwIfAborted();
      pending = readOnce(maxBytes, signal);
      try {
        return await pending;
      } catch (error) {
        // A cancelled or failed reader never reads again.
        failed = error;
        throw error;
      } finally {
        pending = null;
      }
    },
    close() {
      if (!closing) {
        const inflight = pending;
        closing = (async () => {
          // Let an in-flight read settle so the descriptor is not closed under it.
          if (inflight) await inflight.catch(() => {});
          await release();
        })();
      }
      return closing;
    },
  });
}

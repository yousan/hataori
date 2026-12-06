import { createHash } from 'node:crypto';
import { setImmediate } from 'node:timers/promises';
import { types } from 'node:util';

const typedArrayByteLength = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(Uint8Array.prototype), 'byteLength').get;
const typedArrayBuffer = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(Uint8Array.prototype), 'buffer').get;

export const UPDATE_PAYLOAD_CHUNK_BYTES = 64 * 1024;

// The caller exclusively transfers one reader until close completes. read({
// maxBytes, signal }) must return {done: boolean, value?: Uint8Array}, use at
// most maxBytes per read, and honor cancellation and the caller's deadline
// (e.g. AbortSignal.timeout). Non-final reads must make progress. close() must
// release the reader promptly even after cancellation, without modifying or
// deleting source data. This helper cannot preempt a reader violating that
// contract. No network, archive, installation or artifact selection occurs.
//
// sourceIdentity and expectations come independently from the caller; they
// must not be obtained from untrusted payload text. The receipt proves only
// byte equality for this consumed source, never expected-digest provenance.
// sourceIdentity is a caller label, not independent source authentication.
// maxBytes bounds accepted/hashed bytes; EOF probing may consume one extra
// byte before rejecting growth. The caller must allow that bounded probe.
export async function verifyUpdatePayload(reader, expectations = {}) {
  if (!reader || typeof reader.read !== 'function' || typeof reader.close !== 'function') throw new Error('Invalid payload reader');
  const read = reader.read.bind(reader);
  const close = reader.close.bind(reader);
  let signal;
  let receipt;
  try {
    const { sourceIdentity, sha256, byteLength, maxBytes, signal: suppliedSignal } = expectations ?? {};
    signal = suppliedSignal;
    if (typeof sourceIdentity !== 'string' || sourceIdentity.length === 0 || sourceIdentity.length > 4096 ||
        typeof sha256 !== 'string' || !/^[0-9a-f]{64}$/u.test(sha256) ||
        !Number.isSafeInteger(byteLength) || byteLength <= 0 ||
        !Number.isSafeInteger(maxBytes) || maxBytes < byteLength ||
        !(signal instanceof AbortSignal)) throw new Error('Invalid payload expectations');
    signal.throwIfAborted();
    const hash = createHash('sha256');
    let total = 0;
    let reads = 0;
    for (;;) {
      // Immediate/synchronous sources must still let deadline timers fire.
      if (++reads % 64 === 0) await setImmediate();
      signal.throwIfAborted();
      // Probe at most one extra byte to distinguish exact EOF from growth.
      const limit = Math.min(UPDATE_PAYLOAD_CHUNK_BYTES, byteLength - total + 1);
      const chunk = await read({ maxBytes: limit, signal });
      signal.throwIfAborted();
      const { done, value } = chunk ?? {};
      if (typeof done !== 'boolean' ||
          (value !== undefined && !(value instanceof Uint8Array))) throw new Error('Invalid payload read');
      // Properties of a Uint8Array subclass may lie; hash.update uses its
      // actual backing bytes, so length checks must use the same internal view.
      // Shared backing could grow between measuring and hashing on a worker.
      if (value !== undefined && types.isSharedArrayBuffer(typedArrayBuffer.call(value))) throw new Error('Shared payload bytes refused');
      const size = value === undefined ? 0 : typedArrayByteLength.call(value);
      if (done) {
        if (size) throw new Error('Invalid payload EOF');
        break;
      }
      if (size === 0 || size > limit || size > maxBytes - total || size > byteLength - total) throw new Error('Payload length mismatch');
      hash.update(value);
      total += size;
    }
    if (total !== byteLength) throw new Error('Payload length mismatch');
    const digest = hash.digest('hex');
    if (digest !== sha256) throw new Error('Payload checksum mismatch');
    receipt = Object.freeze({ sourceIdentity, sha256: digest, byteLength: total, maxBytes });
  } finally {
    // A release failure is not successful verification, even after matching EOF.
    await close();
  }
  signal.throwIfAborted();
  return receipt;
}

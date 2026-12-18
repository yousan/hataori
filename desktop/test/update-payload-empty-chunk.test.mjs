import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { test } from 'node:test';
import { verifyUpdatePayload } from '../src/update-payload.mjs';

// Negative control for the per-chunk size check: an empty non-final chunk
// followed by valid bytes would verify if `size === 0` were not refused, so
// removing that guard fails this test at once instead of looping forever.
test('an empty non-final chunk is refused after one read even when valid bytes follow', { timeout: 10_000 }, async () => {
  const bytes = Buffer.from('normalized offline payload bytes');
  const reader = { reads: 0, closes: 0,
    async read({ signal }) {
      signal.throwIfAborted();
      switch (this.reads++) {
        case 0: return { done: false, value: new Uint8Array(0) };
        case 1: return { done: false, value: bytes };
        default: return { done: true };
      }
    },
    async close() { this.closes++; },
  };
  const expectations = { sourceIdentity: 'candidate-A', sha256: createHash('sha256').update(bytes).digest('hex'),
    byteLength: bytes.length, maxBytes: bytes.length,
    // Ends a looping verification before the test timeout, which alone would
    // only mark the test failed and leave the loop holding the process.
    signal: AbortSignal.timeout(5_000) };
  await assert.rejects(verifyUpdatePayload(reader, expectations), /Payload length mismatch/u);
  assert.equal(reader.reads, 1);
  assert.equal(reader.closes, 1);
});

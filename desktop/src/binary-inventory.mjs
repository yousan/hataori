import { planBinaryRetention } from './binary-retention.mjs';

const generation = value => Number.isSafeInteger(value) && value >= 0;
const text = value => typeof value === 'string' && value.length > 0;
const defaults = Object.freeze({
  releases: { maxEntries: 4096, maxPages: 64, pageSize: 128 },
  hosts: { maxEntries: 16384, maxPages: 256, pageSize: 128 },
  hooks: { maxEntries: 16384, maxPages: 256, pageSize: 128 },
});

// Collects normalized authoritative facts, never filesystem/process output.
// readGeneration({signal}) returns a monotonic safe integer, never reused across
// restarts. ALL release/selection/host/hook changes advance it. Readers and the
// caller's synchronization must establish that contract; this is advice only.
// readSelection returns {currentRelease, candidateRelease, resolution:'exact'}.
// readReleases/readHosts/readHooks receive {generation,cursor,limit,signal}; each
// page is {entries, complete, nextCursor}. Start cursor is null. Only the final
// page attests complete:true with nextCursor:null. An intermediate page has
// complete:false and a nonempty opaque cursor. Release/reference entry shapes
// are exactly the shipped planBinaryRetention contract; references retain their
// observed generation and exact run/hook identity (no inferred resolution).
// Readers must bound their own I/O and include detached/daemonless hosts and
// hook-only references regardless of PIDs/liveness. Separate per-source bounds
// limit entries, pages and requested page size. Exhaustion is incomplete advice.
// No deletion authority, live parser, candidate execution or GC is provided.
// Recollect under future consumers' synchronization before acting on any advice.
export async function collectBinaryInventory({ readGeneration, readSelection, readReleases, readHosts,
  readHooks, signal, bounds = {} } = {}) {
  const facts = { complete: false, releases: [], hosts: [], hooks: [] };
  const fail = reason => Object.freeze({ ...planBinaryRetention(facts), complete: false,
    reason, unreferenced: Object.freeze([]) });
  async function read(callback, context = {}, validate = () => {}) {
    if (signal?.aborted) throw new Error('cancelled');
    let onAbort;
    try {
      const result = await Promise.race([
        Promise.resolve().then(() => callback({ ...context, signal })),
        new Promise((resolve, reject) => {
          if (signal) {
            onAbort = () => reject(new Error('cancelled'));
            signal.addEventListener('abort', onAbort, { once: true });
          }
        }),
      ]);
      if (signal?.aborted) throw new Error('cancelled');
      // Check collection bounds before copying any callback-owned page data.
      validate(result);
      // Readers may reuse their objects. Keep each page/selection as observed.
      return structuredClone(result);
    } finally {
      if (onAbort) signal.removeEventListener('abort', onAbort);
    }
  }
  try {
    const limits = {};
    for (const key of ['releases', 'hosts', 'hooks']) {
      const limit = { ...defaults[key], ...bounds?.[key] };
      if (!Number.isSafeInteger(limit.maxEntries) || limit.maxEntries < 1 || limit.maxEntries > 65536 ||
          !Number.isSafeInteger(limit.maxPages) || limit.maxPages < 1 || limit.maxPages > 1024 ||
          !Number.isSafeInteger(limit.pageSize) || limit.pageSize < 1 || limit.pageSize > 4096) return fail('bounds_invalid');
      limits[key] = limit;
    }
    facts.generation = await read(readGeneration);
    if (!generation(facts.generation)) return fail('generation_unknown');
    const selection = await read(readSelection);
    facts.currentRelease = selection?.currentRelease;
    facts.candidateRelease = selection?.candidateRelease;
    if (selection?.resolution !== 'exact' || !text(facts.currentRelease) || !text(facts.candidateRelease)) return fail('selection_unresolved');

    async function pages(key, callback) {
      const { maxEntries, maxPages, pageSize } = limits[key];
      const cursors = new Set();
      let cursor = null;
      for (let index = 0; index < maxPages; index++) {
        const limit = Math.min(pageSize, maxEntries - facts[key].length);
        if (limit < 1) throw new Error('entry bound');
        const page = await read(callback, { generation: facts.generation, cursor, limit }, value => {
          if (!Array.isArray(value?.entries) || value.entries.length > limit || typeof value.complete !== 'boolean') throw new Error('invalid page');
          if (value.nextCursor !== null && (!text(value.nextCursor) || value.nextCursor.length > 1024)) throw new Error('invalid cursor');
        });
        facts[key].push(...page.entries);
        if (page.complete === true && page.nextCursor === null) return;
        if (page.complete !== false || !text(page.nextCursor) || page.nextCursor.length > 1024 || cursors.has(page.nextCursor)) throw new Error('incomplete page');
        cursors.add(page.nextCursor);
        cursor = page.nextCursor;
      }
      throw new Error('page bound');
    }
    await pages('releases', readReleases);
    await pages('hosts', readHosts);
    await pages('hooks', readHooks);
    const finalSelection = await read(readSelection);
    facts.observedGeneration = await read(readGeneration);
    if (!generation(facts.observedGeneration) || facts.generation !== facts.observedGeneration) return fail('generation_changed');
    if (finalSelection?.resolution !== 'exact' || selection.currentRelease !== finalSelection.currentRelease ||
        selection.candidateRelease !== finalSelection.candidateRelease) return fail('selection_changed');
    if (signal?.aborted) return fail('cancelled');
    facts.complete = true;
    return planBinaryRetention(facts);
  } catch {
    return fail(signal?.aborted ? 'cancelled' : 'inventory_incomplete');
  }
}

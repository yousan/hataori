import { isDeepStrictEqual } from 'node:util';
import { decideUpdateCompatibility, updateReleaseIdentity } from './update-compatibility.mjs';

const generation = value => Number.isSafeInteger(value) && value >= 0;
const text = value => typeof value === 'string' && value.length > 0;
const refuse = reason => Object.freeze({ eligible: false, reason, observation: null });
const same = isDeepStrictEqual;
// Enumeration and capability order carry no identity. Compare by run identity;
// duplicate/unknown runs are still rejected by the compatibility reducer.
const orderedHosts = inventory => ({ ...inventory, entries: inventory.entries.map(host => ({ ...host,
  capabilities: Array.isArray(host?.capabilities) ? [...host.capabilities].sort() : host?.capabilities,
})).sort((left, right) => {
  const a = String(left.runIdentity), b = String(right.runIdentity);
  return a < b ? -1 : a > b ? 1 : 0;
}) });
function freeze(value) {
  if (value && typeof value === 'object') {
    for (const child of Object.values(value)) freeze(child);
    Object.freeze(value);
  }
  return value;
}

// Read-only normalized callback contract (no process execution or live parser):
// readGeneration -> monotonic safe integer, never reused across restarts;
// readCandidate -> { manifest, verifiedIdentity, appVersion, daemonVersion };
// readCurrent -> { selectionIdentity, appVersion, daemonVersion, platform, arch,
//                  controlProtocol, database: { schema, ...authoritative facts } };
// readHosts -> { complete: true, entries: ALL hosts, including detached hosts };
// entries carry runIdentity/releaseIdentity/controlProtocol/capabilities.
// probeDatabase({ candidateIdentity, candidate, current, signal }) -> explicit
// { candidateIdentity, schema, compatible }; probeHost additionally receives host
// and returns { candidateIdentity, runIdentity, releaseIdentity, compatible }.
// Every callback receives signal; readers must bound their own I/O and attest to
// completeness. Every candidate/selection/database/host fact change must advance
// the generation. The caller owns synchronization and provenance verification.
// This observation expires on change: recollect under the future switch's lock.
// It is advice, never switch authority or a claim that a candidate was executed.
export async function collectUpdateObservation({ readGeneration, readCandidate, readCurrent, readHosts,
  probeDatabase, probeHost, signal, maxHosts = 1024 } = {}) {
  if (!Number.isSafeInteger(maxHosts) || maxHosts < 1 || maxHosts > 65536) return refuse('bounds_invalid');
  // Race cancellation even if a reader never settles. Keep its rejection handled
  // and remove the listener on either outcome; no uncertain operation is retried.
  async function read(callback, context = {}, validate = () => true) {
    if (signal?.aborted) throw new Error('cancelled');
    let onAbort;
    try {
      const value = await Promise.race([
        Promise.resolve().then(() => callback({ ...context, signal })),
        new Promise((resolve, reject) => {
          if (signal) {
            onAbort = () => reject(new Error('cancelled'));
            signal.addEventListener('abort', onAbort, { once: true });
          }
        }),
      ]);
      if (signal?.aborted) throw new Error('cancelled');
      // Refuse incomplete or oversized inventories before copying any entries.
      if (!validate(value)) return null;
      return freeze(structuredClone(value));
    } finally {
      if (onAbort) signal.removeEventListener('abort', onAbort);
    }
  }
  const complete = inventory => inventory?.complete === true && Array.isArray(inventory.entries) && inventory.entries.length <= maxHosts;
  try {
    const before = await read(readGeneration);
    if (!generation(before)) return refuse('generation_unknown');
    const candidate = await read(readCandidate);
    const candidateIdentity = updateReleaseIdentity(candidate?.manifest);
    if (!candidateIdentity || candidate?.verifiedIdentity !== candidateIdentity) return refuse('verification_unknown');
    const current = await read(readCurrent);
    if (!text(current?.selectionIdentity)) return refuse('selection_unknown');
    const inventory = await read(readHosts, {}, complete);
    if (!complete(inventory)) return refuse('hosts_unknown');
    const context = { candidateIdentity, candidate, current };
    const compatibility = await read(probeDatabase, context);
    const entries = [];
    for (const host of inventory.entries) {
      const proof = await read(probeHost, { ...context, host });
      entries.push({ ...host, compatibility: proof });
    }
    // Recheck identities and completeness as well as the shared generation.
    // Clone each read immediately so callback-owned objects cannot rewrite history.
    const finalCandidate = await read(readCandidate);
    const finalCurrent = await read(readCurrent);
    const finalInventory = await read(readHosts, {}, complete);
    const after = await read(readGeneration);
    if (!generation(after) || before !== after) return refuse('generation_changed');
    if (!same(candidate, finalCandidate)) return refuse('candidate_changed');
    if (!same(current, finalCurrent)) return refuse('selection_changed');
    if (!complete(finalInventory) || !same(orderedHosts(inventory), orderedHosts(finalInventory))) return refuse('hosts_changed');
    if (signal?.aborted) return refuse('cancelled');
    const observation = freeze({ generation: before, observedGeneration: after, candidate,
      current: { ...current, database: { ...current.database, compatibility }, hosts: { complete: true, entries } } });
    const decision = decideUpdateCompatibility(observation);
    if (!decision.eligible) return refuse(decision.reason);
    return Object.freeze({ ...decision, observation });
  } catch {
    return refuse(signal?.aborted ? 'cancelled' : 'observation_failed');
  }
}

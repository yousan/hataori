const identity = value => typeof value === 'string' && value.length > 0;
const generation = value => Number.isSafeInteger(value) && value >= 0;

// Pure retention advice over authoritative normalized facts, never deletion
// permission. Releases are { identity, resolution: 'exact' }; references are
// { identity, releaseIdentity, resolution: 'exact', generation }. Identities
// are canonical release/run/hook identities supplied by the collector, not
// paths, aliases, PIDs or version-prefix matches. Missing/stale/alias resolution
// must be represented explicitly; this function does not resolve observations.
//
// complete attests to ALL releases and host/hook references, including detached
// hosts whose daemon is gone. The collector reads a monotonic generation before
// collection and observedGeneration after it; every new/changed reference must
// advance that generation, which must never be reused across collector restarts.
// Advice expires when that generation changes. A future consumer must recollect
// under its own synchronization and data-protection policy before taking action.
export function planBinaryRetention(facts = {}) {
  const { releases, currentRelease, candidateRelease, hosts, hooks } = facts ?? {};
  const known = new Set();
  if (Array.isArray(releases)) {
    for (const release of releases) if (identity(release?.identity)) known.add(release.identity);
  }
  for (const release of [currentRelease, candidateRelease]) if (identity(release)) known.add(release);
  for (const references of [hosts, hooks]) {
    if (Array.isArray(references)) for (const reference of references) {
      if (identity(reference?.releaseIdentity)) known.add(reference.releaseIdentity);
    }
  }
  const result = (complete, reason, retained = known, unreferenced = []) => Object.freeze({
    complete, reason, generation: generation(facts?.generation) ? facts.generation : null,
    retained: Object.freeze([...retained].sort()), unreferenced: Object.freeze([...unreferenced].sort()),
  });
  // An incomplete inventory conservatively retains every observed release and
  // never identifies a release as unreferenced, even if other facts look good.
  if (!generation(facts?.generation) || !generation(facts?.observedGeneration)) return result(false, 'generation_unknown');
  if (facts.generation !== facts.observedGeneration) return result(false, 'generation_changed');
  if (facts.complete !== true || !Array.isArray(releases) || !Array.isArray(hosts) || !Array.isArray(hooks)) return result(false, 'inventory_incomplete');
  const available = new Set();
  for (const release of releases) {
    if (!identity(release?.identity) || release.resolution !== 'exact') return result(false, 'release_unresolved');
    if (available.has(release.identity)) return result(false, 'release_ambiguous');
    available.add(release.identity);
  }
  if (!identity(currentRelease) || !identity(candidateRelease) ||
      !available.has(currentRelease) || !available.has(candidateRelease)) return result(false, 'selected_release_unknown');
  const retained = new Set([currentRelease, candidateRelease]);
  for (const references of [hosts, hooks]) {
    const seen = new Set();
    for (const reference of references) {
      if (!identity(reference?.identity) || !identity(reference.releaseIdentity) ||
          reference.resolution !== 'exact') return result(false, 'reference_unresolved');
      if (seen.has(reference.identity)) return result(false, 'reference_ambiguous');
      seen.add(reference.identity);
      if (reference.generation !== facts.generation) return result(false, 'reference_stale');
      if (!available.has(reference.releaseIdentity)) return result(false, 'reference_release_unknown');
      // No liveness or daemon/PID test: hosts and hooks independently retain
      // their exact referenced release, including daemonless detached hosts.
      retained.add(reference.releaseIdentity);
    }
  }
  return result(true, 'complete', retained, [...available].filter(release => !retained.has(release)));
}

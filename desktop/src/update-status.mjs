const phases = ['check', 'download', 'stage', 'selection', 'running'];
const outcomes = ['pending', 'confirmed', 'failed', 'unknown'];
const identity = value => typeof value === 'string' && value.length > 0;
// Only bounded stable numeric release labels can cross this display boundary.
// Prerelease/build/provider labels require a separately reviewed display policy.
const release = /^v?(?:0|[1-9][0-9]{0,7})\.(?:0|[1-9][0-9]{0,7})\.(?:0|[1-9][0-9]{0,7})$/u;
const version = value => typeof value === 'string' && value.length <= 27 && release.exec(value)?.[0] === value ? value : null;

// Pure normalized status projection; no provider payload/error is interpreted.
// The caller supplies an authoritative target and a fresh observation bound to
// its identity/version AND the exact instance, attempt, phase and observation
// revision. The revision must change whenever relevant facts become stale,
// including restarts within one attempt; it is not a version or settings digest.
// The *Identity proof fields mean confirmed verification,
// compatibility, selection and running observations for that exact candidate;
// they are never inferred from a version string or used as mutation authority.
// This consumes compatibility decisions, without deciding compatibility itself.
// Pending/confirmed early phases are distinct observations, not update success.
// This conservative projection requires a known target, including during check.
export function projectUpdateStatus(input = {}) {
  const facts = input ?? {};
  const phase = phases.includes(facts.phase) ? facts.phase : 'unknown';
  const intent = ['running', 'stopped'].includes(facts.intent) ? facts.intent : 'unknown';
  const currentVersion = version(facts.currentVersion);
  const targetVersion = version(facts.target?.version);
  const status = (state, reason) => Object.freeze({ state, reason, phase, intent, currentVersion, targetVersion });
  const unknown = reason => status('unknown', reason);
  if (phase === 'unknown') return unknown('phase_unknown');
  if (!currentVersion || !targetVersion) return unknown('version_unknown');
  if (intent === 'unknown') return unknown('intent_unknown');
  const target = facts.target;
  const observed = facts.observation;
  const binding = ['instanceIdentity', 'attemptIdentity', 'revision'];
  if (!binding.every(key => identity(facts[key]) && identity(observed?.[key]))) return unknown('observation_unknown');
  if (!binding.every(key => facts[key] === observed[key]) || phase !== observed.phase) return unknown('observation_mismatch');
  if (!identity(target.identity) || !identity(observed?.candidateIdentity)) return unknown('candidate_unknown');
  if (target.identity !== observed.candidateIdentity) return unknown('candidate_mismatch');
  if (observed.version !== targetVersion) return unknown('version_mismatch');
  if (!outcomes.includes(observed.outcome) || observed.outcome === 'unknown') return unknown('outcome_unknown');
  if (observed.outcome === 'failed') return status('failed', 'update_failed');
  const confirmed = observed.outcome === 'confirmed';
  if (phase === 'check') return status(confirmed ? 'checked' : 'checking', confirmed ? 'check_confirmed' : 'check_pending');
  if (phase === 'download') return status(confirmed ? 'downloaded' : 'downloading', confirmed ? 'download_confirmed' : 'download_pending');
  if (phase === 'stage' && !confirmed) return status('staging', 'stage_pending');
  if (observed.verifiedIdentity !== target.identity) return unknown('verification_unconfirmed');
  if (phase === 'stage') return status('staged', 'stage_verified');
  if (observed.compatibleIdentity !== target.identity) return unknown('compatibility_unconfirmed');
  if (phase === 'selection' && !confirmed) return status('selecting', 'selection_pending');
  if (observed.selectedIdentity !== target.identity) return unknown('selection_unconfirmed');
  if (phase === 'selection') return status('selected', 'selection_confirmed');
  if (intent === 'stopped') return status('stopped', 'persistent_stop');
  if (!confirmed) return status('awaiting_running', 'running_pending');
  if (observed.runningIdentity !== target.identity || currentVersion !== targetVersion) return unknown('running_unconfirmed');
  return status('complete', 'running_verified');
}

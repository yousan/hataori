const identity = value => typeof value === 'string' && value.length > 0;
const intents = ['running', 'stopped'];
const stages = ['verification', 'compatibility', 'switch', 'settlement'];
const outcomes = ['confirmed', 'pending', 'unknown', 'failed'];
const result = (state, reason, intent) => Object.freeze({ state, reason, intent });

// Pure normalized-policy classification, never a receipt parser or executor.
// The caller must authoritatively bind the whole observation and its stages to
// the exact instance/attempt/candidate tuple. "pending" means known not to have
// completed; a lost response is "unknown", even if selected bytes match.
// previousSelectionRevision is the exact pre-update selection, not a version.
// These are caller-established update revisions, not State.Selection.Revision
// (which is an integration-settings digest and does not track update attempts).
// A confirmed switch supplies committedSelectionRevision; candidate selection
// must carry that revision AND the attempt and candidate identities.
// Confirmed settlement means the desired postcondition was verified: the exact
// candidate running for running intent, or persistent Stop retained for stopped
// intent. No result grants retry/rollback/Start authority or database restoration.
export function classifyUpdateRecovery(input = {}) {
  const { attempt, observation } = input ?? {};
  const intent = intents.includes(observation?.intent) ? observation.intent : 'unknown';
  const reconcile = reason => result('reconciliation_required', reason, intent);
  if (!attempt || !observation ||
      !['instanceIdentity', 'attemptIdentity', 'candidateIdentity'].every(key =>
        identity(attempt[key]) && identity(observation[key])) ||
      !identity(attempt.previousSelectionRevision)) return reconcile('identity_unknown');
  if (!['instanceIdentity', 'attemptIdentity', 'candidateIdentity'].every(key =>
    attempt[key] === observation[key])) return reconcile('identity_mismatch');
  if (!intents.includes(attempt.intent) || intent === 'unknown') return reconcile('intent_unknown');
  if (attempt.intent !== intent) return reconcile('intent_changed');

  const facts = observation.stages;
  if (!facts || !stages.every(key => outcomes.includes(facts[key]))) return reconcile('stage_unknown');
  if (stages.some(key => facts[key] === 'unknown')) return reconcile('stage_unknown');
  if (stages.some(key => facts[key] === 'failed')) return reconcile('stage_failed');
  // Confirmed stages form a prefix. Later success cannot fill earlier gaps.
  const firstPending = stages.findIndex(key => facts[key] === 'pending');
  if (firstPending !== -1 && stages.slice(firstPending).some(key => facts[key] === 'confirmed')) return reconcile('stage_order_invalid');

  const selection = observation.selection;
  if (!selection || !['previous', 'candidate'].includes(selection.state) || !identity(selection.revision)) return reconcile('selection_unknown');
  if (facts.switch === 'confirmed') {
    if (selection.state !== 'candidate' || !identity(observation.committedSelectionRevision) ||
        selection.revision !== observation.committedSelectionRevision ||
        selection.attemptIdentity !== attempt.attemptIdentity ||
        selection.candidateIdentity !== attempt.candidateIdentity) return reconcile('selection_mismatch');
  } else if (selection.state !== 'previous' || selection.revision !== attempt.previousSelectionRevision) {
    return reconcile('selection_mismatch');
  }
  if (firstPending !== -1) return result('pending', `${stages[firstPending]}_pending`, intent);
  return result('complete', 'verified_complete', intent);
}

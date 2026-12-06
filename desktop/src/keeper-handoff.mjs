const text = value => typeof value === 'string' && value.length > 0 && value.length <= 2048;
const generation = value => Number.isSafeInteger(value) && value >= 0;
const daemonState = value => ['running', 'stopped'].includes(value);
const identity = value => value && ['instance', 'distribution', 'user'].every(key => text(value[key]));
const sameIdentity = (left, right) => identity(left) && identity(right) &&
  ['instance', 'distribution', 'user'].every(key => left[key] === right[key]);
const copyIdentity = value => Object.freeze({ instance: value.instance, distribution: value.distribution, user: value.user });

const result = (facts, advice, reason, plan = null, releaseOld = false) => Object.freeze({
  advice, reason, plan, releaseOld,
  desiredDaemonState: daemonState(facts?.desiredDaemonState) ? facts.desiredDaemonState : 'unknown',
  daemonAction: 'none', replayInput: false,
  turnContinuity: advice === 'interrupted-reconcile' ? 'interrupted' : 'unproven',
});

// Pure advice over authoritative normalized collector facts. This is not a
// wire decoder or permission to signal a process. generation/observedGeneration
// bracket collection; every relevant identity, lifetime, readiness, ownership,
// distribution or desired-state change must advance the counter. It must not
// be reused across collector restarts. Recollect under the consumer's own
// synchronization immediately before action; no actual handoff occurs here.
//
// Each keeper is {kind:'keeper', identity, generation, runIdentity, present,
// ready, ownership:'owned'}. Continuity is an explicit contemporaneous overlap
// observation {identity, generation, oldRun, replacementRun, continuous:true}.
// Neither PIDs, relay liveness nor one ready keeper proves continuous overlap.
function inspect(facts) {
  const refuse = reason => result(facts, 'refuse', reason);
  const wait = reason => result(facts, 'wait', reason);
  if (!identity(facts?.identity) || !text(facts?.requestId)) return refuse('identity_unknown');
  if (!daemonState(facts.desiredDaemonState)) return refuse('desired_state_unknown');
  if (!generation(facts.generation) || !generation(facts.observedGeneration)) return refuse('generation_unknown');
  if (facts.generation !== facts.observedGeneration) return wait('generation_changed');
  if (!['running', 'shutdown', 'unknown'].includes(facts.distributionState)) return refuse('distribution_unknown');
  if (facts.distributionState === 'shutdown') return result(facts, 'interrupted-reconcile', 'distribution_shutdown');
  if (facts.distributionState !== 'running') return wait('distribution_unknown');
  if (!['connected', 'lost', 'unknown'].includes(facts.relayState)) return refuse('relay_unknown');
  for (const [name, keeper] of [['old', facts.oldKeeper], ['replacement', facts.replacementKeeper]]) {
    if (!keeper || keeper.kind !== 'keeper' || !text(keeper.runIdentity)) return wait(name + '_keeper_unknown');
    if (!sameIdentity(keeper.identity, facts.identity)) return wait(name + '_identity_mismatch');
    if (keeper.generation !== facts.generation) return wait(name + '_observation_stale');
    if (keeper.ownership !== 'owned') return wait(name + '_ownership_unknown');
    if (keeper.present !== true || keeper.ready !== true) return wait(name + '_not_ready');
  }
  if (facts.oldKeeper.runIdentity === facts.replacementKeeper.runIdentity) return refuse('replacement_not_distinct');
  const overlap = facts.continuity;
  if (!overlap || overlap.continuous !== true || !sameIdentity(overlap.identity, facts.identity) ||
      overlap.generation !== facts.generation || overlap.oldRun !== facts.oldKeeper.runIdentity ||
      overlap.replacementRun !== facts.replacementKeeper.runIdentity) return wait('continuity_unproven');
  return null;
}

// Preparing always retains the old keeper. A plan is a frozen observation
// binding, not a capability or a survival claim. Duplicate inputs are idempotent.
export function prepareKeeperHandoff(facts = {}) {
  const problem = inspect(facts);
  if (problem) return problem;
  const plan = Object.freeze({ kind: 'prepared-keeper-handoff', requestId: facts.requestId,
    identity: copyIdentity(facts.identity), generation: facts.generation,
    desiredDaemonState: facts.desiredDaemonState,
    oldRun: facts.oldKeeper.runIdentity, replacementRun: facts.replacementKeeper.runIdentity });
  return result(facts, 'retain-old', 'prepared', plan);
}

// Commit is still advice only: recheck supplied current facts and the complete
// prepare binding. A stopped daemon remains stopped; no result starts it or
// replays input. Relay loss alone never implies distribution shutdown.
export function commitKeeperHandoff(plan, facts = {}) {
  const planKeys = ['kind', 'requestId', 'identity', 'generation', 'desiredDaemonState', 'oldRun', 'replacementRun'];
  if (!plan || typeof plan !== 'object' || Object.keys(plan).length !== planKeys.length ||
      !planKeys.every(key => Object.hasOwn(plan, key)) || plan.kind !== 'prepared-keeper-handoff' ||
      !identity(plan.identity) || !text(plan.requestId) || !generation(plan.generation) || !daemonState(plan.desiredDaemonState) ||
      !text(plan.oldRun) || !text(plan.replacementRun) || plan.oldRun === plan.replacementRun) return result(facts, 'refuse', 'plan_invalid');
  if (!sameIdentity(plan.identity, facts?.identity) || plan.requestId !== facts?.requestId) return result(facts, 'refuse', 'request_identity_changed');
  const problem = inspect(facts);
  if (problem) return problem;
  if (plan.generation !== facts.generation || plan.desiredDaemonState !== facts.desiredDaemonState ||
      plan.oldRun !== facts.oldKeeper.runIdentity || plan.replacementRun !== facts.replacementKeeper.runIdentity) return result(facts, 'wait', 'observation_changed');
  return result(facts, 'handoff', 'replacement_observed_ready', plan, true);
}

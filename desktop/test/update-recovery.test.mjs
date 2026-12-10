import test from 'node:test';
import assert from 'node:assert/strict';
import { classifyUpdateRecovery } from '../src/update-recovery.mjs';

// Explicit normalized policy facts, not simulated provider output or receipts.
function fixture(intent = 'running') {
  const tuple = { instanceIdentity: 'instance-a', attemptIdentity: 'attempt-a', candidateIdentity: 'release-b' };
  return {
    attempt: { ...tuple, previousSelectionRevision: 'selection-1', intent },
    observation: {
      ...tuple, intent,
      stages: { verification: 'confirmed', compatibility: 'confirmed', switch: 'confirmed', settlement: 'confirmed' },
      committedSelectionRevision: 'selection-2',
      selection: { state: 'candidate', revision: 'selection-2', attemptIdentity: tuple.attemptIdentity, candidateIdentity: tuple.candidateIdentity },
    },
  };
}

test('completion requires exact confirmed switch and desired postcondition, including Stop', () => {
  for (const intent of ['running', 'stopped']) {
    assert.deepEqual(classifyUpdateRecovery(fixture(intent)), { state: 'complete', reason: 'verified_complete', intent });
  }
});

test('restart at every known pending stage remains pending without replay advice', () => {
  const names = ['verification', 'compatibility', 'switch', 'settlement'];
  for (const [i, stage] of names.entries()) {
    const input = fixture('stopped');
    for (const name of names.slice(i)) input.observation.stages[name] = 'pending';
    if (i < 3) input.observation.selection = { state: 'previous', revision: 'selection-1' };
    assert.deepEqual(classifyUpdateRecovery(input), { state: 'pending', reason: `${stage}_pending`, intent: 'stopped' });
  }
});

test('unknown or failed outcomes never complete even after matching selected bytes', () => {
  for (const stage of ['verification', 'compatibility', 'switch', 'settlement']) {
    for (const outcome of ['unknown', 'failed', undefined, 'success']) {
      const input = fixture();
      input.observation.stages[stage] = outcome;
      const answer = classifyUpdateRecovery(input);
      assert.equal(answer.state, 'reconciliation_required', `${stage}: ${outcome}`);
      assert.ok(['stage_unknown', 'stage_failed'].includes(answer.reason));
    }
  }
});

test('restart before an uncertain switch reconciles even when previous selection remains', () => {
  const input = fixture();
  input.observation.stages.switch = 'unknown';
  input.observation.stages.settlement = 'pending';
  input.observation.selection = { state: 'previous', revision: 'selection-1' };
  assert.equal(classifyUpdateRecovery(input).reason, 'stage_unknown');
});

test('later unrelated selection and mismatched attempt candidate instance cannot complete', () => {
  for (const key of ['instanceIdentity', 'attemptIdentity', 'candidateIdentity']) {
    for (const value of ['different', '', undefined]) {
      const input = fixture(); input.observation[key] = value;
      assert.equal(classifyUpdateRecovery(input).state, 'reconciliation_required', key);
    }
  }
  for (const [key, value] of [
    ['revision', 'later-selection'], ['revision', ''], ['attemptIdentity', 'later-attempt'],
    ['candidateIdentity', 'release-c'], ['state', 'previous'], ['state', 'unknown'],
  ]) {
    const input = fixture(); input.observation.selection[key] = value;
    assert.equal(classifyUpdateRecovery(input).state, 'reconciliation_required', key);
  }
  const input = fixture(); delete input.observation.committedSelectionRevision;
  assert.equal(classifyUpdateRecovery(input).reason, 'selection_mismatch');
});

test('known pending state requires unchanged pre-update revision and ordered stages', () => {
  const input = fixture();
  input.observation.stages.switch = 'pending';
  assert.equal(classifyUpdateRecovery(input).reason, 'stage_order_invalid');
  input.observation.stages.settlement = 'pending';
  assert.equal(classifyUpdateRecovery(input).reason, 'selection_mismatch');
  input.observation.selection = { state: 'previous', revision: 'unrelated' };
  assert.equal(classifyUpdateRecovery(input).reason, 'selection_mismatch');
  input.observation.selection.revision = 'selection-1';
  assert.equal(classifyUpdateRecovery(input).reason, 'switch_pending');
});

test('a switch not yet confirmed must still observe the previous selection, not the candidate', () => {
  // The candidate is selected under the pre-update revision. Only the state
  // shows the switch may have happened, so this must not read as "pending".
  const input = fixture();
  input.observation.stages.switch = 'pending';
  input.observation.stages.settlement = 'pending';
  input.observation.selection = {
    state: 'candidate', revision: input.attempt.previousSelectionRevision,
    attemptIdentity: input.attempt.attemptIdentity, candidateIdentity: input.attempt.candidateIdentity,
  };
  assert.deepEqual(classifyUpdateRecovery(input), { state: 'reconciliation_required', reason: 'selection_mismatch', intent: 'running' });
});

test('changed Stop or unknown intent reconciles without supplying Start authority', () => {
  const input = fixture(); input.observation.intent = 'stopped';
  assert.deepEqual(classifyUpdateRecovery(input), { state: 'reconciliation_required', reason: 'intent_changed', intent: 'stopped' });
  for (const intent of [undefined, 'unknown', 'start', 'https://private.invalid/token']) {
    input.observation.intent = intent;
    assert.deepEqual(classifyUpdateRecovery(input), { state: 'reconciliation_required', reason: 'intent_unknown', intent: 'unknown' });
  }
});

test('incompatible rollback only reconciles and never restores older data', () => {
  const input = fixture('stopped');
  input.attempt.candidateIdentity = input.observation.candidateIdentity = input.observation.selection.candidateIdentity = 'older-release';
  input.observation.stages.compatibility = 'failed';
  assert.deepEqual(classifyUpdateRecovery(input), { state: 'reconciliation_required', reason: 'stage_failed', intent: 'stopped' });
});

test('results contain only fixed enums, no payloads or mutation instructions', () => {
  const privateText = 'https://private.invalid/token?credential=secret /private/data ENV=value';
  const input = fixture('stopped');
  for (const key of ['instanceIdentity', 'attemptIdentity', 'candidateIdentity']) input.attempt[key] = input.observation[key] = privateText;
  input.observation.selection.attemptIdentity = input.observation.selection.candidateIdentity = privateText;
  input.observation.error = privateText;
  const before = structuredClone(input);
  const answer = classifyUpdateRecovery(input);
  assert.deepEqual(answer, { state: 'complete', reason: 'verified_complete', intent: 'stopped' });
  assert.deepEqual(Object.keys(answer).sort(), ['intent', 'reason', 'state']);
  assert.ok(Object.isFrozen(answer));
  assert.deepEqual(input, before);
  assert.ok(!JSON.stringify(answer).includes(privateText));
});

test('missing normalized facts reconcile', () => {
  for (const input of [undefined, null, false, {}, { attempt: {} }, { observation: {} }]) {
    assert.deepEqual(classifyUpdateRecovery(input), { state: 'reconciliation_required', reason: 'identity_unknown', intent: 'unknown' });
  }
});

test('unknown selection and missing previous revision have explicit uncertainty reasons', () => {
  for (const selection of [undefined, null, {}, { state: 'unknown', revision: 'selection-2' }, { state: 'candidate', revision: '' }]) {
    const input = fixture(); input.observation.selection = selection;
    assert.deepEqual(classifyUpdateRecovery(input), { state: 'reconciliation_required', reason: 'selection_unknown', intent: 'running' });
  }
  for (const revision of [undefined, null, '', 42]) {
    const input = fixture(); input.attempt.previousSelectionRevision = revision;
    assert.deepEqual(classifyUpdateRecovery(input), { state: 'reconciliation_required', reason: 'identity_unknown', intent: 'running' });
  }
  for (const key of ['instanceIdentity', 'attemptIdentity', 'candidateIdentity']) {
    for (const value of [undefined, null, '', 42]) {
      const input = fixture(); input.attempt[key] = input.observation[key] = value;
      // Matching absence on both sides is not a known identity. Also remove
      // any matching selection proof so it cannot mask a missing tuple guard.
      if (key !== 'instanceIdentity') input.observation.selection[key] = value;
      assert.deepEqual(classifyUpdateRecovery(input), { state: 'reconciliation_required', reason: 'identity_unknown', intent: 'running' });
    }
  }
});

import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { classifyUpdateRecovery } from '../src/update-recovery.mjs';

// Explicit normalized policy facts, not simulated provider output or receipts.
function fixture() {
  const tuple = { instanceIdentity: 'instance-a', attemptIdentity: 'attempt-a', candidateIdentity: 'release-b' };
  return {
    attempt: { ...tuple, previousSelectionRevision: 'selection-1', intent: 'running' },
    observation: {
      ...tuple, intent: 'running',
      stages: { verification: 'confirmed', compatibility: 'confirmed', switch: 'confirmed', settlement: 'confirmed' },
      committedSelectionRevision: 'selection-2',
      selection: { state: 'candidate', revision: 'selection-2', attemptIdentity: tuple.attemptIdentity, candidateIdentity: tuple.candidateIdentity },
    },
  };
}

// A known pending switch that still observes the exact pre-update selection.
function beforeSwitch(input) {
  input.observation.stages.switch = input.observation.stages.settlement = 'pending';
  input.observation.selection = { state: 'previous', revision: input.attempt.previousSelectionRevision };
}

const complete = (intent = 'running') => ({ state: 'complete', reason: 'verified_complete', intent });
const switchPending = { state: 'pending', reason: 'switch_pending', intent: 'running' };

// Every mutant cuts exactly one place: `remove` drops the nth refusal of a
// guard (the condition is still evaluated, its refusal is gone); `clause`
// replaces one clause of a selection_mismatch condition with `false`. The
// committed-selection identity clause is the one equivalent mutant (below).
const mutants = [
  { name: 'identity_unknown guard', remove: ['identity_unknown', 0], reason: 'identity_unknown',
    edit: f => { delete f.attempt.previousSelectionRevision; }, mutant: complete() },
  { name: 'identity_mismatch guard', remove: ['identity_mismatch', 0], reason: 'identity_mismatch',
    edit: f => { f.observation.attemptIdentity = 'attempt-other'; }, mutant: complete() },
  { name: 'intent_unknown guard', remove: ['intent_unknown', 0], reason: 'intent_unknown',
    // Equal unknown intents on both sides also slip past intent_changed.
    edit: f => { f.attempt.intent = f.observation.intent = 'unknown'; }, mutant: complete('unknown') },
  { name: 'intent_changed guard', remove: ['intent_changed', 0], reason: 'intent_changed',
    edit: f => { f.observation.intent = 'stopped'; }, mutant: complete('stopped') },
  { name: 'stage_unknown guard for an outcome outside the known set', remove: ['stage_unknown', 0], reason: 'stage_unknown',
    edit: f => { f.observation.stages.settlement = 'success'; }, mutant: complete() },
  { name: 'stage_unknown guard for an unknown outcome', remove: ['stage_unknown', 1], reason: 'stage_unknown',
    edit: f => { f.observation.stages.settlement = 'unknown'; }, mutant: complete() },
  { name: 'stage_failed guard', remove: ['stage_failed', 0], reason: 'stage_failed',
    edit: f => { f.observation.stages.settlement = 'failed'; }, mutant: complete() },
  { name: 'stage_order_invalid guard', remove: ['stage_order_invalid', 0], reason: 'stage_order_invalid',
    edit: f => { f.observation.stages.verification = 'pending'; },
    mutant: { state: 'pending', reason: 'verification_pending', intent: 'running' } },
  { name: 'selection_unknown guard', remove: ['selection_unknown', 0], reason: 'selection_unknown',
    // Every selection the later checks accept carries a known revision, so
    // without this guard the unknown revision falls through to a mismatch.
    edit: f => { beforeSwitch(f); delete f.observation.selection.revision; },
    mutant: { state: 'reconciliation_required', reason: 'selection_mismatch', intent: 'running' } },
  { name: 'selection_mismatch guard for a confirmed switch', remove: ['selection_mismatch', 0], reason: 'selection_mismatch',
    edit: f => { f.observation.selection.state = 'previous'; }, mutant: complete() },
  { name: 'selection_mismatch guard before a confirmed switch', remove: ['selection_mismatch', 1], reason: 'selection_mismatch',
    edit: f => { beforeSwitch(f); f.observation.selection.state = 'candidate'; }, mutant: switchPending },
  { name: 'confirmed switch clause: candidate state', clause: "selection.state !== 'candidate'", reason: 'selection_mismatch',
    edit: f => { f.observation.selection.state = 'previous'; }, mutant: complete() },
  { name: 'confirmed switch clause: revision equality', clause: 'selection.revision !== observation.committedSelectionRevision',
    reason: 'selection_mismatch', edit: f => { f.observation.selection.revision = 'selection-3'; }, mutant: complete() },
  { name: 'confirmed switch clause: attempt identity', clause: 'selection.attemptIdentity !== attempt.attemptIdentity',
    reason: 'selection_mismatch', edit: f => { f.observation.selection.attemptIdentity = 'attempt-other'; }, mutant: complete() },
  { name: 'confirmed switch clause: candidate identity', clause: 'selection.candidateIdentity !== attempt.candidateIdentity',
    reason: 'selection_mismatch', edit: f => { f.observation.selection.candidateIdentity = 'release-other'; }, mutant: complete() },
  { name: 'unconfirmed switch clause: previous state', clause: "selection.state !== 'previous'", reason: 'selection_mismatch',
    edit: f => { beforeSwitch(f); f.observation.selection.state = 'candidate'; }, mutant: switchPending },
  { name: 'unconfirmed switch clause: previous revision', clause: 'selection.revision !== attempt.previousSelectionRevision',
    reason: 'selection_mismatch', edit: f => { beforeSwitch(f); f.observation.selection.revision = 'selection-3'; }, mutant: switchPending },
];

function occurrences(source, text) {
  const found = [];
  for (let at = source.indexOf(text); at >= 0; at = source.indexOf(text, at + 1)) found.push(at);
  return found;
}

function cut(source, { remove, clause }) {
  if (remove) {
    const [reason, nth] = remove;
    const refusal = `return reconcile('${reason}');`;
    const at = occurrences(source, refusal)[nth];
    assert.ok(at !== undefined, `${reason} occurrence ${nth}`);
    return source.slice(0, at) + ';' + source.slice(at + refusal.length);
  }
  const found = occurrences(source, clause);
  assert.equal(found.length, 1, clause);
  return source.slice(0, found[0]) + 'false' + source.slice(found[0] + clause.length);
}

test('the sweep covers every reconciliation refusal in the module', async () => {
  const source = await readFile(new URL('../src/update-recovery.mjs', import.meta.url), 'utf8');
  const refusals = source.match(/reconcile\('[a-z_]+'\)/g).map(call => call.slice("reconcile('".length, -2));
  const removed = mutants.filter(m => m.remove).map(m => m.remove[0]);
  assert.deepEqual(removed.toSorted(), refusals.toSorted());
  for (const reason of new Set(refusals)) {
    const nths = mutants.filter(m => m.remove?.[0] === reason).map(m => m.remove[1]);
    assert.deepEqual(nths, [...nths.keys()], reason);
  }
});

for (const spec of mutants) test(`removing the ${spec.name} is caught`, async () => {
  const source = await readFile(new URL('../src/update-recovery.mjs', import.meta.url), 'utf8');
  const changed = cut(source, spec);
  assert.notEqual(changed, source, spec.name);
  const mutant = await import(`data:text/javascript;base64,${Buffer.from(changed).toString('base64')}`);

  const input = fixture(); spec.edit(input);
  const refused = { state: 'reconciliation_required', reason: spec.reason, intent: input.observation.intent };
  assert.deepEqual(classifyUpdateRecovery(structuredClone(input)), refused);
  const answer = mutant.classifyUpdateRecovery(structuredClone(input));
  assert.notDeepEqual(answer, refused);
  assert.deepEqual(answer, spec.mutant);
});

test('removing the confirmed switch committed-selection identity clause is an equivalent mutant', async () => {
  const source = await readFile(new URL('../src/update-recovery.mjs', import.meta.url), 'utf8');
  const changed = cut(source, { clause: '!identity(observation.committedSelectionRevision)' });
  assert.notEqual(changed, source);
  const mutant = await import(`data:text/javascript;base64,${Buffer.from(changed).toString('base64')}`);
  // Redundant: selection_unknown proves identity(selection.revision), so a strict
  // match with a non-identity committed revision already fails the next clause.
  for (const committed of [undefined, null, '', 42]) {
    const input = fixture();
    input.observation.committedSelectionRevision = committed;
    const refused = { state: 'reconciliation_required', reason: 'selection_mismatch', intent: 'running' };
    assert.deepEqual(classifyUpdateRecovery(structuredClone(input)), refused);
    assert.deepEqual(mutant.classifyUpdateRecovery(structuredClone(input)), refused, String(committed));
  }
});

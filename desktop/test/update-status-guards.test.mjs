import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { projectUpdateStatus } from '../src/update-status.mjs';

// Normalized policy facts, as in update-status.test.mjs: every proof is
// present and bound, so the unmutated module shows completion.
function fixture(phase = 'running', outcome = 'confirmed') {
  const binding = { instanceIdentity: 'instance-a', attemptIdentity: 'attempt-a', revision: 'observation-1' };
  return {
    ...binding,
    phase, intent: 'running', currentVersion: '1.2.3',
    target: { identity: 'release-a', version: '1.2.3' },
    observation: {
      ...binding, phase,
      candidateIdentity: 'release-a', version: '1.2.3', outcome,
      verifiedIdentity: 'release-a', compatibleIdentity: 'release-a',
      selectedIdentity: 'release-a', runningIdentity: 'release-a',
    },
  };
}

// Removes the whole `if (...) return unknown('<reason>');` statement.
const guard = reason => source => {
  const refusal = `return unknown('${reason}');`;
  const at = source.indexOf(refusal);
  assert.ok(at >= 0, `${reason}: guard not found`);
  assert.equal(source.indexOf(refusal, at + 1), -1, `${reason}: guard not unique`);
  const start = source.lastIndexOf('\n', at) + 1;
  const end = source.indexOf('\n', at);
  assert.match(source.slice(start, end), /^\s*if \(.*\) return unknown\('[a-z_]+'\);$/u, reason);
  return source.slice(0, start) + source.slice(end + 1);
};

// Removes one clause of a compound guard; the rest of the guard still runs.
const clause = text => source => {
  const at = source.indexOf(text);
  assert.ok(at >= 0, `clause not found: ${text}`);
  assert.equal(source.indexOf(text, at + 1), -1, `clause not unique: ${text}`);
  return source.slice(0, at) + source.slice(at + text.length);
};

const stale = (key, value) => input => { input.observation[key] = value; };

// Each case names an input the unmutated module refuses with `reason`, and the
// state the mutant shows instead once only that guard or clause is gone.
const cases = [
  { reason: 'observation_mismatch', name: 'whole binding guard, stale revision', cut: guard('observation_mismatch'), edit: stale('revision', 'observation-0'), state: 'complete' },
  { reason: 'observation_mismatch', name: 'whole binding guard, stale phase', cut: guard('observation_mismatch'), edit: stale('phase', 'selection'), state: 'complete' },
  { reason: 'observation_mismatch', name: 'binding clause, other instance', cut: clause("!binding.every(key => facts[key] === observed[key]) || "), edit: stale('instanceIdentity', 'instance-b'), state: 'complete' },
  { reason: 'observation_mismatch', name: 'binding clause, other attempt', cut: clause("!binding.every(key => facts[key] === observed[key]) || "), edit: stale('attemptIdentity', 'attempt-b'), state: 'complete' },
  { reason: 'observation_mismatch', name: 'binding clause, stale revision', cut: clause("!binding.every(key => facts[key] === observed[key]) || "), edit: stale('revision', 'observation-0'), state: 'complete' },
  { reason: 'observation_mismatch', name: 'phase clause, earlier phase', cut: clause(' || phase !== observed.phase'), edit: stale('phase', 'download'), state: 'complete' },
  { reason: 'candidate_mismatch', name: 'other candidate', cut: guard('candidate_mismatch'), edit: stale('candidateIdentity', 'older-release'), state: 'complete' },
  { reason: 'version_mismatch', name: 'other observed version', cut: guard('version_mismatch'), edit: stale('version', '1.2.2'), state: 'complete' },
  { reason: 'verification_unconfirmed', name: 'staged without verification', phase: 'stage', cut: guard('verification_unconfirmed'), edit: stale('verifiedIdentity', 'older-release'), state: 'staged' },
  { reason: 'compatibility_unconfirmed', name: 'selecting without compatibility', phase: 'selection', outcome: 'pending', cut: guard('compatibility_unconfirmed'), edit: stale('compatibleIdentity', 'older-release'), state: 'selecting' },
  { reason: 'selection_unconfirmed', name: 'selected without selection', phase: 'selection', cut: guard('selection_unconfirmed'), edit: stale('selectedIdentity', 'older-release'), state: 'selected' },
  { reason: 'running_unconfirmed', name: 'whole running guard, other running release', cut: guard('running_unconfirmed'), edit: stale('runningIdentity', 'older-release'), state: 'complete' },
  { reason: 'running_unconfirmed', name: 'running identity clause, other running release', cut: clause('observed.runningIdentity !== target.identity || '), edit: stale('runningIdentity', 'older-release'), state: 'complete' },
  { reason: 'running_unconfirmed', name: 'version clause, old current version', cut: clause(' || currentVersion !== targetVersion'), edit: input => { input.currentVersion = '1.2.2'; }, state: 'complete' },
];

test('every binding and proof guard has a case that fails when it is removed', async t => {
  const source = await readFile(new URL('../src/update-status.mjs', import.meta.url), 'utf8');
  const covered = new Set();
  for (const { reason, name, phase, outcome, cut, edit, state } of cases) {
    const label = `${reason}: ${name}`;
    await t.test(label, async () => {
      const input = () => { const facts = fixture(phase, outcome); edit(facts); return facts; };
      // The named input is refused with this reason by the real module.
      const refused = projectUpdateStatus(input());
      assert.deepEqual({ state: refused.state, reason: refused.reason }, { state: 'unknown', reason }, label);
      const changed = cut(source);
      assert.notEqual(changed, source, label);
      const mutant = await import(`data:text/javascript;base64,${Buffer.from(changed).toString('base64')}`);
      const shown = mutant.projectUpdateStatus(input());
      assert.notEqual(shown.reason, reason, label);
      assert.equal(shown.state, state, label);
      covered.add(reason);
    });
  }
  assert.deepEqual([...covered].sort(), [
    'candidate_mismatch', 'compatibility_unconfirmed', 'observation_mismatch', 'running_unconfirmed',
    'selection_unconfirmed', 'verification_unconfirmed', 'version_mismatch',
  ]);
});

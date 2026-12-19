import { readFileSync } from 'node:fs';
import test from 'node:test';
import assert from 'node:assert/strict';
import { classifyUpdateRecovery } from '../../src/update-recovery.mjs';
import { projectUpdateStatus } from '../../src/update-status.mjs';

// Test-only bridge, not a production receipt parser or an authoritative
// collector. Go supplies sanitized observations from a real disposable journal;
// authority is separately injected normalized policy data, not service evidence.
const rows = JSON.parse(readFileSync(0, 'utf8'));
for (const row of rows) {
  test(row.name, () => {
    const { journal, authority: a, expected } = row;
    const before = structuredClone(row);
    const receipt = journal.receipt;
    let known = journal.inspect === 'confirmed' && !journal.pending && receipt &&
      JSON.stringify(receipt) === JSON.stringify(journal.checkpoint);
    // Compiling negative control: deliberately promote unknown journal evidence.
    if (process.env.HATAORI_PRESENTATION_NEGATIVE_CONTROL === '1') known = true;
    const attempt = {
      instanceIdentity: journal.binding.instance_id,
      attemptIdentity: journal.binding.attempt_id,
      candidateIdentity: journal.binding.candidate_manifest,
      intent: a.recordedIntent,
      previousSelectionRevision: a.previousSelectionRevision,
    };
    const stages = { ...a.stages };
    if (!known) stages.settlement = 'unknown';
    else if (receipt?.stage === 'failed') stages.settlement = 'failed';
    else if (receipt?.stage !== 'reconciled') {
      stages.settlement = 'pending';
      if (receipt?.stage === 'prepared') stages.switch = 'pending';
    }
    if (a.observationRevision !== a.currentObservationRevision) stages.settlement = 'unknown';
    // Recovery's settlement contract requires an independently observed desired
    // postcondition. The receipt's stage cannot supply running or Stop proof.
    if (stages.settlement === 'confirmed' &&
        !(a.intent === 'stopped' && a.stopConfirmed === true) &&
        !(a.intent === 'running' && a.runningIdentity === a.candidateIdentity &&
          a.currentVersion === a.candidateVersion)) stages.settlement = 'unknown';
    const recovery = classifyUpdateRecovery({
      attempt,
      observation: {
        instanceIdentity: a.instanceIdentity, attemptIdentity: a.attemptIdentity,
        candidateIdentity: a.candidateIdentity, intent: a.intent, stages,
        selection: a.selection, committedSelectionRevision: a.committedSelectionRevision,
      },
    });
    const proof = stage => stages[stage] === 'confirmed' ? a.candidateIdentity : undefined;
    const status = projectUpdateStatus({
      instanceIdentity: attempt.instanceIdentity, attemptIdentity: attempt.attemptIdentity,
      revision: a.currentObservationRevision, phase: 'running', intent: a.intent,
      currentVersion: a.currentVersion,
      target: { identity: attempt.candidateIdentity, version: a.candidateVersion },
      observation: {
        instanceIdentity: a.instanceIdentity, attemptIdentity: a.attemptIdentity,
        candidateIdentity: a.candidateIdentity, revision: a.observationRevision,
        version: a.candidateVersion, phase: 'running',
        outcome: recovery.state === 'reconciliation_required' ? 'unknown' : stages.settlement,
        verifiedIdentity: proof('verification'), compatibleIdentity: proof('compatibility'),
        selectedIdentity: proof('switch'), runningIdentity: a.runningIdentity,
      },
    });
    assert.equal(recovery.state, expected.recovery, `${row.name}: recovery state`);
    assert.equal(status.state, expected.status, `${row.name}: status state`);
    assert.equal(recovery.state === 'complete' && recovery.intent === 'running',
      expected.running, `${row.name}: recovery running completion`);
    assert.equal(status.state === 'complete', expected.running, `${row.name}: status running completion`);
    assert.deepEqual(row, before, 'presentation must not mutate journal or authority observations');
  });
}

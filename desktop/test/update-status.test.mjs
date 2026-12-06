import test from 'node:test';
import assert from 'node:assert/strict';
import { projectUpdateStatus } from '../src/update-status.mjs';

// Normalized policy facts, not invented provider output or a live UI fixture.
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

test('every accepted phase has distinct pending and confirmed observations', () => {
  const states = {
    check: ['checking', 'checked'], download: ['downloading', 'downloaded'],
    stage: ['staging', 'staged'], selection: ['selecting', 'selected'],
    running: ['awaiting_running', 'complete'],
  };
  for (const [phase, [pending, confirmed]] of Object.entries(states)) {
    assert.equal(projectUpdateStatus(fixture(phase, 'pending')).state, pending);
    assert.equal(projectUpdateStatus(fixture(phase)).state, confirmed);
  }
});

test('every phase fails closed for failed unknown or missing outcomes', () => {
  for (const phase of ['check', 'download', 'stage', 'selection', 'running']) {
    assert.equal(projectUpdateStatus(fixture(phase, 'failed')).state, 'failed');
    for (const outcome of ['unknown', undefined, 'success', 'https://private.invalid/token']) {
      const input = fixture(phase); input.observation.outcome = outcome;
      assert.equal(projectUpdateStatus(input).state, 'unknown');
    }
  }
});

test('matching current and target version alone cannot show completion', () => {
  for (const field of ['verifiedIdentity', 'compatibleIdentity', 'selectedIdentity', 'runningIdentity']) {
    for (const value of [undefined, '', 'older-release']) {
      const input = fixture(); input.observation[field] = value;
      assert.equal(projectUpdateStatus(input).state, 'unknown', field);
    }
  }
  const input = fixture(); input.currentVersion = '1.2.2';
  assert.equal(projectUpdateStatus(input).reason, 'running_unconfirmed');
});

test('stale mismatched or missing candidate and version facts cannot invent progress', () => {
  for (const phase of ['check', 'download', 'stage', 'selection', 'running']) {
    const input = fixture(phase); input.observation.candidateIdentity = 'older-release';
    assert.equal(projectUpdateStatus(input).reason, 'candidate_mismatch');
    input.observation.candidateIdentity = '';
    assert.equal(projectUpdateStatus(input).reason, 'candidate_unknown');
    input.observation.candidateIdentity = input.target.identity;
    input.observation.version = '1.2.2';
    assert.equal(projectUpdateStatus(input).reason, 'version_mismatch');
  }
  const input = fixture(); delete input.observation; assert.equal(projectUpdateStatus(input).reason, 'observation_unknown');
  const missingCandidate = fixture(); delete missingCandidate.target.identity;
  assert.equal(projectUpdateStatus(missingCandidate).reason, 'candidate_unknown');
});

test('stage and selection require explicit candidate-bound prerequisite observations', () => {
  const input = fixture('stage'); delete input.observation.verifiedIdentity;
  assert.equal(projectUpdateStatus(input).reason, 'verification_unconfirmed');
  input.phase = input.observation.phase = 'selection'; input.observation.verifiedIdentity = input.target.identity;
  delete input.observation.compatibleIdentity;
  assert.equal(projectUpdateStatus(input).reason, 'compatibility_unconfirmed');
  input.observation.compatibleIdentity = input.target.identity; delete input.observation.selectedIdentity;
  assert.equal(projectUpdateStatus(input).reason, 'selection_unconfirmed');
});

test('stopped intent is visible in every phase and never reports running completion', () => {
  for (const phase of ['check', 'download', 'stage', 'selection', 'running']) {
    for (const outcome of ['pending', 'confirmed', 'failed', 'unknown']) {
      const input = fixture(phase, outcome); input.intent = 'stopped';
      const answer = projectUpdateStatus(input);
      assert.equal(answer.intent, 'stopped');
      assert.notEqual(answer.state, 'complete');
      if (phase === 'running' && ['pending', 'confirmed'].includes(outcome)) assert.equal(answer.state, 'stopped');
    }
  }
});

test('bounded output rejects malicious and noncanonical version strings entirely', () => {
  const invalid = [
    'https://private.invalid/token', '/private/folder', 'TOKEN=secret',
    '1.2.3\n', '1.2.3\r', '1.2.3\u001b[31m', '<script>secret</script>',
    '1.2.3-secret', '1.2.3+credential', '01.2.3', '1.2', '1.2.3/secret',
    '1.2.3'.repeat(1000), '123456789.2.3', 123, {}, null, undefined,
  ];
  for (const value of invalid) {
    for (const field of ['current', 'target']) {
      const input = fixture();
      if (field === 'current') input.currentVersion = value; else input.target.version = value;
      const answer = projectUpdateStatus(input);
      assert.equal(answer.state, 'unknown');
      assert.equal(answer.reason, 'version_unknown');
      assert.equal(field === 'current' ? answer.currentVersion : answer.targetVersion, null);
      assert.ok(JSON.stringify(answer).length < 240);
    }
  }
});

test('accepted release labels stay bounded and do not imply verification', () => {
  for (const value of ['0.0.0', 'v1.2.3', '99999999.99999999.99999999', 'v99999999.99999999.99999999']) {
    const input = fixture('check'); input.currentVersion = input.target.version = input.observation.version = value;
    const answer = projectUpdateStatus(input);
    assert.equal(answer.currentVersion, value); assert.equal(answer.targetVersion, value);
    assert.equal(answer.state, 'checked');
  }
});

test('provider errors credentials paths links environment dumps and progress are not read or echoed', () => {
  const privateText = 'https://private.invalid/token /private/folder TOKEN=secret';
  const input = fixture('download', 'failed');
  Object.defineProperty(input, 'error', { get() { throw new Error('raw error must not be inspected'); } });
  input.observation.error = privateText;
  input.observation.progress = 99; input.link = privateText; input.environment = privateText;
  input.target.identity = input.observation.candidateIdentity = privateText;
  const answer = projectUpdateStatus(input);
  assert.deepEqual(answer, { state: 'failed', reason: 'update_failed', phase: 'download', intent: 'running', currentVersion: '1.2.3', targetVersion: '1.2.3' });
  assert.ok(!JSON.stringify(answer).includes(privateText));
  assert.ok(Object.isFrozen(answer));
});

test('unknown phase intent and absent normalized facts produce fixed output without mutation', () => {
  for (const input of [undefined, null, false, {}, { phase: 'https://private.invalid/token' }]) {
    assert.equal(projectUpdateStatus(input).state, 'unknown');
    assert.equal(projectUpdateStatus(input).phase, 'unknown');
  }
  const input = fixture(); input.intent = 'TOKEN=secret';
  const before = structuredClone(input);
  const answer = projectUpdateStatus(input);
  assert.equal(answer.reason, 'intent_unknown'); assert.equal(answer.intent, 'unknown');
  assert.deepEqual(input, before);
});

test('same-release stale observations from another instance attempt revision or phase cannot show progress', () => {
  for (const phase of ['check', 'download', 'stage', 'selection', 'running']) {
    for (const key of ['instanceIdentity', 'attemptIdentity', 'revision']) {
      const input = fixture(phase); input[key] = 'new-current-value';
      assert.equal(projectUpdateStatus(input).reason, 'observation_mismatch', `${phase}: ${key}`);
      for (const value of [undefined, '', null, 42]) {
        const absent = fixture(phase); absent[key] = absent.observation[key] = value;
        assert.equal(projectUpdateStatus(absent).reason, 'observation_unknown', `${phase}: ${key}`);
      }
    }
    const wrongPhase = fixture(phase); wrongPhase.observation.phase = phase === 'running' ? 'download' : 'running';
    assert.equal(projectUpdateStatus(wrongPhase).reason, 'observation_mismatch');
  }
});

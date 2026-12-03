import assert from 'node:assert/strict';
import { test } from 'node:test';
import { refusalMessage, plainReason } from '../src/refusal.mjs';

const folder = '/Users/someone/Library/Application Support/hataori/instances/default';

test('every refusal names the instance folder, says why in plain words and how to start fresh', () => {
  const failures = [
    Object.assign(new Error('Command failed'), { stderr: 'Desktop operation refused: desktop: unrelated existing root was preserved\n' }),
    Object.assign(new Error('Command failed'), { stderr: 'Desktop operation refused: sql: no rows in result set\n' }),
    new Error('Daemon readiness not established'),
    new Error('Incompatible desktop manifest'),
    Object.assign(new Error('Command failed'), { killed: true, signal: 'SIGTERM' }),
    new Error('anything else'),
    undefined,
  ];
  const seen = new Set();
  for (const failure of failures) {
    const { message, detail } = refusalMessage(folder, failure);
    assert.match(message, /could not open/u);
    assert.ok(detail.includes(`Folder: ${folder}`), 'names the directory');
    assert.match(detail, /Why: \S/u);
    assert.match(detail, /move that folder somewhere else/u);
    assert.match(detail, /Nothing was deleted/u);
    assert.doesNotMatch(detail, /unavailable or incompatible/u);
    seen.add(plainReason(failure));
  }
  assert.ok(seen.size >= 5, 'reasons differ by what was found');
});

test('raw error text, command lines and other paths are never shown', () => {
  const error = Object.assign(new Error('Command failed: /Applications/hataori.app/Contents/Resources/hataori desktop prepare --root /private/x'), {
    stderr: 'Desktop operation refused: desktop: unrelated existing root was preserved /private/other',
  });
  const { detail } = refusalMessage(folder, error);
  assert.doesNotMatch(detail, /Applications|private\/x|private\/other|Command failed/u);
});

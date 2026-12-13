import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { refusalMessage, plainReason, actionMessage } from '../src/refusal.mjs';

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

test('only reasons about the folder advise moving it; a busy folder is matched by what it printed, not its path', () => {
  const busy = Object.assign(new Error('Command failed: hataori desktop prepare --root /Users/busy/instances/default'), {
    stderr: 'Desktop operation refused: instance: another hataori holds the lock\n',
  });
  assert.match(refusalMessage(folder, busy).detail, /already using it/u);
  assert.doesNotMatch(refusalMessage(folder, busy).detail, /move that folder/u);
  const path = Object.assign(new Error('Command failed: --root /Users/busy/x'), { stderr: 'Desktop operation refused: something new\n' });
  assert.doesNotMatch(refusalMessage(folder, path).detail, /already using it/u);
  const content = Object.assign(new Error('Command failed'), { stderr: 'Desktop operation refused: desktop: unrelated existing root was preserved' });
  assert.match(refusalMessage(folder, content).detail, /move that folder somewhere else/u);
  for (const stderr of ['native HTTP: another listener holds the instance lease', 'desktop: launcher already owns this instance']) {
    assert.match(refusalMessage(folder, Object.assign(new Error('x'), { stderr })).detail, /already using it/u);
  }
});

test('a menu action that fails on an open instance is not a startup refusal and never advises moving the folder', () => {
  const captured = readFileSync(new URL('./testdata/login-info-none.stderr', import.meta.url), 'utf8');
  const failures = [
    Object.assign(new Error('Command failed: hataori desktop login-info --root /private/x'), { stderr: captured }),
    // What login-info printed for the same instance before #1821.
    Object.assign(new Error('Command failed'), { stderr: 'Desktop operation refused: sql: no rows in result set\n' }),
    Object.assign(new Error('Command failed'), { stderr: 'Desktop operation refused: desktop: unrelated existing root was preserved\n' }),
    Object.assign(new Error('Command failed'), { stderr: 'Desktop operation refused: invalid existing configuration\n' }),
    Object.assign(new Error('Command failed'), { stderr: 'Desktop operation refused: instance: another hataori holds the lock\n' }),
    Object.assign(new Error('Command failed'), { killed: true, signal: 'SIGTERM' }),
    new Error('Persistent stop retained'),
    new Error('anything else'),
    undefined,
  ];
  for (const failure of failures) {
    const { message, detail } = actionMessage(failure);
    assert.doesNotMatch(`${message}\n${detail}`, /could not open|move that folder|start fresh|missing or incomplete|Preparing it|folder is ready/u);
    assert.match(detail, /Why: \S/u);
    assert.match(detail, /Nothing was deleted/u);
    assert.doesNotMatch(detail, /private\/x|Command failed/u);
  }
  assert.match(actionMessage(failures[0]).detail, /No login launcher is registered/u);
  assert.match(actionMessage(failures[4]).detail, /already using it/u);
  assert.match(actionMessage(failures[6]).detail, /Use Start daemon/u);
});

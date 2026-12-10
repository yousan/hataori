// Every startup refusal names the instance's folder and says why in plain
// words. Raw error text (it can carry private paths and command lines) is
// never shown: only a fixed sentence chosen from what the failure was.
// `folder` marks reasons about what the folder holds: only those advise
// moving it away. A running service, a stop or a timeout is not fixed that way.
const reasons = [
  [/unrelated existing root|unrecognized root|unrelated registration|ambiguous legacy launcher|not a recognized launcher database|unknown (interrupted )?database|invalid local provenance|ambiguous filename spelling/iu,
    'The folder holds files that hataori did not create or cannot recognize, so it was left unchanged.', true],
  [/existing configuration is invalid|invalid existing configuration|invalid local defaults/iu,
    'Its configuration could not be read, so it was left unchanged.', true],
  [/already locked|holds the lock|holds the instance lease|already owns this instance|busy/iu, 'Another hataori is already using it.', false],
  [/database is missing|no rows in result set/iu,
    'Its registration or database is missing or incomplete, so it was not recreated.', true],
  [/Incompatible desktop manifest|Untrusted bundled executable|checksum mismatch|Invalid private instance binding/iu,
    'This copy of hataori does not match the instance, or its bundled program could not be verified.', false],
  [/Persistent stop retained/iu, 'Its background service is stopped. Use Start daemon in the menu bar.', false],
  [/Daemon version does not match/iu, 'Its background service runs a different hataori version than this app, and the window opens only with the same version.', false],
  [/Daemon launcher not running/iu, 'Its background service was not started: no hataori launcher is running for it.', false],
  [/readiness not established/iu, 'Its background service did not become ready within 30 seconds.', false],
  [/identity changed/iu, 'The instance changed identity while hataori was opening it.', false],
];

// A failed child process carries its command line, and so the folder path, in
// `message`; only what it printed is matched. Our own errors have no stderr.
function describe(error) {
  const text = typeof error?.stderr === 'string' ? error.stderr : typeof error?.message === 'string' ? error.message : '';
  for (const [pattern, reason, folder] of reasons) if (pattern.test(text)) return { reason, folder };
  if (error?.killed || error?.signal) return { reason: 'Preparing it took longer than 30 seconds and was stopped.', folder: false };
  return { reason: 'hataori could not confirm that the folder is ready to use.', folder: false };
}

export const plainReason = error => describe(error).reason;

// The folder is the one the app selected, never a path taken from the error.
export function refusalMessage(folder, error) {
  const found = describe(error);
  return {
    message: 'hataori could not open its private instance.',
    detail: [
      `Folder: ${folder}`,
      `Why: ${found.reason}`,
      'Existing configuration, logins, data and session hosts were retained. Nothing was deleted.',
      ...(found.folder ? ['To start fresh, quit hataori, move that folder somewhere else, and open hataori again.'] : []),
    ].join('\n\n'),
  };
}

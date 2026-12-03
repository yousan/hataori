// Every startup refusal names the instance's folder and says why in plain
// words. Raw error text (it can carry private paths and command lines) is
// never shown: only a fixed sentence chosen from what the failure was.
const reasons = [
  [/unrelated existing root|unrecognized root|unrelated registration|ambiguous legacy launcher|not a recognized launcher database|unknown database provenance|invalid local provenance/iu,
    'The folder holds files that hataori did not create or cannot recognize, so it was left unchanged.'],
  [/existing configuration is invalid|invalid existing configuration|invalid local defaults/iu,
    'Its configuration could not be read, so it was left unchanged.'],
  [/already locked|busy/iu, 'Another hataori is already using it.'],
  [/database is missing|no rows in result set/iu,
    'Its registration or database is missing or incomplete, so it was not recreated.'],
  [/Incompatible desktop manifest|Untrusted bundled executable|checksum mismatch|Invalid private instance binding/iu,
    'This copy of hataori does not match the instance, or its bundled program could not be verified.'],
  [/Persistent stop retained/iu, 'Its background service is stopped. Use Start daemon in the menu bar.'],
  [/readiness not established/iu, 'Its background service did not become ready within 30 seconds.'],
  [/identity changed/iu, 'The instance changed identity while hataori was opening it.'],
];

export function plainReason(error) {
  const text = [error?.message, error?.stderr].filter(value => typeof value === 'string').join('\n');
  for (const [pattern, reason] of reasons) if (pattern.test(text)) return reason;
  if (error?.killed || error?.signal) return 'Preparing it took longer than 30 seconds and was stopped.';
  return 'hataori could not confirm that the folder is ready to use.';
}

// The folder is the one the app selected, never a path taken from the error.
export function refusalMessage(folder, error) {
  return {
    message: 'hataori could not open its private instance.',
    detail: [
      `Folder: ${folder}`,
      `Why: ${plainReason(error)}`,
      'Existing configuration, logins, data and session hosts were retained. Nothing was deleted.',
      'To start fresh, quit hataori, move that folder somewhere else, and open hataori again.',
    ].join('\n\n'),
  };
}

import { spawnSync } from 'node:child_process';
import { detach } from './dmg-detach.mjs';
import { ownedDevice, parsePlist } from './hdiutil-info.mjs';

export const diagnosticTimeout = 5000;
export const diagnosticMaxBuffer = 1024 * 1024;

// Read the existing identity format once. Never print the listing: it also
// contains unrelated images. These bounds apply only to this extra observation.
export function inspectImage(image, { run = spawnSync } = {}) {
  const result = run('/usr/bin/hdiutil', ['info', '-plist'], {
    encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'],
    timeout: diagnosticTimeout, killSignal: 'SIGKILL', maxBuffer: diagnosticMaxBuffer,
  });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`hdiutil info failed (${result.signal ?? result.status})`);
  const device = ownedDevice(parsePlist(result.stdout), image);
  return device === null ? { state: 'absent' } : { state: 'still attached', device };
}

const bounded = value => String(value).slice(0, 256);
const errorFields = error => ({
  error: bounded(error?.message ?? error),
  status: error?.status === undefined ? null : bounded(error.status),
  signal: error?.signal === undefined ? null : bounded(error.signal),
  code: error?.code === undefined ? null : bounded(error.code),
});

// Keep detach's success/failure and retry policy intact. This observation runs
// only after terminal failure, and can never turn that failure into success.
export async function detachWithDiagnostics(mountpoint, {
  image, phase, inspect = inspectImage, report = message => console.error(message),
  ...options
} = {}) {
  try {
    return await detach(mountpoint, { image, ...options });
  } catch (original) {
    // Diagnostic errors, including formatting/reporting failures, must not
    // replace the original exception (or mutate a frozen exception).
    try {
      let observation, timer;
      try {
        observation = await Promise.race([
          Promise.resolve().then(() => inspect(image)),
          new Promise((_, reject) => {
            timer = setTimeout(() => reject(new Error('identity observation timed out')), diagnosticTimeout);
          }),
        ]);
        if (observation?.state === 'still attached' && /^\/dev\/disk\d+$/u.test(observation.device)) {
          observation = { state: 'still attached', device: bounded(observation.device) };
        } else if (observation?.state === 'absent') {
          observation = { state: 'absent' };
        } else {
          throw new Error('unreadable identity observation');
        }
      } catch (error) {
        observation = { state: 'unknown/unreadable', observation_error: bounded(error?.message ?? error) };
      } finally {
        clearTimeout(timer);
      }
      // A reporter may return a promise. Consume its rejection without waiting
      // on it: even a reporter that never settles must not delay the failure.
      Promise.resolve(report(`DMG detach failure: ${JSON.stringify({
        phase: bounded(phase), ...errorFields(original), ...observation,
        holder_evidence: 'not collected; cause unknown',
      })}`)).catch(() => {});
    } catch {
      // Best effort only; the caller still receives the exact original error.
    }
    throw original;
  }
}

import { spawnSync } from 'node:child_process';

export function hdiutil(...args) {
  const result = spawnSync('hdiutil', args, { encoding: 'utf8', stdio: ['inherit', 'pipe', 'pipe'] });
  if (result.stdout) process.stdout.write(result.stdout);
  if (result.stderr) process.stderr.write(result.stderr);
  if (result.error) throw result.error;
  if (result.status !== 0) {
    throw Object.assign(new Error(`hdiutil ${args[0]} failed (${result.signal ?? result.status})`), {
      status: result.status, stdout: result.stdout, stderr: result.stderr,
    });
  }
}

export async function retryHdiutil(args, {
  run = hdiutil,
  sleep = ms => new Promise(resolve => setTimeout(resolve, ms)),
  log = message => console.error(message),
  // A busy detach can finish unmounting before its failed command returns.
  onBusy = async () => false,
  // Called immediately before each attempt after the first, after the wait:
  // the arguments for that attempt, or null when nothing is left to do.
  retryArgs = async () => args,
} = {}) {
  const command = args[0];
  for (let attempt = 1; attempt <= 4; attempt++) {
    const force = command === 'detach' && attempt === 4;
    const current = attempt === 1 ? args : await retryArgs();
    if (current === null) return;
    if (!Array.isArray(current) || current[0] !== command) throw new Error('hdiutil retries must repeat the same command');
    try {
      return run(...(force ? ['detach', '-force', ...current.slice(1)] : current));
    } catch (error) {
      const busy = error.status === 16 || /resource busy/iu.test(`${error.stderr ?? ''}\n${error.stdout ?? ''}`);
      // Hosted convert can return exit 1 with this exact captured diagnostic.
      // Do not generalize exit 1, EAGAIN text, or other commands to busy.
      const convertUnavailable = command === 'convert' && error.status === 1 &&
        error.stderr?.trim() === 'hdiutil: convert failed - Resource temporarily unavailable';
      if (!['create', 'convert', 'detach'].includes(command) || !(busy || convertUnavailable)) throw error;
      if (await onBusy()) return;
      if (attempt === 4) throw error;
      const delay = attempt * 1000;
      const nextForce = command === 'detach' && attempt === 3 ? ' with -force' : '';
      log(`hdiutil ${command}: busy; retry ${attempt + 1}/4${nextForce} in ${delay}ms`);
      await sleep(delay);
    }
  }
}

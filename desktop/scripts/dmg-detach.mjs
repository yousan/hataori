import { execFileSync } from 'node:child_process';
import { stat } from 'node:fs/promises';
import path from 'node:path';

// A mounted HFS+ image has a different filesystem device from the private
// directory containing its mount point. An ordinary directory is not mounted.
export async function isMounted(mountpoint, inspect = stat) {
  try {
    const mounted = await inspect(mountpoint);
    const parent = await inspect(path.dirname(mountpoint));
    return mounted.dev !== parent.dev;
  } catch (error) {
    if (error.code === 'ENOENT') return false;
    throw error;
  }
}

export async function detach(mountpoint, {
  hdiutil = (...args) => execFileSync('/usr/bin/hdiutil', args, { stdio: 'inherit' }),
  mounted = isMounted,
  sleep = ms => new Promise(resolve => setTimeout(resolve, ms)),
} = {}) {
  for (let attempt = 0; attempt < 5; attempt++) {
    try { return hdiutil('detach', mountpoint); } catch {
      // hdiutil can report busy even though the mount disappears immediately
      // afterwards. Recheck state rather than interpreting its error text.
      if (!await mounted(mountpoint)) return;
      await sleep(1000 * (attempt + 1));
    }
  }
  try { hdiutil('detach', '-force', mountpoint); } catch (error) {
    if (await mounted(mountpoint)) throw error;
  }
}

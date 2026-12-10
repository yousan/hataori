import { stat } from 'node:fs/promises';
import path from 'node:path';
import { retryHdiutil } from './hdiutil.mjs';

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
  hdiutil,
  mounted = isMounted,
  sleep,
  log,
} = {}) {
  return retryHdiutil(['detach', mountpoint], {
    run: hdiutil, sleep, log,
    onError: async () => !await mounted(mountpoint),
  });
}

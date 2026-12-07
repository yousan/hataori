import { stat } from 'node:fs/promises';
import { retryHdiutil } from './hdiutil.mjs';

const wholeDisk = /^\/dev\/disk\d+$/u;

// `hdiutil attach` prints one tab-separated line per device: the device, its
// content hint and, for a mounted volume, the mount point. The image is the
// whole disk that holds the volume mounted at mountpoint.
export function attachedDevice(stdout, mountpoint) {
  const devices = stdout.split('\n')
    .map(line => line.split('\t').map(field => field.trim()))
    .filter(fields => fields.length >= 3 && fields[2] === mountpoint)
    .map(([device]) => /^(\/dev\/disk\d+)(?:s\d+)?$/u.exec(device)?.[1]);
  if (devices.length !== 1 || !devices[0]) throw new Error(`hdiutil attach did not report one device mounted at ${mountpoint}`);
  return devices[0];
}

// A disk image's device node exists exactly while the image is attached:
// unmounting its volume leaves it, ejecting the image removes it.
export async function isAttached(device, inspect = stat) {
  try {
    await inspect(device);
    return true;
  } catch (error) {
    if (error.code === 'ENOENT') return false;
    throw error;
  }
}

// Detaching by mount point can unmount the volume and still fail to eject the
// image. A missing mount point therefore proves nothing: only a device that is
// no longer attached counts as detached, and retries eject the device itself.
export async function detach(mountpoint, {
  device,
  hdiutil,
  attached = isAttached,
  sleep,
  log,
} = {}) {
  if (typeof device !== 'string' || !wholeDisk.test(device)) throw new Error('detach needs the attached whole-disk device');
  return retryHdiutil(['detach', mountpoint], {
    retryArgs: ['detach', device],
    run: hdiutil, sleep, log,
    onBusy: async () => !await attached(device),
  });
}

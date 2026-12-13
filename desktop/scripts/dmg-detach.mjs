import path from 'node:path';
import { retryHdiutil } from './hdiutil.mjs';
import { hdiutilInfo, ownedDevice } from './hdiutil-info.mjs';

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

// Right after attaching: the attach output and the image listing must agree on
// the device, so the listing is known to name this image by this exact path
// before detach relies on its absence.
export async function confirmAttached(image, device, { info = hdiutilInfo } = {}) {
  const listed = ownedDevice(await info(), image);
  if (listed !== device) throw new Error(`hdiutil info lists ${image} at ${listed ?? 'no device'}, attach reported ${device}`);
}

// Detaching by mount point can unmount the volume and still fail to eject the
// image, so a missing mount point proves nothing. The image is detached only
// when the image listing no longer has it. That listing is read after every
// failed command, busy or not, including the final -force: the image can finish
// ejecting while a retry runs, and that retry then fails with a different error.
//
// Device names (/dev/diskN) are reused by whatever attaches next, so a retry
// never trusts an earlier name: immediately before each retry and the final
// -force, the listing is read again and the command targets the device that
// the listing ties to this image path. If the image is gone, nothing is run;
// if the listing cannot be read, detach fails. hdiutil has no compare-and-
// detach, so a name freed and reused between that read and the command
// remains possible; the window is one process start.
export async function detach(mountpoint, {
  image,
  hdiutil,
  info = hdiutilInfo,
  sleep,
  log,
} = {}) {
  if (typeof image !== 'string' || !path.isAbsolute(image)) throw new Error('detach needs the absolute path of the attached image');
  const owned = async () => ownedDevice(await info(), image);
  return retryHdiutil(['detach', mountpoint], {
    run: hdiutil, sleep, log,
    onError: async () => await owned() === null,
    retryArgs: async () => {
      const device = await owned();
      return device === null ? null : ['detach', device];
    },
  });
}

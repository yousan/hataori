import { lstat } from 'node:fs/promises';
import { extname, isAbsolute } from 'node:path';

// Folders that the system would launch instead of show, if the path were
// swapped for one of them after the helper's check.
const launchable = new Set(['.app', '.command', '.tool', '.workflow', '.action', '.pkg', '.scpt', '.terminal']);

// directoryOnly looks at the path once more just before it is opened: a plain
// directory, not a link, not a bundle. The helper's check stays the authority.
async function directoryOnly(path, reply, stat) {
  let s;
  try { s = await stat(path, { bigint: true }); } catch { throw new Error('The folder is not available'); }
  const identity = value => typeof value === 'string' && /^(?:0|[1-9][0-9]{0,19})$/u.test(value) && BigInt(value) <= 0xffffffffffffffffn;
  if (!identity(reply.device) || !identity(reply.inode) || BigInt.asUintN(64, s.dev) !== BigInt(reply.device) || BigInt.asUintN(64, s.ino) !== BigInt(reply.inode)) throw new Error('The folder was replaced');
  if (!s.isDirectory() || s.isSymbolicLink() || launchable.has(extname(path).toLowerCase())) throw new Error('The folder is not available');
}

// Opening a task's folder is a main-process action. The renderer names only a
// task number; the helper resolves the folder from its own records for that
// task and checks it is still the directory it recorded. The path is used here
// and never returned, so the renderer gets no path and no filesystem access.
export async function openTaskFolder(thread, resolve, openPath, valid, stat = lstat) {
  if (!Number.isSafeInteger(thread) || thread < 1) throw new Error('Refused folder request');
  const reply = await resolve(thread);
  const path = reply && typeof reply === 'object' ? reply.path : undefined;
  if (typeof path !== 'string' || !isAbsolute(path) || path.includes('\0')) throw new Error('No folder is bound to this task');
  await directoryOnly(path, reply, stat);
  if (typeof valid !== 'function' || !valid()) throw new Error('Desktop frame changed');
  if (await openPath(path)) throw new Error('The folder could not be opened');
  return { opened: true };
}

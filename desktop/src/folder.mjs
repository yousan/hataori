import { lstat } from 'node:fs/promises';
import { extname, isAbsolute } from 'node:path';

// Folders that the system would launch instead of show, if the path were
// swapped for one of them after the helper's check.
const launchable = new Set(['.app', '.command', '.tool', '.workflow', '.action', '.pkg', '.scpt', '.terminal']);

// directoryOnly looks at the path once more just before it is opened: a plain
// directory, not a link, not a bundle. The helper's check stays the authority.
async function directoryOnly(path, stat) {
  let s;
  try { s = await stat(path); } catch { throw new Error('The folder is not available'); }
  if (!s.isDirectory() || s.isSymbolicLink() || launchable.has(extname(path).toLowerCase())) throw new Error('The folder is not available');
}

// Opening a task's folder is a main-process action. The renderer names only a
// task number; the helper resolves the folder from its own records for that
// task and checks it is still the directory it recorded. The path is used here
// and never returned, so the renderer gets no path and no filesystem access.
export async function openTaskFolder(thread, resolve, openPath, stat = lstat) {
  if (!Number.isSafeInteger(thread) || thread < 1) throw new Error('Refused folder request');
  const reply = await resolve(thread);
  const path = reply && typeof reply === 'object' ? reply.path : undefined;
  if (typeof path !== 'string' || !isAbsolute(path) || path.includes('\0')) throw new Error('No folder is bound to this task');
  await directoryOnly(path, stat);
  if (await openPath(path)) throw new Error('The folder could not be opened');
  return { opened: true };
}

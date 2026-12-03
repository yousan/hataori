import { isAbsolute } from 'node:path';

// Opening a task's folder is a main-process action. The renderer names only a
// task number; the helper resolves the folder from its own records for that
// task and checks it is still the directory it recorded. The path is used here
// and never returned, so the renderer gets no path and no filesystem access.
export async function openTaskFolder(thread, resolve, openPath) {
  if (!Number.isSafeInteger(thread) || thread < 1) throw new Error('Refused folder request');
  const reply = await resolve(thread);
  const path = reply && typeof reply === 'object' ? reply.path : undefined;
  if (typeof path !== 'string' || !isAbsolute(path) || path.includes('\0')) throw new Error('No folder is bound to this task');
  if (await openPath(path)) throw new Error('The folder could not be opened');
  return { opened: true };
}

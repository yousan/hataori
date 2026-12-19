import { senderOK } from './policy.mjs';

export function checkDraftTransition(action, quitting, reloading) {
  // A replacement document may mount before loadURL resolves. Its bounded
  // initial read must work while mutations in either document stay frozen.
  if (quitting && action !== 'save' || reloading && !['save', 'load'].includes(action)) throw new Error('Window transition is saving the draft');
}

export async function quitAfterSaving({ flush, join, check, close, quit, refuse }) {
  try { await flush(); await join(); check(); close(); quit(); return true; }
  catch { refuse(); return false; }
}

export async function reloadAfterSaving({ flush, join, check, reload, refuse }) {
  try { await flush(); await join(); check(); await reload(); }
  catch (error) { refuse(); throw error; }
}

export function protectDraftWindow(window, approved, flushing) {
  window.on('close', event => {
    if (approved()) return;
    event.preventDefault();
    if (!flushing()) window.hide();
  });
}

// A save-only acknowledgement from this exact frame permits window teardown.
// It grants no route, identity, filesystem or execution capability.
// A renderer that is gone holds no unsaved draft, so until the next main-frame
// navigation starts a new document, a flush has nothing to wait for.
export function installQuitIPC(ipc, contents, timeout = 10000) {
  let generation = 0, pending, accepted, gone = false;
  const reject = () => { if (pending) { clearTimeout(pending.timer); pending.reject(new Error('Draft flush unavailable')); pending = undefined; } };
  const changed = () => { generation++; accepted = undefined; reject(); };
  const crashed = () => { changed(); gone = true; };
  const navigated = (_event, _url, inPlace, mainFrame) => { if (mainFrame && !inPlace) { changed(); gone = false; } };
  contents.on('render-process-gone', crashed); contents.on('did-start-navigation', navigated);
  ipc.handle('hataori:desktop:flushed', (event, nonce, ok) => {
    if (!senderOK(event, contents) || !pending || nonce !== pending.nonce || typeof ok !== 'boolean' || pending.generation !== generation || pending.frame !== contents.mainFrame) throw new Error('Refused draft acknowledgement');
    if (!ok) { reject(); return; }
    const saved = pending; pending = undefined; clearTimeout(saved.timer);
    accepted = { generation, frame: saved.frame }; saved.resolve();
  });
  return {
    flush() {
      if (pending || accepted || contents.isDestroyed()) return Promise.reject(new Error('Draft frame unavailable'));
      if (gone) { accepted = { generation, gone }; return Promise.resolve(); }
      if (!senderOK({ sender: contents, senderFrame: contents.mainFrame }, contents)) return Promise.reject(new Error('Draft frame unavailable'));
      return new Promise((resolve, fail) => {
        const nonce = crypto.randomUUID();
        pending = { nonce, frame: contents.mainFrame, generation, resolve, reject: fail, timer: setTimeout(reject, timeout) };
        try { contents.send('hataori:desktop:flush', nonce); } catch { reject(); }
      });
    },
    check() {
      if (accepted?.gone && gone && accepted.generation === generation && !contents.isDestroyed()) return;
      if (!accepted || accepted.generation !== generation || accepted.frame !== contents.mainFrame || contents.isDestroyed() || !senderOK({ sender: contents, senderFrame: accepted.frame }, contents)) throw new Error('Draft frame changed');
    },
    cancel() { accepted = undefined; reject(); if (!contents.isDestroyed()) contents.send('hataori:desktop:quit-cancelled'); },
    dispose() { changed(); ipc.removeHandler('hataori:desktop:flushed'); contents.removeListener('render-process-gone', crashed); contents.removeListener('did-start-navigation', navigated); },
  };
}

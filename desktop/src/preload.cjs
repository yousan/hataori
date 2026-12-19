// This sandboxed preload exposes no ipcRenderer, Node, path, URL, filesystem or
// shell API. All identifiers and channel names stay in the isolated world.
const { contextBridge, ipcRenderer } = require('electron');
const connections = new Map();
let next = 0;
let quitHandler, activeQuit;
ipcRenderer.on('hataori:desktop:flush', async (_event, nonce) => {
  if (typeof nonce !== 'string' || !/^[0-9a-f-]{36}$/u.test(nonce)) return;
  activeQuit = nonce;
  // No registered handler means the page never mounted a draft: nothing to save.
  let ok = false;
  try { if (quitHandler) await quitHandler('flush'); ok = true; } catch { /* keep the renderer and draft */ }
  try { await ipcRenderer.invoke('hataori:desktop:flushed', nonce, ok); } catch { ok = false; }
  if (!ok && activeQuit === nonce) { activeQuit = undefined; quitHandler?.('cancel'); }
});
ipcRenderer.on('hataori:desktop:quit-cancelled', () => { activeQuit = undefined; quitHandler?.('cancel'); });

ipcRenderer.on('hataori:native:event', (_event, id, sequence, data) => {
  const receive = connections.get(id);
  if (!receive) return;
  try { receive(data); }
  finally {
    ipcRenderer.invoke('hataori:native:ack', id, sequence).catch(() => {});
    if (data.type === 'close') connections.delete(id);
  }
});

contextBridge.exposeInMainWorld('hataoriNative', {
  discord(request) {
    if (!request || typeof request !== 'object' || JSON.stringify(request).length > 8192) throw new Error('Refused connection request');
    return ipcRenderer.invoke('hataori:discord:request', request);
  },
  desktop(request) {
    if (!request || typeof request !== 'object' || JSON.stringify(request).length > 65536) throw new Error('Refused desktop request');
    return ipcRenderer.invoke('hataori:desktop:request', request);
  },
  onQuit(handler) {
    if (typeof handler !== 'function' || quitHandler) throw new Error('Refused quit handler');
    quitHandler = handler;
    return () => { if (quitHandler === handler) quitHandler = undefined; };
  },
  connect(path, receive) {
    if (!['/api/attach', '/api/operate'].includes(path) || typeof receive !== 'function' || connections.size >= 16) throw new Error('Refused native operation');
    const id = ++next;
    connections.set(id, receive);
    const opened = ipcRenderer.invoke('hataori:native:open', id, path);
    opened.catch(() => {
      if (connections.delete(id)) receive({ type: 'close', code: 1006, reason: '' });
    });
    return {
      async send(text) {
        if (typeof text !== 'string' || text.length > 65536 || !connections.has(id)) throw new Error('Refused native write');
        await opened;
        return ipcRenderer.invoke('hataori:native:write', id, text);
      },
      close() {
        connections.delete(id);
        opened.then(() => ipcRenderer.invoke('hataori:native:close', id)).catch(() => {});
      },
    };
  },
});

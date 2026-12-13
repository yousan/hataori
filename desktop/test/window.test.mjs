import assert from 'node:assert/strict';
import { test } from 'node:test';
import { EventEmitter } from 'node:events';
import { readFile } from 'node:fs/promises';
import { createWindow } from '../src/window.mjs';
import { origin } from '../src/policy.mjs';

test('window installs private session, CSP-preserving scheme and renderer refusals', async () => {
  let prefs, filter, handler, permission, check, device, newWindow;
  const session = Object.assign(new EventEmitter(), {
    setPermissionRequestHandler: f => { permission = f; },
    setPermissionCheckHandler: f => { check = f; },
    setDevicePermissionHandler: f => { device = f; },
    webRequest: { onBeforeRequest: f => { filter = f; } },
    protocol: { handle: async (_scheme, f) => { handler = f; } },
  });
  const ipc = { handle() {}, removeHandler() {} };
  class Window extends EventEmitter {
    constructor(options) {
      super(); prefs = options.webPreferences;
      this.webContents = Object.assign(new EventEmitter(), {
        mainFrame: { url: origin + '/' },
        setWindowOpenHandler: f => { newWindow = f; },
      });
    }
    async loadURL(url) { assert.equal(url, origin + '/'); }
  }
  const original = new Response('page', { headers: { 'content-security-policy': "default-src 'self'" } });
  const window = await createWindow({ BrowserWindow: Window, ipcMain: ipc, session: { fromPartition(name) {
    assert.ok(name.startsWith('native-') && !name.startsWith('persist:')); return session;
  } } }, { fetch: async () => original, close() {} }, '/fixture/preload.cjs');
  assert.equal(prefs.nodeIntegration, false);
  assert.equal(prefs.contextIsolation, true);
  assert.equal(prefs.sandbox, true);
  assert.equal(prefs.webSecurity, true);
  assert.equal(prefs.webviewTag, false);
  assert.equal(await handler(new Request(origin + '/')), original);
  for (const url of ['https://example.com/', 'file:///fixture', 'http://localhost/api/me', origin + '/api/session']) {
    filter({ url, method: 'GET' }, result => assert.equal(result.cancel, true));
  }
  filter({ url: origin + '/api/me', method: 'GET' }, result => assert.equal(result.cancel, false));
  permission(null, 'notifications', allowed => assert.equal(allowed, false));
  assert.equal(check(), false);
  assert.equal(device(), false);
  assert.deepEqual(newWindow({ url: 'https://example.com' }), { action: 'deny' });
  let refused = 0;
  const event = { preventDefault() { refused++; } };
  window.webContents.emit('will-navigate', event, 'https://example.com/');
  window.webContents.emit('will-frame-navigate', { ...event, url: origin + '/' });
  assert.equal(refused, 1, 'fixed-origin root navigation was refused');
  window.webContents.emit('will-frame-navigate', { ...event, url: 'https://example.com/' });
  window.webContents.emit('will-redirect', event);
  window.webContents.emit('will-attach-webview', event);
  session.emit('will-download', event);
  assert.equal(refused, 5);
});

test('a failed first load releases its IPC handlers and window so the next createWindow succeeds', async () => {
  const handlers = new Map();
  const ipc = {
    handle(name, f) { if (handlers.has(name)) throw new Error(`Attempted to register a second handler for '${name}'`); handlers.set(name, f); },
    removeHandler(name) { handlers.delete(name); },
  };
  const session = () => Object.assign(new EventEmitter(), {
    setPermissionRequestHandler() {}, setPermissionCheckHandler() {}, setDevicePermissionHandler() {},
    webRequest: { onBeforeRequest() {} },
    protocol: { handle: async () => {} },
  });
  const windows = [];
  let loads = 0;
  class Window extends EventEmitter {
    constructor() {
      super(); this.destroyed = false; windows.push(this);
      this.webContents = Object.assign(new EventEmitter(), {
        mainFrame: { url: origin + '/' },
        setWindowOpenHandler() {},
        isDestroyed: () => this.destroyed,
      });
    }
    isDestroyed() { return this.destroyed; }
    // Electron emits 'closed' when a window is destroyed.
    destroy() { if (this.destroyed) return; this.destroyed = true; this.emit('closed'); }
    async loadURL() { if (++loads === 1) throw new Error('scheme fetch failed'); }
  }
  const electron = { BrowserWindow: Window, ipcMain: ipc, session: { fromPartition: session } };
  const transport = { fetch: async () => new Response('page'), close() {} };
  await assert.rejects(createWindow(electron, transport, '/fixture/preload.cjs'), /scheme fetch failed/);
  assert.deepEqual([...handlers.keys()], [], 'the failed attempt left IPC handlers registered');
  assert.equal(windows.length, 1);
  assert.equal(windows[0].destroyed, true, 'the failed attempt left its window behind');
  const window = await createWindow(electron, transport, '/fixture/preload.cjs');
  assert.equal(windows.length, 2);
  assert.equal(window, windows[1]);
  assert.equal(window.destroyed, false);
  const names = [...handlers.keys()];
  assert.ok(names.includes('hataori:desktop:flushed') && names.includes('hataori:desktop:request'));
  window.destroy();
  assert.deepEqual([...handlers.keys()], []);
});

test('the tray app keeps running when a failed first load destroys its only window', async () => {
  // Without a window-all-closed listener Electron quits once the last window
  // closes, so the destroy above would end the app instead of leaving the tray
  // menu's recovery reachable. The listener must exist before whenReady and
  // must not quit.
  const source = await readFile(new URL('../src/main.mjs', import.meta.url), 'utf8');
  const listener = source.indexOf("app.on('window-all-closed', () => {});");
  assert.ok(listener >= 0, 'main.mjs does not keep the app alive when its only window closes');
  assert.ok(listener < source.indexOf('app.whenReady()'), 'the window-all-closed listener is registered after whenReady');
});

import * as electron from 'electron';
import { mkdir, realpath } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { NativeTransport } from './transport.mjs';
import { DiscordConnection } from './discord.mjs';
import { createWindow } from './window.mjs';
import { verifyManifest } from './manifest.mjs';
import { openTaskFolder } from './folder.mjs';
import { refusalMessage } from './refusal.mjs';
import { protectDraftWindow, quitAfterSaving, reloadAfterSaving, checkDraftTransition } from './quit.mjs';
import { command, checkedBinding, checkedRegistration, startLocal, launchLocal, desktopRequest, enableLogin, disableLogin } from './lifecycle.mjs';

const { app, protocol, dialog, shell, Menu, Tray, nativeImage, Notification } = electron;
protocol.registerSchemesAsPrivileged([{ scheme: 'hataori-desktop', privileges: {
  standard: true, secure: true, supportFetchAPI: true, stream: true, corsEnabled: true,
} }]);
app.enableSandbox();
let window, tray, transport, binding, resources, binary, helper, root, discord;
let quitting = false, quitApproved = false, managed = false, busy = false;
let reloading = false, quitAfterReload = false;
const operations = new Set();
async function owned(promise) { operations.add(promise); try { return await promise; } finally { operations.delete(promise); } }
async function joinOwned() {
  let refused = false;
  while (operations.size) { const result = await Promise.allSettled([...operations]); refused ||= result.some(r => r.status === 'rejected'); }
  if (refused) throw new Error('Owned operation refused');
}
const show = () => { window?.show(); window?.focus(); };
const instanceFolder = () => root ?? join(app.getPath('userData'), 'instances', 'default');
const unavailable = error => {
  const { message, detail } = refusalMessage(instanceFolder(), error);
  dialog.showErrorBox('hataori', `${message}\n\n${detail}`);
};
const notify = body => {
  // Fixed main-process messages only; never terminal/event text or login URLs.
  if (Notification.isSupported()) new Notification({ title: 'hataori', body }).show();
};
const desktop = (operation, ...args) => {
  if (quitting) return Promise.reject(new Error('Quit is saving the draft'));
  return owned(command(binary, ['desktop', operation, '--root', root, ...args]));
};
const loginDirectory = async () => {
  const directory = join(app.getPath('home'), 'Library', 'LaunchAgents');
  await mkdir(directory, { recursive: true, mode: 0o700 });
  return realpath(directory);
};
const registration = async () => checkedRegistration(await desktop('login-info'), root, await loginDirectory());
async function registerLogin() {
  if (!managed) throw new Error('External instance is not app managed');
  const consent = await dialog.showMessageBox({ type: 'question', title: 'hataori',
    message: 'Register launch at login for this selected instance?',
    detail: 'This recovers an interrupted setup. Configuration and logins stay intact. Persistent Stop is retained until you explicitly choose Start daemon.',
    buttons: ['Cancel', 'Register login launcher'], defaultId: 0, cancelId: 0 });
  if (consent.response !== 1) throw new Error('Registration cancelled');
  const directory = await loginDirectory();
  const reg = checkedRegistration(await desktop('login-install', '--login-directory', directory), root, directory);
  await owned(enableLogin(reg, process.getuid()));
  return reg;
}

// Stable facade across setup/daemon replacement. Reload drops old streams;
// no uncertain mutation or terminal input crosses a reconnect.
const facade = {
  discord(request, context) {
    if (quitting || reloading || !discord) throw new Error('Connection unavailable during window transition');
    return discord.request(request, context);
  },
  cancelDiscord() { if (discord) void owned(discord.cancel()).catch(() => {}); },
  fetch(request) { if (!transport || (quitting || reloading) && !['GET', 'HEAD'].includes(request.method)) throw new Error('Private instance unavailable'); return transport.fetch(request); },
  socket(path, receive) { if (!transport || quitting || reloading) throw new Error('Private instance unavailable'); return transport.socket(path, receive); },
  async desktop(request, context) {
    checkDraftTransition(request.action, quitting, reloading);
    if (request.action === 'choose-folder') {
      const target = window;
      if (!target || target.isDestroyed() || quitting || reloading) throw new Error('Desktop window unavailable');
      const page = target.webContents.getURL(), frame = target.webContents.mainFrame;
      const picked = await dialog.showOpenDialog(target, { properties: ['openDirectory'] });
      if (picked.canceled || picked.filePaths.length !== 1) return { cancelled: true };
      if (window !== target || target.isDestroyed() || quitting || reloading || target.webContents.mainFrame !== frame || target.webContents.getURL() !== page) throw new Error('Desktop window changed');
      return owned(desktopRequest(binary, root, { action: 'choose', path: picked.filePaths[0] }));
    }
    if (request.action === 'open-folder') {
      const target = window;
      if (!target || target.isDestroyed() || quitting || reloading) throw new Error('Desktop window unavailable');
      return owned(openTaskFolder(request.thread, thread => desktopRequest(binary, root, { action: 'open', thread }), path => shell.openPath(path),
        () => context?.valid?.() === true && window === target && !target.isDestroyed() && !quitting && !reloading));
    }
    return owned(desktopRequest(binary, root, request));
  },
  close() { transport?.close(); },
};
async function display(next, setupMode = false) {
  const checked = checkedBinding(next, app.getVersion());
  const replace = () => {
    transport?.close(); binding = checked; root = binding.Root;
    transport = new NativeTransport(helper, binding, undefined, setupMode);
  };
  if (window) {
    const target = window;
    reloading = true;
    try {
      await reloadAfterSaving({ flush: async () => { await discord?.cancel(); await target.flushDraft(); }, join: joinOwned,
        check: () => { if (window !== target) throw new Error('Window changed'); target.checkDraftFlushed(); },
        reload: async () => { replace(); await target.loadURL('hataori-desktop://instance/'); },
        refuse: () => target.cancelDraftQuit(),
      });
    } finally {
      reloading = false;
      if (quitAfterReload) { quitAfterReload = false; app.quit(); }
    }
  } else {
    replace();
    window = await createWindow(electron, facade, join(dirname(fileURLToPath(import.meta.url)), 'preload.cjs'));
    protectDraftWindow(window, () => quitApproved, () => quitting || reloading);
  }
  show();
}
async function inspect() {
  return checkedBinding(await command(helper, ['--inspect', '--root', root]), app.getVersion());
}
async function waitForDaemon() {
  const end = Date.now() + 30000;
  while (Date.now() < end && !quitting) {
    try {
      const next = await inspect();
      if (binding && next.Instance !== binding.Instance) throw new Error('Installation identity changed');
      return next;
    } catch {
      const state = await desktop('status');
      if (state.intent !== 'running') throw new Error('Persistent stop retained');
      await new Promise(resolve => setTimeout(resolve, 500));
    }
  }
  throw new Error('Daemon readiness not established');
}
async function stage() { return desktop('stage', '--resources', resources); }
async function start() {
  if (!managed) throw new Error('External instance is not app managed');
  const next = await startLocal({ persistStart: () => desktop('start'),
    launch: () => launchLocal(binary, root), ready: waitForDaemon });
  await display(next); notify('Daemon started.');
}
async function stop() {
  if (!managed) throw new Error('External instance is not app managed');
  // Persist first; the launcher then closes only its exact child's pipe.
  await desktop('stop');
  transport?.close(); transport = null; window?.hide();
  notify('Daemon stop requested. Session hosts are retained.');
}
async function update() {
  if (!managed) throw new Error('External instance is not app managed');
  const current = await desktop('status');
  const choice = await dialog.showMessageBox({ type: 'question', title: 'hataori',
    message: `Use the installed app's daemon (${app.getVersion()}) instead of ${current.version}?`,
    detail: 'Only the daemon is replaced. Configuration, session hosts, old binaries and persistent Stop are retained. Incompatible schema or host protocols are refused.',
    buttons: ['Cancel', 'Use installed version'], defaultId: 0, cancelId: 0 });
  if (choice.response !== 1) return;
  const next = await stage();
  await desktop('select', '--version', next.version, '--binary', next.binary);
  if (current.intent === 'running') await display(await waitForDaemon());
  notify('Installed daemon version selected. Persistent Start/Stop was retained.');
}
async function uninstall() {
  if (!managed) throw new Error('External instance is not app managed');
  const choice = await dialog.showMessageBox({ type: 'warning', title: 'hataori',
    message: 'Disable this instance’s login launcher?', detail: 'Only this app’s exact registration is disabled. All instance data, workspaces, logins, detached hosts and referenced binaries remain. You can then remove the app manually.',
    buttons: ['Cancel', 'Disable launcher'], defaultId: 0, cancelId: 0 });
  if (choice.response !== 1) return;
  const reg = await registration(); await stop(); await owned(disableLogin(reg, process.getuid())); app.quit();
}
function action(fn) {
  return async () => {
    if (busy || quitting) return;
    busy = true; menu();
    try { await fn(); } catch (error) { if (error?.message !== 'Registration cancelled') unavailable(error); }
    finally { busy = false; menu(); }
  };
}
function menu() {
  tray?.setContextMenu(Menu.buildFromTemplate([
    { label: 'Show hataori', click: show, enabled: !!window },
    { label: 'Start daemon', enabled: managed && !busy, click: action(start) },
    { label: 'Stop daemon', enabled: managed && !busy, click: action(stop) },
    { label: 'Register login launcher…', enabled: managed && !busy, click: action(registerLogin) },
    { label: 'Use installed app’s daemon version…', enabled: managed && !busy, click: action(update) },
    { label: 'Disable login launcher…', enabled: managed && !busy, click: action(uninstall) },
    { type: 'separator' },
    { label: 'Quit window (keep daemon running)', click: () => app.quit() },
  ]));
}
async function open() {
  root = join(app.getPath('userData'), 'instances', 'default');
  let state = await desktop('prepare', '--resources', resources);
  managed = true; root = await realpath(root);
  discord = new DiscordConnection({ binary, root, own: owned,
    info: () => desktop('discord-info'),
    consent: async account => {
      const choice = await dialog.showMessageBox(window, { type: 'question', title: 'hataori',
        message: `Allow ${account.name} (${account.id}) to manage hataori?`,
        detail: 'This account proved the one-time challenge through Discord. It will be associated with the existing local owner, who retains management access. Existing owner identities are never replaced.',
        buttons: ['Cancel', 'Allow this account'], defaultId: 0, cancelId: 0 });
      return choice.response === 1;
    },
  });
  menu();
  if (state.version !== app.getVersion()) { await update(); state = await desktop('status'); }
    if (state.intent === 'stopped') {
      await dialog.showMessageBox({ title: 'hataori', message: 'Daemon remains stopped. Use Start daemon in the menu bar when ready.', buttons: ['OK'] });
      return;
    }
  // The launcher comes only from this verified app. A persisted selection is
  // data until its private manifest/hash/compatibility check inside launcher.
  if (quitting) return;
  await launchLocal(binary, root);
  await display(await waitForDaemon());
}

// Coordination only shows this window; argv/extra data never select authority.
if (process.argv.includes('--desktop-build-version')) { console.log(app.getVersion()); app.exit(0); }
else if (!app.requestSingleInstanceLock()) app.quit();
else {
  app.on('second-instance', show); app.on('activate', show);
  app.on('before-quit', event => {
    if (quitApproved) return;
    event.preventDefault();
    if (reloading) { quitAfterReload = true; return; }
    if (quitting) return;
    quitting = true;
    facade.cancelDiscord();
    const target = window;
    void quitAfterSaving({
      flush: async () => { if (target) await target.flushDraft(); },
      join: joinOwned,
      check: () => { if (target) { if (window !== target) throw new Error('Window changed'); target.checkDraftFlushed(); } },
      close: () => transport?.close(),
      quit: () => { quitApproved = true; app.quit(); },
      refuse: () => {
        quitting = false; quitApproved = false; target?.cancelDraftQuit();
        dialog.showErrorBox('hataori', 'The latest request could not be saved. The window and draft were kept. Try Quit again after saving finishes.');
        show(); menu();
      },
    });
  });
  app.whenReady().then(async () => {
    if (process.platform !== 'darwin' || !app.isPackaged) throw new Error('A packaged macOS build is required');
    resources = process.resourcesPath; await verifyManifest(resources, app.getVersion());
    binary = join(resources, 'hataori'); helper = join(resources, 'hataori-desktop-transport');
    tray = new Tray(nativeImage.createEmpty()); tray.setTitle('h'); tray.setToolTip('hataori');
    tray.on('click', show); menu(); await open();
  }).catch(error => {
    unavailable(error);
    // A failed bootstrap/readiness must leave explicit Start/update/registration
    // recovery reachable. Persisted Stop is never changed by this error path.
    if (managed && tray) menu(); else app.quit();
  });
}

import { checkedBinding } from './lifecycle.mjs';

const pause = milliseconds => new Promise(resolve => setTimeout(resolve, milliseconds));

// Only a launcher's controller starts or switches the daemon: a stored
// selection alone changes nothing. Every caller that needs a daemon after a
// select therefore starts a launcher first; a second launcher refuses on the
// lease and leaves the running one to switch.
//
// The window binds only to a daemon reporting exactly this app's version. A
// failed wait says why: an answering daemon of another version, no launcher
// at all, or neither (the daemon did not answer in time).
export async function waitForDaemon({ inspect, status, launcherRunning, version, instance, stopping = () => false, now = Date.now, sleep = pause, limit = 30000 }) {
  const end = now() + limit;
  let other = false;
  while (now() < end && !stopping()) {
    let answered;
    try { answered = await inspect(); } catch { answered = undefined; }
    // The reason follows the last check: an old daemon that answered while
    // its launcher switched away says nothing about why its successor did not.
    other = false;
    if (answered !== undefined) {
      let next;
      try { next = checkedBinding(answered, version); } catch {
        if (typeof answered?.Version === 'string' && answered.Version !== `hataori ${version}`) other = true;
      }
      if (next) {
        // An answer from another installation is refused at once, so it is
        // reported as an identity change, not waited out as a timeout.
        if (instance && next.Instance !== instance) throw new Error('Installation identity changed');
        return next;
      }
    }
    const state = await status();
    if (state.intent !== 'running') throw new Error('Persistent stop retained');
    await sleep(500);
  }
  if (other) throw new Error('Daemon version does not match this app');
  let running;
  try { running = (await launcherRunning())?.running; } catch { running = undefined; }
  if (running === false) throw new Error('Daemon launcher not running');
  throw new Error('Daemon readiness not established');
}

// Stage and select this app's daemon. A running intent then needs a launcher
// to switch to it, and a window that binds to the new daemon.
export async function useInstalled({ current, stage, select, launch, bind }) {
  const next = await stage();
  await select(next);
  if (current.intent === 'running') { await launch(); await bind(); }
}

// First launch of an app whose version differs from the selected daemon.
// This window cannot bind to another version, so declining never waits for
// one: it says so and offers the update again. Declining twice leaves the
// selected daemon running for its other surfaces and opens no window.
export async function openSelected({ state, version, ask, explain, stage, select, status, stopped, launch, bind, quitting = () => false }) {
  if (state.version !== version) {
    if (!await ask(state) && !await explain(state)) {
      if (state.intent === 'running' && !quitting()) await launch();
      return 'declined';
    }
    const next = await stage();
    await select(next);
    state = await status();
  }
  if (state.intent === 'stopped') { await stopped(); return 'stopped'; }
  if (quitting()) return 'quitting';
  await launch();
  await bind();
  return 'opened';
}

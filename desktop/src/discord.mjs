import { spawn } from 'node:child_process';
import { guiEnvironment } from './lifecycle.mjs';

// One explicit attempt, owned by one exact renderer frame. Token and pending
// proof live only in this new helper's stdin/memory until native consent.
export class DiscordConnection {
  constructor({ binary, root, info, consent, own = promise => promise, spawnChild = spawn, now = Date.now }) {
    Object.assign(this, { binary, root, info, consent, own, spawnChild, now });
    this.epoch = 0;
  }
  readInfo() {
    this.infoPending ??= Promise.resolve().then(() => this.info()).finally(() => { this.infoPending = undefined; });
    return this.infoPending;
  }
  async request(value, context) {
    if (!context.valid()) throw new Error('Discord frame unavailable');
    if (value.action === 'begin') {
      if (this.attempt || this.beginning || this.closing) throw new Error('Connection attempt already exists');
      const epoch = this.epoch;
      const reserved = {}; this.beginning = reserved;
      try {
        const saved = await this.readInfo();
        if (!context.valid() || epoch !== this.epoch || this.attempt) throw new Error('Discord frame changed');
        if (saved.status === 'saved') return saved;
        const child = this.spawnChild(this.binary, ['desktop', 'discord', '--root', this.root], {
          env: guiEnvironment(), stdio: ['pipe', 'pipe', 'ignore'], shell: false,
        });
        const attempt = { child, frame: context.frame, valid: context.valid, status: 'opening', expires: Infinity, account: null };
        this.attempt = attempt;
        let buffer = '', bytes = 0, wake, fail;
        const ready = new Promise((resolve, reject) => { wake = resolve; fail = reject; });
        ready.catch(() => {});
        const refuse = () => { attempt.status = 'refused'; fail(new Error('Discord verification unavailable')); child.stdin.end(); };
        child.stdout.setEncoding('utf8');
        child.stdout.on('data', chunk => {
          bytes += Buffer.byteLength(chunk); buffer += chunk;
          if (bytes > 16384) { refuse(); return; }
          let end;
          while ((end = buffer.indexOf('\n')) >= 0) {
            const line = buffer.slice(0, end); buffer = buffer.slice(end + 1);
            try {
              const event = JSON.parse(line);
              if (!attempt.valid() || this.attempt !== attempt) throw new Error('Frame changed');
              if (event.event === 'challenge' && attempt.status === 'opening' && /^[0-9a-f]{32}$/u.test(event.nonce) && event.challenge === '!hataori-connect ' + event.nonce && /^[1-9][0-9]{0,19}$/u.test(event.bot) && Number.isSafeInteger(event.expires) && event.expires > this.now() && event.expires <= this.now() + 300000) {
                Object.assign(attempt, { status: 'pending', nonce: event.nonce, challenge: event.challenge, expires: event.expires }); wake();
              } else if (event.event === 'verified' && attempt.status === 'pending' && event.nonce === attempt.nonce && validAccount(event.account) && this.now() < attempt.expires) {
                attempt.account = Object.freeze({ ...event.account }); attempt.status = 'verified';
              } else if (event.event === 'saved' && attempt.status === 'confirming' && event.nonce === attempt.nonce && validAccount(event.account) && event.account.id === attempt.account.id && event.account.name === attempt.account.name) {
                // The outcome is final: end stdin so the helper never waits on us to exit.
                attempt.status = 'saved'; child.stdin.end();
              } else throw new Error('Unexpected connection event');
            } catch { refuse(); }
          }
        });
        child.stdin.on('error', refuse);
        attempt.done = new Promise((resolve, reject) => {
          child.once('error', refuse);
          child.once('close', code => {
            fail(new Error('Discord verification ended'));
            if (buffer || code !== 0 || attempt.status !== 'saved' && attempt.status !== 'cancelled') {
              attempt.status = 'refused'; fail(new Error('Discord verification ended')); reject(new Error('Discord verification unavailable'));
            } else resolve();
          });
        });
        this.own(attempt.done).catch(() => {});
        child.stdin.write(JSON.stringify({ action: 'begin', token: value.token, channel: value.channel }) + '\n');
        try { await ready; } catch { await this.cancel(attempt); throw new Error('Discord verification unavailable'); }
        return this.snapshot(attempt, context);
      } finally { if (this.beginning === reserved) this.beginning = undefined; }
    }
    const attempt = this.attempt;
    if (!attempt) {
      if (value.action === 'cancel') { await this.cancel(); return { status: 'idle' }; }
      if (value.action !== 'status') throw new Error('No verified connection attempt');
      return this.beginning ? { status: 'opening' } : this.readInfo();
    }
    if (attempt.frame !== context.frame || !attempt.valid() || !context.valid()) throw new Error('Discord frame changed');
    if (value.action === 'status') return this.snapshot(attempt, context);
    // An exact owning frame may cancel before its begin reply reaches React,
    // even if the helper already emitted a challenge. This grants nothing.
    if (value.action === 'cancel' && value.nonce === '') { await this.cancel(); return { status: 'idle' }; }
    if (value.nonce !== attempt.nonce) throw new Error('Discord challenge changed');
    if (value.action === 'cancel') { await this.cancel(); return { status: 'idle' }; }
    if (value.action !== 'confirm' || attempt.status !== 'verified' || this.now() >= attempt.expires) throw new Error('Unverified or expired consent');
    // The renderer cannot choose an account or consent response. Native main
    // displays the immutable gateway-proven account to this exact window.
    const account = attempt.account;
    attempt.status = 'consenting';
    let accepted;
    try { accepted = await this.consent(account); } catch { await this.cancel(attempt); throw new Error('Native consent unavailable'); }
    if (this.attempt !== attempt || !context.valid() || !attempt.valid() || this.now() >= attempt.expires || attempt.account !== account || attempt.status !== 'consenting') { await this.cancel(attempt); throw new Error('Consent frame changed or expired'); }
    if (!accepted) { await this.cancel(attempt); return { status: 'idle' }; }
    attempt.status = 'confirming';
    childWrite(attempt, { action: 'confirm', challenge: attempt.nonce, account: account.id });
    await attempt.done;
    return this.snapshot(attempt, context);
  }
  snapshot(attempt, context) {
    if (!context.valid() || attempt.frame !== context.frame || !attempt.valid()) throw new Error('Discord frame changed');
    if (this.now() >= attempt.expires && attempt.status !== 'saved') return { status: 'refused' };
    return { status: attempt.status, nonce: attempt.nonce, challenge: attempt.challenge, expires: attempt.expires, account: attempt.account };
  }
  async cancel(attempt = this.attempt) {
    if (attempt && this.attempt !== attempt) return; // stale cleanup cannot affect a replacement
    this.epoch++;
    this.beginning = undefined;
    if (!attempt) return;
    if (attempt.cancelDone) return attempt.cancelDone;
    const closing = (async () => {
      // Once native consent is accepted, join its known commit outcome first.
      if (!['confirming', 'saved'].includes(attempt.status)) { attempt.status = 'cancelled'; attempt.child.stdin.end(); }
      await attempt.done.catch(() => {});
    })();
    attempt.cancelDone = closing; this.closing = closing;
    try { await closing; }
    finally {
      if (this.attempt === attempt) this.attempt = undefined;
      if (this.closing === closing) this.closing = undefined;
    }
  }
}
function childWrite(attempt, value) { attempt.child.stdin.write(JSON.stringify(value) + '\n'); }
function validAccount(value) { return value && /^[1-9][0-9]{0,19}$/u.test(value.id) && typeof value.name === 'string' && value.name.length > 0 && Buffer.byteLength(value.name) <= 128; }

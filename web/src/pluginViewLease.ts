// An in-memory lease: a hung refresh cannot keep an old owner's data visible.
// Epochs also discard replies delivered after sign-out, revocation or a switch.
export class PluginViewLease<T> {
  private epoch = 0;
  private timer: ReturnType<typeof setTimeout> | undefined;
  private pending = false;
  private controller: AbortController | undefined;

  private readonly changed: (value: T | null, unavailable: boolean) => void;
  constructor(changed: (value: T | null, unavailable: boolean) => void) { this.changed = changed; }

  clear(): void {
    this.epoch++;
    this.pending = false;
    this.controller?.abort();
    this.controller = undefined;
    clearTimeout(this.timer);
    this.timer = undefined;
    this.changed(null, false);
  }

  private expire(): void {
    clearTimeout(this.timer);
    this.timer = setTimeout(() => {
      this.epoch++;
      this.pending = false;
      this.controller?.abort();
      this.timer = undefined;
      this.changed(null, true);
    }, 15_000);
  }

  async load(read: (signal: AbortSignal) => Promise<T>, refused: (error: unknown) => boolean): Promise<void> {
    if (this.pending) return;
    this.pending = true;
    const n = this.epoch;
    const controller = new AbortController();
    this.controller = controller;
    // Refreshes never extend the last successful response's lease.
    if (this.timer === undefined) this.expire();
    try {
      const value = await read(controller.signal);
      if (n !== this.epoch) return;
      this.changed(value, false);
      this.expire();
    } catch (error) {
      if (n !== this.epoch) return;
      clearTimeout(this.timer);
      this.timer = undefined;
      this.changed(null, !refused(error));
    } finally {
      if (n === this.epoch) this.pending = false;
    }
  }
}

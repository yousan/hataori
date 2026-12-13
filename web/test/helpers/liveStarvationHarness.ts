import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import ts from "typescript";

// The override permits read-only comparison with a released source pin. The
// default always exercises this checkout's complete production hook.
const source = process.env.LIVE_STARVATION_SOURCE ?? new URL("../../src/live.ts", import.meta.url);
const code = ts.transpileModule(readFileSync(source, "utf8"), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText;

export async function settleStarvation() {
  for (let i = 0; i < 30; i++) await Promise.resolve();
}

export function deferredStarvation<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<T>((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
}

export function starvationSnapshot(id: number) {
  return [{ id, state: "waiting" }];
}

type Snapshot = ReturnType<typeof starvationSnapshot>;
// Side is a read the page makes apart from the threads.
export type Side = "limits" | "clients";
// SideValue stands for what a side read returns: seq numbers the read.
type SideValue = { seq: number | string }[];
type Timer = { fn: () => void; at: number; interval: number };

// Synthetic API values test hook coordination, not parsing of service output.
// Real attentionOf executes on every detail; only React, API transport, stream
// transport and the clock are substituted. No production closure is extracted.
export function starvationDashboard() {
  let state: any, effect: () => () => void;
  let now = 0, nextTimer = 0, position = 0, nextSnapshot = 10;
  const timers = new Map<number, Timer>();
  const queued: Promise<Snapshot>[] = [];
  let latency = 0;
  let failure: Error | undefined;
  const counts = { starts: 0, completions: 0 };
  const applications: { at: number; threads: any; attention: any }[] = [];
  const sideCalls: Record<Side, number> = { limits: 0, clients: 0 };
  const sideQueued: Record<Side, Promise<SideValue>[]> = { limits: [], clients: [] };
  let sideLatency = 0;
  const sideApplications: { at: number; side: Side; seq: number | string | undefined }[] = [];
  const sideRead = async (side: Side): Promise<SideValue> => {
    const seq = ++sideCalls[side];
    if (sideQueued[side].length) return await sideQueued[side].shift()!;
    const value = [{ seq }];
    if (!sideLatency) return value;
    return await new Promise<SideValue>((resolve) => setTimer(() => resolve(value), sideLatency));
  };
  const setTimer = (fn: () => void, delay: number, interval = 0) => {
    const id = ++nextTimer;
    timers.set(id, { fn, at: now + delay, interval });
    return id;
  };
  const stream: any = { onopen: null, onmessage: null, onerror: null, closed: false };
  class Stream {
    static CLOSED = 2;
    constructor() {
      return Object.assign(stream, {
        close() { stream.closed = true; },
        addEventListener() {},
      });
    }
  }
  class SignedOut extends Error {}
  const api = {
    SignedOut, eventsPath: "/events",
    async threads() {
      counts.starts++;
      let result: Snapshot;
      if (queued.length) result = await queued.shift()!;
      else if (failure) throw failure;
      else if (latency) {
        const value = starvationSnapshot(nextSnapshot++);
        result = await new Promise<Snapshot>((resolve) => setTimer(() => resolve(value), latency));
      } else result = starvationSnapshot(1);
      counts.completions++;
      return result;
    },
    scopes: async () => [], layout: async () => [],
    limits: () => sideRead("limits"), clients: () => sideRead("clients"),
    thread: async (id: number) => ({
      id, state: "waiting", events: [],
      requests: [{ kind: 0, text: `question ${id}`, choices: [] }],
    }),
  };
  const exports: any = {};
  runInNewContext(code, {
    exports,
    require(name: string) {
      if (name === "react") return {
        useState(initial: any) {
          state = initial;
          return [state, (update: (previous: any) => any) => {
            const previous = state;
            state = update(state);
            if (state.threads !== previous.threads) {
              applications.push({ at: now, threads: state.threads, attention: state.attention });
            }
            for (const side of ["limits", "clients"] as const) {
              if (state[side] !== previous[side]) sideApplications.push({ at: now, side, seq: state[side][0]?.seq });
            }
          }];
        },
        useRef: (current: any) => ({ current }),
        useEffect(fn: () => () => void) { effect = fn; },
      };
      if (name === "./api") return api;
      if (name === "./stream") return { Stream };
      if (name === "./failure") return { failureReason() {} };
      if (name === "./machine") return { unavailable: (x) => !!x.availability && x.availability.state !== "ready" };
      throw new Error(`unexpected import ${name}`);
    },
    setTimeout: setTimer, clearTimeout: (id: number) => timers.delete(id),
    setInterval: (fn: () => void, delay: number) => setTimer(fn, delay, delay),
    clearInterval: (id: number) => timers.delete(id),
  });
  exports.useDashboard();
  const cleanup = effect!();
  return {
    counts, applications, sideApplications, stream, SignedOut,
    get state() { return state; },
    get now() { return now; },
    latency(ms: number) { latency = ms; },
    // sideLatency sets how long limits() and clients() take.
    sideLatency(ms: number) { sideLatency = ms; },
    // deferSide holds the next response of one side read until resolved.
    deferSide(side: Side) {
      const pending = deferredStarvation<SideValue>();
      sideQueued[side].push(pending.promise);
      return pending;
    },
    fail(err = new Error("temporary failure")) { failure = err; },
    recover() { failure = undefined; },
    defer() {
      const pending = deferredStarvation<Snapshot>();
      queued.push(pending.promise);
      return pending;
    },
    event() { stream.onmessage({ lastEventId: String(++position), data: "{}" }); },
    unmount() { cleanup(); },
    async tick(ms: number) {
      const end = now + ms;
      let steps = 0;
      for (;;) {
        const due = [...timers].filter(([, timer]) => timer.at <= end)
          .sort((a, b) => a[1].at - b[1].at || a[0] - b[0])[0];
        if (!due) break;
        if (++steps > 10000) throw new Error("fake clock timer budget exceeded");
        const [id, timer] = due;
        now = timer.at;
        timers.delete(id);
        if (timer.interval) timers.set(id, { ...timer, at: now + timer.interval });
        timer.fn();
        await settleStarvation();
      }
      now = end;
      await settleStarvation();
    },
  };
}

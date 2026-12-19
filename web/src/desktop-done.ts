import type { Event, State } from "./api";

// The completed-turn view claims one thing: the thread's newest recorded turn
// ended with outcome "completion" and no background task was left (protocol:
// turn_ended). It never reads an idle state, an old last output, an accepted
// input or a closed stream as success, and it infers nothing about whether the
// work itself, or any effect outside the thread, was checked.

// Result is what the record holds of the turn's final answer.
export type Result =
  | { kind: "text"; text: string } // the final text of this very turn
  | { kind: "withheld" } // the record has it, withheld from this caller
  | { kind: "none" } // no final text is recorded for this turn
  | { kind: "unread" }; // too little of the record is read to tell which text is this turn's

export interface CompletedTurn {
  pos: number; // the position of the turn_ended event: one completion has one position
  time: string;
  session: number;
  turn: number;
  result: Result;
}

const int = (v: unknown): number | undefined => (typeof v === "number" && Number.isSafeInteger(v) ? v : undefined);

// completedTurn is the thread's completed turn, or null when its newest
// recorded turn is not one. events may be in any order and hold duplicates;
// each position counts once. state is the server's current state: only an idle
// thread has a finished turn, so a later turn, a waiting question or a failure
// moves the view back to what is real.
export function completedTurn(events: readonly Event[], state: State): CompletedTurn | null {
  if (state !== "idle") return null;
  const byPos = new Map<number, Event>();
  for (const e of events) byPos.set(e.pos, e);
  const list = [...byPos.values()].sort((a, b) => a.pos - b.pos);
  let end: Event | undefined;
  for (const e of list) if (e.kind === "turn_started" || e.kind === "turn_ended") end = e;
  if (!end || end.kind !== "turn_ended") return null;
  const d = end.data ?? {};
  const session = int(d.session);
  const turn = int(d.turn);
  if (d.outcome !== "completion" || d.background !== 0 || session === undefined || turn === undefined) return null;
  // Input or a question recorded after the end belongs to what comes next.
  if (list.some((e) => e.pos > end.pos && (e.kind === "input" || e.kind === "request" || e.kind === "answer"))) return null;
  // The turn's events lie after its start, or else after the end of the
  // session's previous turn. With neither read, nothing says where it began.
  const start = [...list].reverse().find((e) => e.kind === "turn_started" && e.pos < end.pos && int(e.data?.session) === session && int(e.data?.turn) === turn);
  const previous = [...list].reverse().find((e) => e.kind === "turn_ended" && e.pos < end.pos && int(e.data?.session) === session);
  const from = start?.pos ?? previous?.pos;
  let result: Result = { kind: "unread" };
  if (from !== undefined) {
    result = { kind: "none" };
    const finals = list.filter((e) => e.kind === "text" && e.pos > from && e.pos < end.pos && int(e.data?.session) === session && e.data?.final === true);
    const last = finals[finals.length - 1];
    if (last) {
      const text = last.data?.text;
      result = typeof text !== "string" ? { kind: "withheld" } : text.trim() === "" ? { kind: "none" } : { kind: "text", text };
    }
  }
  return { pos: end.pos, time: end.time, session, turn, result };
}

// readNewestTurn reads a thread's newest events, a page at a time and back
// from the newest, until a turn's start is read, the log's start is reached,
// or `pages` pages are read; each page goes to add as it comes. It stops as
// soon as `stopped()` says so.
export async function readNewestTurn<E extends { pos: number; kind: string }>(
  fetchPage: (before: number, limit: number) => Promise<readonly E[]>,
  add: (page: readonly E[]) => void,
  options: { page: number; pages: number; stopped: () => boolean },
): Promise<void> {
  let before = 0;
  for (let n = 0; n < options.pages; n++) {
    const evs = await fetchPage(before, options.page);
    if (options.stopped()) return;
    add(evs);
    if (evs.length < options.page || evs.some((e) => e.kind === "turn_started")) return;
    before = evs[0].pos;
  }
}

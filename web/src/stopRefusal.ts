// How long the Stop button's refusal stays (StopButton.tsx): until a turn
// ends after it. The page learns of turns late, by events and reads, so it
// can learn of the end of the turn it asked to stop after the server
// refused that stop because the turn had already ended (#1950). Turn
// numbers only grow in a thread, so a refusal names the last turn whose
// end it outlives, and the page keeps the last turn it has seen end.

// RunningTurn is what the page knows of the thread's running turn: the
// turn's number, or null when none runs; or not known meanwhile (known
// false), between a turn's boundary or a failed read and the next read.
export type RunningTurn = { turn: number | null; known: boolean };

// unknownTurn is the running turn while it is not known.
export const unknownTurn: RunningTurn = { turn: null, known: false };

// Seen is what the page has seen of one thread's turns: hi, the highest
// turn it has known to run, and ended, the highest turn it has seen end;
// null for none. Turn numbers of different threads are not comparable, so
// a Seen and its refusal never move to another thread: StopButton keys
// its state by its thread.
export type Seen = { hi: number | null; ended: number | null };

export const nothingSeen: Seen = { hi: null, ended: null };

const max = (a: number | null, b: number | null) => (a === null ? b : b === null ? a : Math.max(a, b));

// seeTurn is s after the page learned next: a known turn later than the
// highest one known to run, or no turn at all, means that one ended, also
// when its event was missed, as while the event stream opens again.
export function seeTurn(s: Seen, next: RunningTurn): Seen {
  if (!next.known) return s;
  const ended = s.hi !== null && (next.turn === null || next.turn > s.hi) ? max(s.ended, s.hi) : s.ended;
  return { hi: max(s.hi, next.turn), ended };
}

// seeEvent is s after e, an event of the thread. The start of a turn
// later than the highest one known to run means that one ended, also when
// its end's event was missed.
export function seeEvent(s: Seen, e: { kind: string; data?: { [field: string]: unknown } }): Seen {
  const tn = typeof e.data?.turn === "number" ? e.data.turn : null;
  if (e.kind === "turn_ended") return { hi: max(s.hi, tn), ended: max(s.ended, tn) };
  if (e.kind === "turn_started") {
    const ended = s.hi !== null && tn !== null && tn > s.hi ? max(s.ended, s.hi) : s.ended;
    return { hi: max(s.hi, tn), ended };
  }
  return s;
}

// Refusal is a refused Stop: the server's words, and after, the last turn
// whose end it outlives.
export type Refusal = { reason: string; after: number };

// refusalOf is the refusal, with reason, of a Stop of turn, made when the
// page had seen s. It outlives the end of every turn the page had seen
// end, and of turn itself when the server said turn was no longer running,
// which means turn ended before the refusal. For another refusal the page
// cannot tell whether turn ended before it, so turn's end ends it unless
// the page saw that end first.
export function refusalOf(reason: string, turn: number, notRunning: boolean, s: Seen): Refusal {
  return { reason, after: Math.max(notRunning ? turn : turn - 1, s.ended ?? -Infinity) };
}

// outlives reports whether r stays once the page has seen s: no turn later
// than r.after was seen to end.
export function outlives(r: Refusal, s: Seen): boolean {
  return s.ended === null || s.ended <= r.after;
}

// How long the Stop button's refusal stays (StopButton.tsx): until a turn
// ends after it. The page learns of turns late, by events and reads, so it
// can learn of the end of the turn it asked to stop after the server
// refused that stop because the turn had already ended (#1950). Turn
// numbers only grow in a thread, so a refusal names the last turn whose
// end it outlives: the stopped turn itself when the server said it was no
// longer running, else the turn before it.

// RunningTurn is what the page knows of the thread's running turn: the
// turn's number, or null when none runs, by the read numbered read (reads
// are numbered in the order they start); or not known meanwhile (known
// false), between a turn's boundary or a failed read and the next read.
export type RunningTurn = { turn: number | null; known: boolean; read: number };

// unknownTurn is the running turn while it is not known.
export const unknownTurn: RunningTurn = { turn: null, known: false, read: 0 };

// Refusal is a refused Stop: the server's words; after, the last turn
// whose end it outlives; and since, the number of the first read of the
// running turn that started after it.
export type Refusal = { reason: string; after: number; since: number };

// refusalOf is the refusal of a Stop of turn, which the server refused
// with reason; notRunning when it said that turn was no longer running.
export function refusalOf(reason: string, turn: number, notRunning: boolean, since: number): Refusal {
  return { reason, after: notRunning ? turn : turn - 1, since };
}

// endedAfter reports whether e, an event of the refusal's thread, is the
// end of a turn later than r.after.
export function endedAfter(r: Refusal, e: { kind: string; data?: { [field: string]: unknown } }): boolean {
  const tn = e.data?.turn;
  return e.kind === "turn_ended" && typeof tn === "number" && tn > r.after;
}

// follow takes next, what the page now knows of the running turn, with
// hi, the highest turn the page has known to run, and reports whether that
// ends r: next is known, read after r, and shows that turn hi, later than
// r.after, no longer runs (none runs, or a later one). It is how a turn's
// end is seen when its event was missed, as while the event stream opens
// again. A turn not known, an older read, a read that names turn hi again
// and the start of a turn keep r. hi grows with next.
export function follow(r: Refusal | null, hi: number | null, next: RunningTurn): { ends: boolean; hi: number | null } {
  if (!next.known) return { ends: false, hi };
  const ends = r !== null && hi !== null && hi > r.after && next.read >= r.since && (next.turn === null || next.turn > hi);
  return { ends, hi: next.turn === null || (hi !== null && hi >= next.turn) ? hi : next.turn };
}

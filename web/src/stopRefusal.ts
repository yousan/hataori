// How long the Stop button's refusal stays (StopButton.tsx): until a turn
// ends after it. The page learns of turns by reading the running turn, so
// it can still name a turn the server ended before the refusal: the end of
// that turn, seen late, is not an end after the refusal. Only a turn named
// by a read that started after the refusal can end after it.

// RunningTurn is what the page knows of the thread's running turn: the
// turn's number, or null when none runs, by the read numbered read (reads
// are numbered in the order they start); or not known meanwhile (known
// false), between a turn's boundary or a failed read and the next read.
export type RunningTurn = { turn: number | null; known: boolean; read: number };

// unknownTurn is the running turn while it is not known.
export const unknownTurn: RunningTurn = { turn: null, known: false, read: 0 };

// Refusal is a refused Stop: the server's words, and since, the number of
// the first read that started after the refusal.
export type Refusal = { reason: string; since: number };

// follow moves the running turn last known, last, to next, and reports
// whether that ends a refusal made since read since: next is known, and
// the turn last named, by a read that started after the refusal, is no
// longer the one running. A turn not known, a read that names the same
// turn again, a turn named only by an older read, and the start of a turn
// keep it. last stays the last turn known.
export function follow(since: number, last: RunningTurn | null, next: RunningTurn): { ends: boolean; last: RunningTurn | null } {
  if (!next.known) return { ends: false, last };
  const ends = last !== null && last.turn !== null && last.read >= since && next.turn !== last.turn;
  return { ends, last: next };
}

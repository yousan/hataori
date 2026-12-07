import assert from "node:assert/strict";
import { test } from "node:test";
import { endedAfter, follow, type Refusal, refusalOf, type RunningTurn, unknownTurn } from "../src/stopRefusal.ts";

// A step the page sees after a refusal: an event of the thread, or what the
// running-turn hook says.
type Step = { event: string; turn: number } | RunningTurn;

// shown follows the steps as StopButton.tsx does after refusal r, with hi
// the highest turn known to run before it, and reports after each step
// whether r is still shown. Like the hook, a turn_started or turn_ended
// event makes the running turn not known until the next read.
function shown(r: Refusal, before: number, steps: Step[]): boolean[] {
  let hi: number | null = before;
  let on = true;
  return steps.map((s) => {
    const next = "event" in s ? unknownTurn : s;
    if ("event" in s && on && endedAfter(r, { kind: s.event, data: { turn: s.turn } })) on = false;
    const f = follow(on ? r : null, hi, next);
    hi = f.hi;
    if (f.ends) on = false;
    return on;
  });
}

const at = (turn: number | null, read: number): RunningTurn => ({ turn, known: true, read });
const ended = (turn: number) => ({ event: "turn_ended", turn });
const started = (turn: number) => ({ event: "turn_started", turn });

// #1950: the page still named turn 2 when its Stop was refused because
// turn 2 was no longer running (the server already ran turn 3). Turn 2's
// end arrives late: the refusal stays through it, through the start of
// turn 3 and a failed read, and goes when turn 3 ends.
test("a stale refusal survives the late end of the turn it was for", () => {
  const r = refusalOf("that turn is no longer running", 2, true, 5);
  assert.deepEqual(
    shown(r, 2, [ended(2), at(null, 6), started(3), at(3, 7), unknownTurn, at(3, 8), ended(3), at(null, 9)]),
    [true, true, true, true, true, true, false, false],
  );
});

// Codex review of #1969: a turn that ends after the refusal, before the
// read made after the refusal returns, ends it all the same.
test("a refusal goes when the turn running at it ends before the next read", () => {
  const r = refusalOf("the turn goes on", 2, false, 5);
  assert.deepEqual(shown(r, 2, [ended(2), at(null, 6)]), [false, false]);
  const stale = refusalOf("that turn is no longer running", 2, true, 5);
  assert.deepEqual(shown(stale, 2, [ended(2), started(3), ended(3), at(null, 8)]), [true, true, false, false]);
});

// The end's event was missed (the stream opened again): a read after the
// refusal shows that a turn later than r.after no longer runs.
test("a refusal goes when a turn read after it no longer runs", () => {
  const r = refusalOf("that turn is no longer running", 2, true, 5);
  assert.deepEqual(shown(r, 2, [at(3, 5), unknownTurn, at(null, 6)]), [true, true, false]);
  assert.deepEqual(shown(r, 2, [at(3, 5), at(4, 6)]), [true, false]);
  const other = refusalOf("the turn goes on", 2, false, 5);
  assert.deepEqual(shown(other, 2, [at(2, 5), at(null, 6)]), [true, false]);
  // Codex review of #1969: the refused turn ended before the first read
  // after the refusal, and its event was missed.
  assert.deepEqual(shown(other, 2, [at(null, 5)]), [false]);
  assert.deepEqual(shown(other, 2, [at(3, 5)]), [false]);
});

test("a turn not known, an older read or a start keeps a refusal", () => {
  const r = refusalOf("that turn is no longer running", 2, true, 5);
  assert.deepEqual(follow(r, 3, unknownTurn), { ends: false, hi: 3 });
  assert.deepEqual(follow(r, 3, at(null, 4)), { ends: false, hi: 3 });
  assert.deepEqual(follow(r, 2, at(3, 7)), { ends: false, hi: 3 });
  assert.deepEqual(follow(r, 3, at(3, 7)), { ends: false, hi: 3 });
  assert.deepEqual(follow(r, 2, at(null, 7)), { ends: false, hi: 2 });
  assert.deepEqual(follow(r, null, at(null, 7)), { ends: false, hi: null });
  assert.equal(endedAfter(r, { kind: "turn_ended", data: { turn: 2 } }), false);
  assert.equal(endedAfter(r, { kind: "turn_started", data: { turn: 3 } }), false);
  assert.equal(endedAfter(r, { kind: "turn_ended", data: { turn: 3 } }), true);
});

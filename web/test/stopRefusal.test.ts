import assert from "node:assert/strict";
import { test } from "node:test";
import { nothingSeen, outlives, type Refusal, refusalOf, type RunningTurn, seeEvent, seeTurn, type Seen, unknownTurn } from "../src/stopRefusal.ts";

// A step the page sees: an event of the thread, or what the running-turn
// hook says. Like the hook, a turn_started or turn_ended event makes the
// running turn not known until the next read.
type Step = { event: string; turn: number } | RunningTurn;

const known = (turn: number | null): RunningTurn => ({ turn, known: true });
const ended = (turn: number) => ({ event: "turn_ended", turn });
const started = (turn: number) => ({ event: "turn_started", turn });

function see(s: Seen, step: Step): Seen {
  return "event" in step ? seeTurn(seeEvent(s, { kind: step.event, data: { turn: step.turn } }), unknownTurn) : seeTurn(s, step);
}

// shown follows the steps as StopButton.tsx does: before them, the page
// sees before; then a Stop of turn is refused with notRunning; after each
// later step it reports whether the refusal is still shown.
function shown(before: Step[], turn: number, notRunning: boolean, after: Step[]): boolean[] {
  let s = before.reduce(see, nothingSeen);
  const r: Refusal = refusalOf("refused", turn, notRunning, s);
  let on = true;
  return after.map((step) => {
    s = see(s, step);
    if (on && !outlives(r, s)) on = false;
    return on;
  });
}

// #1950: the page still named turn 2 when its Stop was refused because
// turn 2 was no longer running (the server already ran turn 3). Turn 2's
// end arrives late: the refusal stays through it, through the start of
// turn 3 and a failed read, and goes when turn 3 ends.
test("a stale refusal survives the late end of the turn it was for", () => {
  assert.deepEqual(
    shown([known(1), ended(1), known(null), started(2), known(2)], 2, true, [
      ended(2),
      known(null),
      started(3),
      known(3),
      unknownTurn,
      known(3),
      ended(3),
      known(null),
    ]),
    [true, true, true, true, true, true, false, false],
  );
});

// Codex review of #1969: a refused Stop of a turn that runs on ("the turn
// goes on") goes when that turn ends, by its event or, when the event was
// missed, by the next read.
test("a refusal of a running turn goes when that turn ends", () => {
  assert.deepEqual(shown([known(2)], 2, false, [ended(2), known(null)]), [false, false]);
  assert.deepEqual(shown([known(2)], 2, false, [known(null)]), [false]);
  assert.deepEqual(shown([known(2)], 2, false, [known(3)]), [false]);
  assert.deepEqual(shown([known(2)], 2, false, [unknownTurn, known(2), known(null)]), [true, true, false]);
});

// Codex review of #1969: the page saw the turn end before the refusal
// came back; that end does not end the refusal.
test("a refusal survives an end the page saw before it", () => {
  assert.deepEqual(shown([known(2), ended(2)], 2, false, [known(null), started(3), known(3), ended(3)]), [true, true, true, false]);
  assert.deepEqual(shown([known(2), known(null)], 2, false, [known(null), known(3), known(null)]), [true, true, false]);
});

// The end's event was missed (the stream opened again): a read shows that
// a later turn ran and no longer runs.
test("a stale refusal goes when a later turn is read to end", () => {
  assert.deepEqual(shown([known(2)], 2, true, [known(3), unknownTurn, known(null)]), [true, true, false]);
  assert.deepEqual(shown([known(2)], 2, true, [known(3), known(4)]), [true, false]);
  assert.deepEqual(shown([known(2)], 2, true, [known(null), known(3), known(3)]), [true, true, true]);
});

// Codex review of #1969 at 51349d8b: the end's event was missed, but the
// next turn's start arrives. The start shows that the earlier turn ended.
test("a refusal goes when a later turn starts after a missed end", () => {
  assert.deepEqual(shown([known(2)], 2, false, [started(3), known(3)]), [false, false]);
  assert.deepEqual(shown([known(2)], 2, true, [started(3), known(3), ended(3)]), [true, true, false]);
});

test("what the page sees of turns", () => {
  assert.deepEqual(seeTurn({ hi: 3, ended: 2 }, unknownTurn), { hi: 3, ended: 2 });
  assert.deepEqual(seeTurn({ hi: 3, ended: 2 }, known(3)), { hi: 3, ended: 2 });
  assert.deepEqual(seeTurn({ hi: 3, ended: 2 }, known(null)), { hi: 3, ended: 3 });
  assert.deepEqual(seeTurn({ hi: 3, ended: 2 }, known(5)), { hi: 5, ended: 3 });
  assert.deepEqual(seeTurn(nothingSeen, known(null)), nothingSeen);
  assert.deepEqual(seeEvent({ hi: 3, ended: 2 }, { kind: "turn_ended", data: { turn: 2 } }), { hi: 3, ended: 2 });
  assert.deepEqual(seeEvent({ hi: 3, ended: 2 }, { kind: "turn_started", data: { turn: 4 } }), { hi: 4, ended: 3 });
  assert.deepEqual(seeEvent({ hi: 3, ended: 2 }, { kind: "turn_started", data: { turn: 3 } }), { hi: 3, ended: 2 });
  assert.deepEqual(seeEvent(nothingSeen, { kind: "turn_started", data: { turn: 4 } }), { hi: 4, ended: null });
  assert.deepEqual(seeEvent({ hi: 3, ended: 2 }, { kind: "output", data: {} }), { hi: 3, ended: 2 });
});

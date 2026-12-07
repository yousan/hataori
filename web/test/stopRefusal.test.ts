import assert from "node:assert/strict";
import { test } from "node:test";
import { follow, type RunningTurn, unknownTurn } from "../src/stopRefusal.ts";

// kept follows the running turn as StopButton.tsx does after a refusal made
// since read since, from the last turn known before it, and reports after
// each step whether the refusal is still shown.
function kept(since: number, before: RunningTurn, steps: RunningTurn[]): boolean[] {
  let last: RunningTurn | null = before;
  let shown = true;
  return steps.map((next) => {
    const f = follow(since, last, next);
    last = f.last;
    if (f.ends) shown = false;
    return shown;
  });
}

const at = (turn: number | null, read: number): RunningTurn => ({ turn, known: true, read });

// #1950: the page still named turn 2 when the stale Stop of turn 2 was
// refused (the server already ran turn 3). Turn 2's end arrives late: the
// refusal stays through it, through the start of turn 3 and a failed read,
// and goes when turn 3 ends.
test("a stale refusal survives the late end of the turn it was for", () => {
  assert.deepEqual(
    kept(5, at(2, 4), [
      unknownTurn, // turn 2's late turn_ended
      at(3, 6), // read after turn 3's start
      unknownTurn, // a read failed
      at(3, 7), // read again: the same turn
      unknownTurn, // turn 3's turn_ended
      at(null, 8),
    ]),
    [true, true, true, true, true, false],
  );
});

test("a stale refusal survives a read that finds no turn, then a new turn", () => {
  assert.deepEqual(kept(5, at(2, 4), [at(null, 5), unknownTurn, at(3, 6), unknownTurn, at(null, 7)]), [true, true, true, true, false]);
});

// A Stop of the running turn refused for another reason: that turn, named
// again by the read after the refusal, ends after it.
test("a refusal goes when the turn running at it ends", () => {
  assert.deepEqual(kept(5, at(2, 4), [at(2, 5), unknownTurn, at(null, 6)]), [true, true, false]);
  assert.deepEqual(kept(5, at(2, 4), [at(2, 5), at(3, 6)]), [true, false]);
});

test("a turn not known or only starting keeps a refusal", () => {
  assert.deepEqual(follow(5, at(2, 6), unknownTurn), { ends: false, last: at(2, 6) });
  assert.deepEqual(follow(5, at(null, 6), at(3, 7)), { ends: false, last: at(3, 7) });
  assert.deepEqual(follow(5, null, at(null, 7)), { ends: false, last: at(null, 7) });
});

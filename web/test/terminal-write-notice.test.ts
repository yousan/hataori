import { test } from "node:test";
import assert from "node:assert/strict";
import {
  initialTerminalWriteNotice,
  terminalWriteNotice,
  type TerminalWriteIdentity,
  type TerminalWriteNoticeAction,
} from "../src/terminal-write-notice.ts";

const current = { thread: 1, generation: 1 };
const otherThread = { thread: 2, generation: 1 };
const nextAttachment = { thread: 1, generation: 2 };
// Normalized presentation data, not WebSocket frame fixtures.
const exactError = "  write failed: 日本語\n<opaque>\u0000  ";
const select = (identity: TerminalWriteIdentity | null): TerminalWriteNoticeAction => ({ type: "select", identity });
const dismiss = (identity = current): TerminalWriteNoticeAction => ({ type: "dismiss", identity });
const snapshot = (error?: string, phase: "starting" | "on" | "ended" = "on", identity = current): TerminalWriteNoticeAction => ({
  type: "snapshot", identity, attachment: { thread: identity.thread, phase, error },
});
const counted = (error: string | undefined, errors: number, phase: "starting" | "on" | "ended" = "on", identity = current): TerminalWriteNoticeAction => ({
  type: "snapshot", identity, attachment: { thread: identity.thread, phase, error, errors },
});

type Step = readonly [TerminalWriteNoticeAction, string | null];
const cases: { name: string; steps: Step[] }[] = [
  { name: "on-error-ended retains the exact opaque error", steps: [
    [select(current), null], [snapshot(), null], [snapshot(exactError), exactError],
    [snapshot(undefined, "ended"), exactError], [snapshot(), exactError],
  ] },
  { name: "repeated snapshots retain a notice and a later error replaces it", steps: [
    [select(current), null], [snapshot(exactError), exactError], [snapshot(exactError), exactError],
    [select({ ...current }), exactError], [snapshot(), exactError], [snapshot("second"), "second"],
    [snapshot(undefined, "ended"), "second"],
  ] },
  { name: "dismissal survives repeated and error-free snapshots", steps: [
    [select(current), null], [snapshot(exactError), exactError], [dismiss(), null],
    [snapshot(exactError), null], [snapshot(undefined, "ended"), null], [snapshot(exactError), null],
    [dismiss(), null], [snapshot("second"), "second"], [dismiss(), null], [snapshot("second"), null],
  ] },
  ...[otherThread, nextAttachment].map((replacement) => ({
    name: `replacement and stale delivery: ${JSON.stringify(replacement)}`,
    steps: [
      [select(current), null], [snapshot(exactError), exactError], [select(replacement), null],
      [snapshot(exactError), null], [snapshot(undefined, "ended"), null],
      [snapshot("new", "on", replacement), "new"], [dismiss(current), "new"], [snapshot("stale"), "new"],
      [snapshot(undefined, "ended", replacement), "new"],
    ] as Step[],
  })),
  { name: "deselection rejects old snapshots until a fresh selection", steps: [
    [select(current), null], [snapshot(exactError), exactError], [select(null), null],
    [snapshot(exactError), null], [select(nextAttachment), null], [snapshot("new", "ended", nextAttachment), "new"],
  ] },
  { name: "new generation clears dismissal even for the same error", steps: [
    [select(current), null], [snapshot(exactError), exactError], [dismiss(), null],
    [select(nextAttachment), null], [snapshot(exactError, "on", nextAttachment), exactError],
  ] },
  { name: "counted errors show again after a dismissal, also with the same words", steps: [
    [select(current), null], [counted(exactError, 1), exactError], [counted(exactError, 1), exactError],
    [dismiss(), null], [counted(exactError, 1), null], [counted(undefined, 1, "ended"), null],
    [counted(exactError, 2), exactError], [counted(undefined, 2, "ended"), exactError], [snapshot(undefined, "ended"), exactError],
    [dismiss(), null], [counted(exactError, 2), null], [select(nextAttachment), null],
    [counted(exactError, 1, "on", nextAttachment), exactError],
  ] },
  { name: "attachment thread must also match the selected identity", steps: [
    [select(current), null],
    [{ type: "snapshot", identity: current, attachment: { thread: 2, phase: "on", error: exactError } }, null],
  ] },
];

for (const { name, steps } of cases) {
  test(name, () => {
    let state = initialTerminalWriteNotice;
    for (const [action, expected] of steps) {
      const before = structuredClone(state);
      const actionBefore = structuredClone(action);
      const next = terminalWriteNotice(state, action);
      assert.deepEqual(state, before, "the previous state is unchanged");
      assert.deepEqual(action, actionBefore, "the action is unchanged");
      state = next;
      assert.equal(state.pending, expected, JSON.stringify(action));
    }
  });
}

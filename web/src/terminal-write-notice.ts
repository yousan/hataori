import type { AttachState } from "./attach";

export interface TerminalWriteIdentity {
  readonly thread: number;
  // Give every new attachment a fresh generation, also on returning to a
  // thread. Snapshots cannot select an identity themselves.
  readonly generation: number | string;
}

export interface TerminalWriteNoticeState {
  readonly identity: TerminalWriteIdentity | null;
  readonly pending: string | null;
  readonly dismissed: string | null;
  // The attachment's count of write errors that pending or dismissed is,
  // when its snapshots count them: a later error with the same words is
  // then a new one.
  readonly errors?: number | null;
}

export type TerminalWriteNoticeAction =
  | { type: "select"; identity: TerminalWriteIdentity | null }
  | { type: "snapshot"; identity: TerminalWriteIdentity; attachment: Pick<AttachState, "thread" | "phase" | "error" | "errors"> }
  | { type: "dismiss"; identity: TerminalWriteIdentity };

export const initialTerminalWriteNotice: TerminalWriteNoticeState = { identity: null, pending: null, dismissed: null };

function sameIdentity(a: TerminalWriteIdentity | null, b: TerminalWriteIdentity | null): boolean {
  return a === b || (a !== null && b !== null && a.thread === b.thread && a.generation === b.generation);
}

// Retain opaque write errors through error-free and ended snapshots. This
// only manages presentation: an error-free snapshot says nothing about
// delivery, and neither retention nor dismissal sends or retries input.
export function terminalWriteNotice(state: TerminalWriteNoticeState, action: TerminalWriteNoticeAction): TerminalWriteNoticeState {
  if (action.type === "select") {
    if (sameIdentity(state.identity, action.identity)) return state;
    return { identity: action.identity === null ? null : { ...action.identity }, pending: null, dismissed: null };
  }
  if (!sameIdentity(state.identity, action.identity)) return state;
  if (action.type === "dismiss") {
    if (state.pending === null) return state;
    return { ...state, pending: null, dismissed: state.pending };
  }
  if (action.attachment.thread !== action.identity.thread) return state;
  const error = action.attachment.error;
  if (error === undefined) return state;
  const errors = action.attachment.errors;
  if (errors !== undefined) {
    // A counted error is new when its count is: also with the same words
    // as one dismissed.
    if (errors === state.errors) return state;
    return { ...state, pending: error, dismissed: null, errors };
  }
  if (error === state.dismissed || error === state.pending) return state;
  // Without an error-event sequence, identical text is indistinguishable
  // from a repeated snapshot. Keep it dismissed until a different error
  // or a new attachment identity arrives.
  return { ...state, pending: error, dismissed: null };
}

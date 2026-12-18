import { MachineStatus } from "./MachineStatus";
import { stateSince, threadStateName, unavailable, visibleState } from "./machine";
import { useEffect, useState } from "react";
import { type Event, hasTerminal, type ThreadID, type ThreadInfo } from "./api";
import type { AttachState } from "./attach";
import { type Key, t } from "./catalog";
import { chosenLine } from "./chosen";
import { Conversation } from "./Conversation";
import { who } from "./conversation";
import { FailedStartView, useStart } from "./FailedStart";
import { age } from "./format";
import { InputBox } from "./InputBox";
import { Answers, useOpenRequests } from "./Answers";
import { StopButton } from "./StopButton";
import { TerminalView, type Typing } from "./TerminalView";
import { TerminalWriteNotice } from "./TerminalWriteNotice";
import { DesktopDone } from "./DesktopDone";
import { isNativeDesktop } from "./desktop-work";
import { WorkSummary } from "./WorkSummary";

// probeRetry is how long a pane waits before it asks again whether its
// session has a terminal.
const probeRetry = 2000;

// View is what a thread's pane shows: its terminal or its conversation.
export type View = "terminal" | "conversation";

// defaultView is the view a thread's tab opens on: the conversation of a
// thread with no process to show (asleep, closed, removed, failed), the
// terminal of one with a running process.
export function defaultView(x: ThreadInfo): View {
  return x.state === "asleep" || x.state === "closed" || x.state === "removed" || x.state === "failed" ? "conversation" : "terminal";
}

// AttachSwitch is a terminal thread's tab's attachment (attach.ts): its
// state, if any, and what the web listener's switch does (canSwitch is
// false on loopback, where keys attach). writeFailure is the server's words
// for the last keys of the tab's attachment that the terminal could not
// take, kept through its end (terminal-write-notice.ts) until dismissed.
export interface AttachSwitch {
  state?: AttachState;
  onSwitch: () => void;
  canSwitch?: boolean;
  disabled?: boolean;
  writeFailure?: string | null;
  onDismissWriteFailure?: () => void;
}

// attachEndKey is the catalog's words for why an attachment ended.
function attachEndKey(s: AttachState): Key {
  switch (s.reason) {
    case "idle":
      return "attach.end.idle";
    case "ended":
      return "attach.end.ended";
    case "agent ended":
      return "attach.end.agent";
    case "session ended":
    case "signIn":
      return "attach.end.signIn";
    case "stopping":
      return "attach.end.stopping";
    case "passkeyCancelled":
      return "attach.end.cancelled";
    case "refused":
      return "attach.end.refused";
  }
  return "machine.attachmentLost";
}

// Switch is the switch that attaches the terminal on the web listener.
function Switch({ a }: { a: AttachSwitch }) {
  const s = a.state;
  const on = s?.phase === "on" || s?.phase === "starting";
  return (
    <div className="attach" data-attach={s ? s.phase : "off"}>
      {a.canSwitch !== false && <button type="button" role="switch" disabled={a.disabled && !on} aria-checked={on} onClick={a.onSwitch} title={t(on ? "attach.offTitle" : "attach.onTitle")}>
        {t("attach.switch")}
      </button>}
      {s?.phase === "starting" && <span className="attach-note">{t("attach.starting")}</span>}
      {s?.phase === "on" && <span className="attach-note">{t("attach.on")}</span>}
      {s?.phase === "ended" && (
        <span className="attach-note" data-attach-end={s.reason ?? ""}>
          {t(attachEndKey(s), { detail: s.detail ?? "" })}
        </span>
      )}
    </div>
  );
}

// PaneState is the thread's state in the pane's header, in words with its
// colour and how long it has been in it: what the thread is doing, apart
// from the controls beside it, which are actions.
function PaneState({ x, now }: { x: ThreadInfo; now: number }) {
  return (
    <span className={`pane-state state-${visibleState(x)}`} data-pane-state={visibleState(x)}>
      <span className="pane-state-dot" aria-hidden="true" />
      {t("pane.state", { state: threadStateName(x), age: age(stateSince(x), now) })}
    </span>
  );
}

// ThreadPane is a thread's pane: its live terminal or its conversation,
// switched in the pane; a session without a terminal has only the
// conversation. view is the person's choice for this tab, or the view the
// tab opened on. With fit, the terminal fills the pane. typing lets the
// terminal take keys (attach.ts); attach is its attachment: on the web
// listener its switch, on both listeners the notice of keys its terminal
// could not take. A session without a terminal, and every thread in the
// narrow layout, has the input box, for a person who may act. Its header shows
// the thread's state, then the controls: the views, Type and Stop. Under
// it, in either view, a thread that failed as it started says what it was;
// the terminal, which holds no events, also has who chose what for it.
export function ThreadPane(props: {
  x: ThreadInfo;
  now: number;
  subscribe: (f: (e: Event) => void) => () => void;
  opens: number;
  fit?: boolean;
  view?: View;
  onView?: (v: View) => void;
  typing?: Typing;
  attach?: AttachSwitch;
  mayAct?: boolean; // the server lets this person give the thread input
  narrow?: boolean; // the narrow layout, where every thread has the input box
  onOpen?: (id: ThreadID) => void; // opens another thread
  offline?: boolean; // true: the recorded list may be stale; false: refreshed on the current stream; absent: not known
}) {
  const { x, now, subscribe, opens, fit, onView, typing, attach, mayAct, narrow, onOpen, offline } = props;
  const [capability, setCapability] = useState<{ id: number; present: boolean }>({ id: 0, present: false });
  // A different thread's answer says nothing about this terminal. Unknown
  // remains distinct from a successful probe that confirmed pipes.
  const terminal = capability.id === x.id ? capability.present : null;
  const id = x.id;
  const blocked = unavailable(x) || !!x.placement_pending;
  // Each open question's and approval's buttons, for a person who may act;
  // a refused answer's reason stays after them, until another request
  // opens. The box answers the open question, if any.
  const requests = useOpenRequests(x, subscribe, opens);
  const start = useStart(x, subscribe, opens);
  const question = requests.find((r) => !r.approval) ?? null;
  const [refused, setRefused] = useState<{ request: string; reason: string } | null>(null);
  useEffect(() => {
    if (refused && requests.some((r) => r.id !== refused.request)) setRefused(null);
  }, [requests, refused]);

  // Only an answer of the server decides the view; a failed probe, such as
  // while the daemon restarts, is tried again.
  useEffect(() => {
    let gone = false;
    let retry: ReturnType<typeof setTimeout> | undefined;
    if (blocked) return;
    const probe = () =>
      hasTerminal(id)
        .then((ok) => !gone && setCapability({ id, present: ok }))
        .catch(() => {
          if (!gone) retry = setTimeout(probe, probeRetry);
        });
    probe();
    return () => {
      gone = true;
      clearTimeout(retry);
    };
  }, [id, blocked]);

  // Follow-up goes into the thread's own input box: the same session, with
  // the rules of any input. It only moves the cursor there.
  const followUp = () => {
    const box = document.querySelector<HTMLTextAreaElement>(`[data-input-box="${id}"] textarea`);
    box?.focus();
    box?.scrollIntoView?.({ block: "nearest" });
  };

  const view: View = terminal === false ? "conversation" : (props.view ?? (x.placement_pending ? "conversation" : defaultView(x)));
  const hasInput = narrow || !terminal || isNativeDesktop();
  return (
    <div className="thread-pane" data-view={view}>
      <div className="pane-head">
        <PaneState x={x} now={now} />
        <MachineStatus x={x} now={now} />
        <div className="pane-controls">
          {terminal !== false && (
            <div className="view-switch" role="group" aria-label={t("view.label")}>
              {(["terminal", "conversation"] as const).map((v) => (
                <button key={v} type="button" data-view={v} aria-pressed={view === v} onClick={() => onView?.(v)}>
                  {t(v === "terminal" ? "view.terminal" : "view.conversation")}
                </button>
              ))}
            </div>
          )}
          {terminal !== false && view === "terminal" && attach && <Switch a={attach} />}
          {mayAct && <StopButton x={x} subscribe={subscribe} opens={opens} />}
        </div>
      </div>
      <WorkSummary x={x} requests={requests} offline={offline} />
      <DesktopDone x={x} subscribe={subscribe} opens={opens} offline={offline} onFollowUp={mayAct && hasInput ? followUp : undefined} />
      {start.failed && <FailedStartView key={`${x.id}/${start.failed.session}`} x={x} f={start.failed} mayAct={mayAct === true} onOpen={onOpen} />}
      {view === "terminal" && start.chosen && (
        <p className="start-chosen" role="status" data-start-chosen="">
          {chosenLine(typeof start.chosen.data.choice === "string" ? start.chosen.data.choice : "", who(start.chosen.data))}
        </p>
      )}
      {!terminal && x.state === "asleep" && (
        <p className="no-process" data-no-process="">
          {t("pane.noProcess")}
        </p>
      )}
      {attach && <TerminalWriteNotice pending={attach.writeFailure ?? null} onDismiss={() => attach.onDismissWriteFailure?.()} />}
      {view === "terminal" ? (
        <TerminalView
          x={x}
          now={now}
          fit={fit}
          typing={terminal ? typing : undefined}
          offer={terminal && attach && attach.canSwitch !== false && !blocked && !typing?.allowed ? attach.onSwitch : undefined}
        />
      ) : (
        <Conversation x={x} now={now} subscribe={subscribe} opens={opens} />
      )}
      {mayAct &&
        requests.map((r) => (
          <Answers key={r.id} r={r} field={r === question && !hasInput} onRefused={(reason) => setRefused({ request: r.id, reason })} />
        ))}
      {mayAct && refused && (
        <p className="box-refused" role="status" data-answer-refused="">
          {t("answers.refused", { reason: refused.reason })}
        </p>
      )}
      {mayAct && hasInput && <InputBox key={x.id} x={x} question={question} />}
    </div>
  );
}

import { useEffect, useRef, useState } from "react";
import { act, stopPath } from "./act";
import { type Event, thread, threadEvents, type ThreadInfo } from "./api";
import { t } from "./catalog";
import { nothingSeen, outlives, type Refusal, refusalOf, type RunningTurn, seeEvent, seeTurn, type Seen, unknownTurn } from "./stopRefusal";

// turnEvents is how many of a thread's last events are read with its
// state; a running turn's start further back is looked for in the thread's
// log, maxEvents at a time (the server's MaxEvents), at most maxPages
// times.
const turnEvents = 40;
const maxEvents = 100;
const maxPages = 50;

// retryDelay is how long the page waits to read the running turn again
// after a read failed.
const retryDelay = 2000;

// openTurn is the turn that evs, oldest first, leave running: the last
// turn_started whose turn has no turn_ended after it. found is false when
// evs hold neither a start nor an end of a turn.
function openTurn(evs: Event[]): { turn: number | null; found: boolean } {
  for (let i = evs.length - 1; i >= 0; i--) {
    const e = evs[i];
    const tn = typeof e.data?.turn === "number" ? e.data.turn : null;
    if (e.kind === "turn_ended") return { turn: null, found: true };
    if (e.kind === "turn_started") return { turn: tn, found: true };
  }
  return { turn: null, found: false };
}

// useRunningTurn is the thread's running turn, by its turn_started; read
// again at each start and end of a turn, when the event stream opens
// again, and after a read that failed; not known meanwhile.
function useRunningTurn(x: ThreadInfo, subscribe: (f: (e: Event) => void) => () => void, opens: number): RunningTurn {
  const [turn, setTurn] = useState<RunningTurn>(unknownTurn);
  const id = x.id;
  const seq = useRef(0);
  useEffect(() => {
    let gone = false;
    let retry: ReturnType<typeof setTimeout> | undefined;
    // The pane's state can arrive before the turn read. Do not retain an
    // ended turn for the next running state while that read is pending.
    if (x.state !== "running") setTurn(unknownTurn);
    const read = () => {
      const n = ++seq.current;
      const current = () => !gone && n === seq.current;
      (async () => {
        const d = await thread(id, turnEvents);
        if (d.state !== "running") return null;
        let page = d.events ?? [];
        for (let i = 0; i <= maxPages; i++) {
          const o = openTurn(page);
          if (o.found) return o.turn;
          if (page.length === 0) break;
          page = await threadEvents(id, page[0].pos, maxEvents);
        }
        return null;
      })()
        .then((tn) => current() && setTurn({ turn: tn, known: true }))
        .catch(() => {
          if (!current()) return;
          setTurn(unknownTurn); // no turn is named on the strength of an old read
          retry = setTimeout(read, retryDelay);
        });
    };
    read();
    const off = subscribe((e) => {
      if (e.thread === id && (e.kind === "turn_started" || e.kind === "turn_ended")) {
        clearTimeout(retry);
        // A turn boundary invalidates the old identity immediately. Only
        // the new read may name a turn; an open confirmation keeps its own.
        setTurn(unknownTurn);
        read();
      }
    });
    return () => {
      gone = true;
      clearTimeout(retry);
      off();
    };
  }, [id, subscribe, opens, x.state]);
  return turn;
}

type StopProps = { x: ThreadInfo; subscribe: (f: (e: Event) => void) => () => void; opens: number };

// StopButton is a running thread's Stop button (design, section 7.2,
// "Stopping"), with one confirmation. It stops the turn that ran when it
// was pressed, by its number: a confirmation given after that turn ended
// stops no later turn, and shows the server's refusal until a turn ends
// after it. It is keyed by its thread: a pane can move to another thread
// (the narrow layout), and the turns, the read, the confirmation and the
// refusal of one thread are not another's (stopRefusal.ts).
export function StopButton(p: StopProps) {
  return <ThreadStop key={p.x.id} {...p} />;
}

// ThreadStop is the Stop button of one thread.
function ThreadStop({ x, subscribe, opens }: StopProps) {
  const current = useRunningTurn(x, subscribe, opens);
  const turn = current.turn;
  const [asking, setAsking] = useState<number | null>(null); // the turn the confirmation is for
  const [busy, setBusy] = useState(false);
  const [refused, setRefused] = useState<Refusal | null>(null);
  const refusedRef = useRef<Refusal | null>(null); // refused, for the event stream
  const show = (r: Refusal | null) => {
    refusedRef.current = r;
    setRefused(r);
  };
  const seen = useRef<Seen>(nothingSeen); // the turns seen to run and to end
  const gone = useRef(false);
  const stopRef = useRef<HTMLButtonElement>(null);
  const cancelRef = useRef<HTMLButtonElement>(null);
  const backToStop = useRef(false); // the confirmation closed: the focus goes back to Stop
  useEffect(() => {
    gone.current = false; // also when React mounts it again, as Strict Mode does
    return () => {
      gone.current = true;
    };
  }, []);
  // A refusal stays until a turn ends after it, or Stop is pressed again:
  // not when the page learns late of the end of a turn the server ended
  // before refusing, nor while the running turn is not known
  // (stopRefusal.ts). The end is seen by its event, or by the running turn
  // when the event was missed.
  const id = x.id;
  const see = (s: Seen) => {
    seen.current = s;
    const r = refusedRef.current;
    if (r !== null && !outlives(r, s)) show(null);
  };
  useEffect(() => subscribe((e) => e.thread === id && see(seeEvent(seen.current, e))), [subscribe, id]);
  useEffect(() => see(seeTurn(seen.current, current)), [current]);
  // The focus follows the confirmation: into it when it opens, back to
  // Stop when it closes.
  useEffect(() => {
    if (asking !== null) cancelRef.current?.focus();
    else if (backToStop.current) {
      backToStop.current = false;
      stopRef.current?.focus();
    }
  }, [asking]);
  const close = () => {
    backToStop.current = true;
    setAsking(null);
  };
  const stop = async (n: number) => {
    setBusy(true);
    const r = await act(stopPath, { thread: x.id, turn: n });
    if (gone.current) return;
    setBusy(false);
    close();
    show(r.ok ? null : refusalOf(r.reason || t("box.failed"), n, r.notRunning === true, seen.current));
  };
  const running = x.state === "running" && turn !== null;
  if (!running && asking === null && refused === null) return null;
  return (
    <div className="stop" data-stop={x.id}>
      {asking === null ? (
        running && (
          <button
            type="button"
            ref={stopRef}
            className="stop-button"
            data-stop-button=""
            onClick={() => {
              show(null);
              setAsking(turn);
            }}
          >
            {t("stop.button")}
          </button>
        )
      ) : (
        <span className="stop-confirm" data-stop-confirm={asking} role="group" aria-label={t("stop.ask")}>
          <span>{t("stop.ask")}</span>
          <button type="button" data-stop-yes="" disabled={busy} onClick={() => void stop(asking)}>
            {t("stop.yes")}
          </button>
          <button type="button" ref={cancelRef} data-stop-no="" disabled={busy} onClick={close}>
            {t("stop.no")}
          </button>
        </span>
      )}
      {refused !== null && (
        <span className="box-refused" role="status" data-stop-refused="">
          {t("stop.refused", { reason: refused.reason })}
        </span>
      )}
    </div>
  );
}

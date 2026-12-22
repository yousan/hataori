import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { type Event, sameThread, type ThreadInfo, threadEvents } from "./api";
import { t } from "./catalog";
import { age, when } from "./format";
import { unavailable } from "./machine";
import { chosenLine } from "./chosen";
import { conversationAnchor, ExecutionList, firstConversationAnchor } from "./ExecutionList";
import { conversationKinds, type Entry, entries, merge } from "./conversation";

// page is how many events one read asks for: the control API's most.
const page = 100;
// retryDelay is how long the view waits before it reads again after a
// failed read.
const retryDelay = 2000;
// nearTop is how close to the top, in pixels, a scroll loads older entries.
const nearTop = 48;

// offsetIn is how far below the top of box's view el is.
function offsetIn(box: HTMLElement, el: HTMLElement): number {
  return el.getBoundingClientRect().top - box.getBoundingClientRect().top;
}

function clock(iso: string): string {
  return new Date(iso).toLocaleTimeString();
}

// Text is a text written by a person or the agent, shown as it is: no
// Markdown, no HTML. Absent, it was withheld from this caller.
function Text({ text }: { text: string | undefined }) {
  if (text === undefined) return <span className="withheld">{t("conv.withheld")}</span>;
  return <div className="conv-text">{text}</div>;
}

function Head({ who, time }: { who: string; time: string }) {
  return (
    <div className="conv-head">
      <span className="conv-who">{who}</span>
      <time className="conv-time" dateTime={time}>
        {clock(time)}
      </time>
    </div>
  );
}

function turnBy(e: Extract<Entry, { kind: "turn_started" }>): string {
  if (e.by === "agent") return t("conv.byAgent");
  if (e.by === "terminal") return t("conv.byTerminal");
  return e.who ?? t("conv.someone");
}

function Line({ e, blocked }: { e: Entry; blocked: boolean }) {
  switch (e.kind) {
    case "turn_started":
      return (
        <li className="conv-turn" data-kind={e.kind} data-pos={e.pos}>
          {t("conv.turnStarted", { who: turnBy(e), time: clock(e.time) })}
        </li>
      );
    case "turn_ended":
      return (
        <li className="conv-turn conv-turn-end" data-kind={e.kind} data-pos={e.pos}>
          {e.reason
            ? t("conv.turnEndedWhy", { outcome: e.outcome, reason: e.reason, time: clock(e.time) })
            : t("conv.turnEnded", { outcome: e.outcome, time: clock(e.time) })}
        </li>
      );
    case "input_failed":
      return (
        <li className="conv-entry conv-request" data-kind={e.kind} data-pos={e.pos}>
          <Head who={t("events.inputFailed", { reason: e.reason })} time={e.time} />
          <Text text={e.text} />
        </li>
      );
    case "input":
      return (
        <li className="conv-entry conv-input" data-kind={e.kind} data-pos={e.pos}>
          <Head who={e.who ?? t("conv.someone")} time={e.time} />
          <Text text={e.text} />
        </li>
      );
    case "request":
      return (
        <li className="conv-entry conv-request" data-kind={e.kind} data-pos={e.pos}>
          <Head who={t(e.approval ? "conv.approval" : "conv.question")} time={e.time} />
          <Text text={e.text} />
          {e.choices && e.choices.length > 0 && <div className="conv-choices">{t("conv.choices", { choices: e.choices.join(" · ") })}</div>}
        </li>
      );
    case "answer":
      return (
        <li className="conv-entry conv-answer" data-kind={e.kind} data-pos={e.pos}>
          <Head who={t("conv.answerFrom", { who: e.who ?? t("conv.someone") })} time={e.time} />
          <Text text={e.text} />
        </li>
      );
    case "text":
      return (
        <li className={e.final ? "conv-entry conv-agent conv-final" : "conv-entry conv-agent"} data-kind={e.kind} data-pos={e.pos}>
          <Head who={t("conv.agent")} time={e.time} />
          <Text text={e.text} />
        </li>
      );
    case "start_chosen":
      return (
        <li className="conv-turn" data-kind={e.kind} data-pos={e.pos}>
          {t("conv.chosen", { line: chosenLine(e.choice, e.who), time: clock(e.time) })}
        </li>
      );
    case "tool":
      return (
        <li className="conv-tool" data-kind={e.kind} data-pos={e.pos}>
          <details>
            <summary>{t("conv.tool", { tool: e.tool })}</summary>
            <p className="conv-tool-detail">
              {e.ended
                ? t("conv.toolEnded", {
                    started: clock(e.time),
                    ended: clock(e.ended),
                    seconds: ((Date.parse(e.ended) - Date.parse(e.time)) / 1000).toFixed(1),
                  })
                : t(blocked ? "conv.toolUnobserved" : "conv.toolRunning", { started: clock(e.time) })}
              {e.parent && <> {t("conv.toolIn", { parent: e.parent })}</>}
            </p>
          </details>
        </li>
      );
  }
}

// Conversation is a thread's conversation from its event log: it starts at
// the end, reads older entries when scrolled to the top until the thread's
// start, and adds new ones as the page's event stream delivers them. Each
// time the stream opens again it reads back from the newest event to what
// it holds, so a reconnect leaves no gap; each event is kept once, by its
// position, so nothing repeats.
export function Conversation(props: { x: ThreadInfo; subscribe: (f: (e: Event) => void) => () => void; opens: number; now: number }) {
  const { x, subscribe, opens, now } = props;
  const blocked = unavailable(x) || !!x.placement_pending || !!x.io_paused;
  const id = x.id;
  const [events, setEvents] = useState<Event[]>([]);
  // Receipt time in this browser, not the historical event timestamp.
  const [observedAt, setObservedAt] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  const [start, setStart] = useState(false); // the thread's first event is read
  const [loading, setLoading] = useState(false);
  // reads counts the reads of history: a page of events this view does not
  // show changes no entry, and must still lead to the next page.
  const [reads, setReads] = useState(0);
  const box = useRef<HTMLDivElement>(null);
  const held = useRef<Event[]>([]); // events, for the reads to see without waiting for a render
  const oldest = useRef(0); // the oldest position a read returned; 0 before any
  const reading = useRef(false);
  const atEnd = useRef(true); // the view shows the newest entry: it follows new ones
  // anchor is the entry at the top of the view when older entries were
  // asked for. When they come, it stays where the person sees it then;
  // until they come, nothing moves it.
  const anchor = useRef<{ pos: number; offset: number; done: boolean } | null>(null);

  const add = (more: readonly Event[]) => {
    const next = merge(held.current, more);
    if (next !== held.current) {
      held.current = next;
      setEvents(next);
      setObservedAt(new Date().toISOString());
    }
  };
  const read = (evs: readonly Event[]) => {
    setFailed(false);
    if (evs.length > 0) oldest.current = oldest.current === 0 ? evs[0].pos : Math.min(oldest.current, evs[0].pos);
    add(evs);
    if (evs.length < page) setStart(true);
    setReads((n) => n + 1);
  };

  // The stream, from now on, for this thread.
  useEffect(() => {
    held.current = [];
    oldest.current = 0;
    setEvents([]);
    setObservedAt(null);
    setFailed(false);
    setStart(false);
    return subscribe((e) => {
      if (sameThread(e.thread, id) && conversationKinds.has(e.kind)) add([e]);
    });
  }, [id, subscribe]);

  // The newest events: now, and again each time the stream opens, back to
  // the newest one held. The first read takes one page; older ones come
  // with scrolling.
  useEffect(() => {
    let gone = false;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const catchUp = async () => {
      const first = oldest.current === 0;
      const newest = held.current.length > 0 ? held.current[held.current.length - 1].pos : 0;
      try {
        for (let before = 0; ; ) {
          const evs = await threadEvents(id, before, page);
          if (gone) return;
          if (first || evs.length < page) {
            read(evs);
            return;
          }
          add(evs);
          if (evs[0].pos <= newest) {
            setFailed(false);
            return;
          }
          before = evs[0].pos;
        }
      } catch {
        if (!gone) {
          setFailed(true);
          retry = setTimeout(catchUp, retryDelay);
        }
      }
    };
    catchUp();
    return () => {
      gone = true;
      clearTimeout(retry);
    };
  }, [id, opens]);

  // older reads the page before the oldest event read.
  const older = () => {
    const el = box.current;
    if (!el || start || reading.current || oldest.current === 0) return;
    reading.current = true;
    setLoading(true);
    const top = firstConversationAnchor(el);
    anchor.current = top ? { pos: Number(top.dataset.pos), offset: offsetIn(el, top), done: false } : null;
    threadEvents(id, oldest.current, page)
      .then((evs) => {
        // Where the entry is now, as the person sees it, is where it stays.
        const a = anchor.current;
        const li = a && conversationAnchor(el, a.pos);
        if (a) {
          if (li) a.offset = offsetIn(el, li);
          a.done = true;
        }
        read(evs);
      })
      .catch(() => {
        setFailed(true);
        anchor.current = null; // the next scroll to the top tries again
      })
      .finally(() => {
        reading.current = false;
        setLoading(false);
      });
  };

  const list = useMemo(() => entries(events), [events]);

  // After a render: older entries keep what was on screen in place; new
  // ones are followed when the newest was shown; and a view not yet full
  // reads older entries until it is, or until the start.
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const a = anchor.current;
    if (a?.done) {
      const li = conversationAnchor(el, a.pos);
      if (li) el.scrollTop += offsetIn(el, li) - a.offset;
      anchor.current = null;
    } else if (!a && atEnd.current) {
      el.scrollTop = el.scrollHeight;
    }
    if (el.scrollTop < nearTop && !start && !reading.current && (events.length < page || !list.some(e => e.kind === "tool"))) older();
  }, [events, start, reads, list]);

  const onScroll = () => {
    const el = box.current;
    if (!el) return;
    atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 4;
    if (el.scrollTop < nearTop) older();
  };

  return (
    <div className="conversation" data-conversation={id} data-start={start ? "yes" : "no"} ref={box} onScroll={onScroll}>
      {(blocked || failed) && (
        <p className="cached" role="status" data-output-unavailable="" data-history-observed={observedAt ?? undefined}>
          {list.length > 0 && observedAt
            ? t("machine.historyCached", { age: age(observedAt, now), time: when(observedAt) })
            : t("machine.outputUnavailable")}
        </p>
      )}
      <p className={start ? "conv-top conv-start" : loading ? "conv-top conv-loading" : "conv-top"}>
        {start ? t("conv.start") : loading ? t("conv.loading") : <button type="button" data-conversation-older="" onClick={older}>{t("conv.older")}</button>}
      </p>
      {start && list.length === 0 && <p className="conv-empty">{t("conv.empty")}</p>}
      <ExecutionList key={id} entries={list}>
        {list.map((e) => (
          <Line key={e.pos} e={e} blocked={blocked || failed} />
        ))}
      </ExecutionList>
    </div>
  );
}

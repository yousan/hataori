import { createContext, useContext, useEffect, useMemo, useRef, useState } from "react";
import { type Event, sameThread, type ThreadInfo, threadEvents } from "./api";
import { merge } from "./conversation";
import { type CompletedTurn, completedTurn, readNewestTurn } from "./desktop-done";

// page is how many events one read asks for: the control API's most.
const page = 100;
// pages bounds how far back one read looks for the start of the newest turn.
const pages = 5;
const retryDelay = 2000;
const kinds: ReadonlySet<string> = new Set(["turn_started", "turn_ended", "text", "input", "request", "answer"]);

// useCompletedTurn is thread x's completed turn from its event log. It reads
// the newest events now and again each time the stream opens, and adds the
// events of the stream; each event counts once, by position.
export function useCompletedTurn(x: ThreadInfo, subscribe: (f: (e: Event) => void) => () => void, opens: number): CompletedTurn | null {
  const id = x.id;
  const [events, setEvents] = useState<Event[]>([]);
  const held = useRef<Event[]>([]);
  const [loadedOpen, setLoadedOpen] = useState<number | null>(null);
  const add = (more: readonly Event[]) => {
    const next = merge(held.current, more);
    if (next !== held.current) {
      held.current = next;
      setEvents(next);
    }
  };
  useEffect(() => {
    held.current = [];
    setEvents([]);
    return subscribe((e) => {
      if (sameThread(e.thread, id) && kinds.has(e.kind)) add([e]);
    });
  }, [id, subscribe]);
  useEffect(() => {
    let gone = false;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const read = async () => {
      try {
        await readNewestTurn((before, limit) => threadEvents(id, before, limit), add, { page, pages, stopped: () => gone });
        if (!gone) setLoadedOpen(opens);
      } catch {
        if (!gone) retry = setTimeout(read, retryDelay);
      }
    };
    read();
    return () => {
      gone = true;
      clearTimeout(retry);
    };
  }, [id, opens]);
  // A replay or retained completion is not a fresh snapshot after reconnect.
  // Keep it hidden until this connection's newest history read succeeds.
  return useMemo(() => loadedOpen === opens ? completedTurn(events, x.state) : null, [events, x.state, loadedOpen, opens]);
}

// DesktopActions are what the app shell lets a task view do. newRequest goes
// to the composer: it keeps a draft that was not sent, and a request that was
// sent stays as it is.
export interface DesktopActions {
  newRequest: () => void;
  // folderThread is the one task whose folder the app can open now: the task
  // of the latest draft. Another task's folder is refused.
  folderThread: number | undefined;
}
export const DesktopActionsContext = createContext<DesktopActions | null>(null);
export const useDesktopActions = () => useContext(DesktopActionsContext);

import { linkedThread } from "./threadLink";
import { unavailable } from "./machine";
import { useEffect, useMemo, useRef, useState } from "react";
import { lang, t } from "./catalog";
import { useLayout } from "./layout";
import { linkRefused, watchProof } from "./session";
import { useDashboard, useNow } from "./live";
import { StatusBar } from "./StatusBar";
import { TabBar, tabID } from "./TabBar";
import { type AttachSwitch, defaultView, ThreadPane, type View } from "./ThreadPane";
import type { Typing } from "./TerminalView";
import { type AttachState, Attachment, useMayAct, web } from "./attach";
import { initialTerminalWriteNotice, terminalWriteNotice, type TerminalWriteNoticeAction, type TerminalWriteNoticeState } from "./terminal-write-notice";
import { Details } from "./Details";
import { NarrowHost, NarrowThread, useNarrow } from "./Narrow";
import { useWorkspaces } from "./workspaces";
import { hostID, hostLabel, useHostTerminals } from "./hostTerminals";
import { HostDetails, HostPane } from "./HostViews";
import { active, allTab, close, hostOf, hostTab, initialTabs, panes, type Split, type TabKey, type Tabs, threadOf, threadTab, view } from "./tabs";
import { useTheme } from "./theme";
import type { HostKey } from "./keys";
import { Operation, type OpState, useMayOperate } from "./operate";
import { displayTitle } from "./format";
import { hiddenCount, showsHost, useShow, type Show } from "./show";
import { openInChat } from "./chatTree";
import { type Density, Tree } from "./Tree";
import { type Me, me as readMe } from "./api";
import { useChannelFilter } from "./useChannelFilter";
import type { StateFilter } from "./stateFilter";
import { ChannelNarrowList } from "./ChannelNarrowList";
import { ApplicationFrame, type ApplicationView } from "./ApplicationFrame";
import { DashboardOverview } from "./DashboardOverview";
import { DashboardSettings } from "./DashboardSettings";
import { PluginDashboard, usePluginViews } from "./PluginDashboard";
import { pluginViewKey } from "./pluginViews";

const densityKey = "hataori.density";

function savedDensity(): Density {
  try {
    return localStorage.getItem(densityKey) === "normal" ? "normal" : "dense";
  } catch {
    return "dense";
  }
}

// App owns the shared session, tabs and Work panes. ApplicationFrame keeps
// those panes mounted while Overview and Settings are in front.
export function App() {
  const [theme, setTheme] = useTheme();
  const [appView, setAppView] = useState<ApplicationView>("work");
  const d = useDashboard();
  const pluginViews = usePluginViews(d.signedOut);
  const plugins = pluginViews.views.map((item) => ({ key: pluginViewKey(item), label: item.title[lang],
    panel: <PluginDashboard view={item} active={!d.signedOut && appView === pluginViewKey(item)} revision={pluginViews.revision} onRefused={pluginViews.clear} /> }));
  const now = useNow(1000);
  const [filter, setFilter] = useState("");
  const [stateFilter, setStateFilter] = useState<StateFilter[]>([]);
  const [density, setDensity] = useState<Density>(savedDensity);
  const [initialThread] = useState(() => linkedThread(location.search));
  const [tabs, setTabs] = useState<Tabs>(() => initialThread === null ? initialTabs : view(initialTabs, threadTab(initialThread)));
  // Clock renders must not reset TabBar's deliberate overflow scroll.
  const openTabs = useMemo(() => tabs.open.filter((k) => k !== allTab), [tabs.open]);
  // views is what each open thread's tab shows: the view it opened on, then
  // the person's choice, kept while the tab is open.
  const [views, setViews] = useState<ReadonlyMap<TabKey, View>>(() => initialThread === null ? new Map() : new Map([[threadTab(initialThread), "terminal"]]));
  const [split, setSplit] = useState<Split>(1);
  const [layout, setLayout] = useLayout();
  const [chosenShow, setChosenShow] = useShow();
  // An explicit state selection searches all permitted threads: while
  // states are selected the rows are those of All, without changing the
  // person's kept Active/All choice, which applies again once the last
  // state is cleared. Choosing Active clears the states.
  const showing: Show = stateFilter.length > 0 ? "all" : chosenShow;
  const chooseStates = (states: StateFilter[]) => setStateFilter(states);
  const chooseShow = (show: Show) => {
    setChosenShow(show);
    if (show === "active") setStateFilter([]);
  };
  // What the chats' layout says is open in the chat: with it, the active
  // threads of a scope it covers are those the chat shows (show.tsx).
  const open = useMemo(() => openInChat(d.layout, d.threads ?? []), [d.layout, d.threads]);
  const hiddenThreads = hiddenCount(showing, d.threads, open);
  // Read the actual account again when the existing proof/session observer
  // announces adoption, including passkey checks within the Settings dialog.
  const [me, setMe] = useState<Me | null>(null);
  useEffect(() => {
    if (d.signedOut) { setMe(null); return; }
    let closed = false;
    let revision = 0;
    const read = () => {
      const n = ++revision;
      readMe().then((value) => { if (!closed && n === revision) setMe(value); }, () => { if (!closed && n === revision) setMe(null); });
    };
    const off = watchProof(read);
    read();
    return () => { closed = true; off(); };
  }, [d.signedOut]);
  const channels = useChannelFilter(d.signedOut ? null : me, d.layout, d.scopes, d.threads);

  const pickDensity = (x: Density) => {
    setDensity(x);
    try {
      localStorage.setItem(densityKey, x);
    } catch {
      // Not kept; the page still switches.
    }
  };
  const openWorkThread = (n: number) => { setAppView("work"); setTabs((s) => view(s, threadTab(n))); };
  const thread = (n: number) => d.threads?.find((x) => x.id === n);
  // A thread's tab opens on the view its state gives at that moment; a
  // closed tab forgets its view.
  useEffect(() => {
    setViews((have) => {
      const next = new Map(have);
      for (const k of tabs.open) {
        const n = threadOf(k);
        const x = n === null ? undefined : thread(n);
        if (x && !next.has(k)) next.set(k, defaultView(x));
      }
      for (const k of have.keys()) if (!tabs.open.includes(k)) next.delete(k);
      return next.size === have.size && [...next].every(([k, v]) => have.get(k) === v) ? have : next;
    });
  }, [tabs.open, d.threads]);
  const viewOf = (k: TabKey) => views.get(k);
  const chooseView = (k: TabKey) => (v: View) => setViews((have) => new Map(have).set(k, v));
  const current = threadOf(active(tabs));
  const [hosts, hostSkew] = useHostTerminals();
  // The rows of host terminals the tree and the narrow list show: idle
  // shell panes are hidden with asleep threads, and counted apart. A
  // pane's tab and details still find it in hosts. A state selection does
  // not show them: only the person's own choice does.
  const shownHosts = hosts === null ? null : hosts.filter((h) => showsHost(chosenShow, h, now + hostSkew));
  // Counted apart: the threads the choice hides, and the idle shell panes.
  const hiddenHosts = (hosts?.length ?? 0) - (shownHosts?.length ?? 0);
  const host = (id: string) => hosts?.find((h) => hostID(h) === id);
  const currentHost = hostOf(active(tabs));
  const openHost = (device: string) => { setAppView("work"); setTabs((s) => view(s, hostTab(device))); };
  const workspaces = useWorkspaces(d.threads, appView === "overview" || panes(tabs, split).includes(allTab) || layout.details, current);

  // Operating host tmux panes: the server says whether this person may;
  // each host pane's tab has its own operation, off when the tab opens and
  // ended when it closes.
  const may = useMayOperate();
  const [ops, setOps] = useState<ReadonlyMap<TabKey, OpState>>(new Map());
  const operations = useRef(new Map<TabKey, Operation>());
  const opOf = (k: TabKey) => ops.get(k);
  // The switch toggles the tab's operation as it is now, not as it was
  // last drawn: a second click while it starts switches it off. One that
  // ended on the page while the server sends what was typed before it is
  // left to close itself.
  const switchOp = (k: TabKey, pane: string) => () => {
    const now = operations.current.get(k);
    if (now?.live) {
      now.stop();
      return;
    }
    const op: Operation = new Operation(pane, (s) => {
      if (operations.current.get(k) === op) setOps((m) => new Map(m).set(k, s));
    });
    operations.current.set(k, op);
    op.begin();
  };
  const keysTo = (k: TabKey) => (keys: HostKey[]) => operations.current.get(k)?.send(keys);
  const closeTab = (k: TabKey) => {
    operations.current.get(k)?.close();
    operations.current.delete(k);
    attachments.current.get(k)?.close();
    attachments.current.delete(k);
    setAtts((m) => {
      if (!m.has(k)) return m;
      const next = new Map(m);
      next.delete(k);
      return next;
    });
    setNotices((m) => {
      if (!m.has(k)) return m;
      const next = new Map(m);
      next.delete(k);
      return next;
    });
    setOps((m) => {
      if (!m.has(k)) return m;
      const next = new Map(m);
      next.delete(k);
      return next;
    });
    setTabs((s) => close(s, k));
  };
  // Leaving the page closes every operation's WebSocket with it; so does
  // unmounting.
  useEffect(() => () => operations.current.forEach((o) => o.close()), []);
  const operating = (ops.get(active(tabs))?.phase === "on" ? ops.get(active(tabs)) : undefined) ?? [...ops.values()].find((s) => s.phase === "on");

  // Typing into a session's terminal (attach.ts): the server says whether
  // this person may act; each thread's tab has its own attachment. On the
  // loopback listener the first key opens it and leaving the terminal ends
  // it; on the web listener the tab's switch does both.
  const mayAct = useMayAct();
  const [atts, setAtts] = useState<ReadonlyMap<TabKey, AttachState>>(new Map());
  const attachments = useRef(new Map<TabKey, Attachment>());
  const attOf = (k: TabKey) => atts.get(k);
  // Each tab's notice of keys its terminal could not take
  // (terminal-write-notice.ts): it stays through the attachment's end, until
  // dismissed or the tab's next attachment. It only shows; nothing is sent
  // again.
  const [notices, setNotices] = useState<ReadonlyMap<TabKey, TerminalWriteNoticeState>>(new Map());
  const generation = useRef(0);
  const notice = (k: TabKey, action: TerminalWriteNoticeAction) =>
    setNotices((m) => {
      const was = m.get(k) ?? initialTerminalWriteNotice;
      const next = terminalWriteNotice(was, action);
      return next === was ? m : new Map(m).set(k, next);
    });
  const attach = (k: TabKey, n: number): Attachment => {
    const identity = { thread: n, generation: ++generation.current };
    notice(k, { type: "select", identity });
    const a: Attachment = new Attachment(n, (s) => {
      if (attachments.current.get(k) !== a) return;
      setAtts((m) => new Map(m).set(k, s));
      notice(k, { type: "snapshot", identity, attachment: s });
    });
    attachments.current.set(k, a);
    a.begin();
    return a;
  };
  const typingFor = (k: TabKey, n: number): Typing => {
    const phase = atts.get(k)?.phase;
    const x = d.threads?.find((x) => x.id === n);
    const ready = !!x && !unavailable(x) && !x.placement_pending;
    return {
      allowed: ready && mayAct && (!web() || phase === "on" || phase === "starting"),
      attached: ready && mayAct && phase === "on",
      onResize: (cols, rows) => {
        if (!ready) return;
        const a = attachments.current.get(k);
        if (a?.live) a.resize(cols, rows);
      },
      onKeys: (keys) => {
        if (!ready) return;
        let a = attachments.current.get(k);
        if (!a?.live) {
          if (web()) return; // the switch is off
          a = attach(k, n);
        }
        a.send(keys);
      },
      onLeave: () => {
        if (!web()) attachments.current.get(k)?.stop();
      },
    };
  };
  const switchFor = (k: TabKey, n: number): AttachSwitch | undefined => {
    const x = d.threads?.find((x) => x.id === n);
    const blocked = !x || unavailable(x) || !!x.placement_pending;
    const written = notices.get(k);
    return mayAct
      ? {
          state: atts.get(k),
          canSwitch: web(),
          disabled: blocked,
          writeFailure: written?.pending ?? null,
          onDismissWriteFailure: () => {
            if (written?.identity) notice(k, { type: "dismiss", identity: written.identity });
          },
          onSwitch: () => {
            const now = attachments.current.get(k);
            if (now?.live) now.stop();
            else if (!blocked) attach(k, n);
          },
        }
      : undefined;
  };
  useEffect(() => () => attachments.current.forEach((a) => a.close()), []);
  useEffect(() => {
    for (const [k, a] of attachments.current) {
      const x = d.threads?.find((x) => x.id === threadOf(k));
      if (x && (unavailable(x) || x.placement_pending)) a.lost();
    }
  }, [d.threads]);
  const attached = [...atts.values()].find((s) => s.phase === "on")?.thread;

  const paneThread = (k: TabKey) => {
    const n = threadOf(k);
    return n === null ? undefined : thread(n);
  };
  const paneName = (k: TabKey) => {
    const n = threadOf(k);
    const device = hostOf(k);
    if (device !== null) {
      const h = host(device);
      return h ? hostLabel(h) : device;
    }
    if (n === null) return t("nav.work");
    const x = thread(n);
    return x ? t("pane.thread", { n, title: displayTitle(x) }) : t("thread.number", { n });
  };

  // On a narrow screen the same page is a list; a thread opened from it is
  // one entry of the browser's history, so Back returns to the list.
  // The thread a history entry names: a reload keeps the thread open. The
  // opened thread is the active tab's, so both layouts show the same one.
  const narrow = useNarrow();
  const entry = (): number | null => {
    const n = (history.state as { hataoriThread?: unknown } | null)?.hataoriThread;
    return typeof n === "number" ? n : history.state === null ? linkedThread(location.search) : null;
  };
  const entryHost = (): string | null => {
    const h = (history.state as { hataoriHost?: unknown } | null)?.hataoriHost;
    return typeof h === "string" ? h : null;
  };
  const [opened, setOpened] = useState<number | null>(entry);
  const [openedHost, setOpenedHost] = useState<string | null>(entryHost);
  const show = (n: number | null) => {
    setOpened(n);
    if (n !== null) openWorkThread(n);
  };
  useEffect(() => {
    if (opened !== null) setTabs((s) => view(s, threadTab(opened)));
    const popped = () => {
      show(entry());
      setOpenedHost(entryHost());
    };
    addEventListener("popstate", popped);
    return () => removeEventListener("popstate", popped);
  }, []);
  const openNarrow = (n: number) => {
    show(n);
    history.pushState({ hataoriThread: n, hataoriBack: true }, "");
  };
  const openNarrowHost = (device: string) => {
    openHost(device);
    setOpened(null); // a host terminal is no thread: no thread's state under it
    setOpenedHost(device);
    history.pushState({ hataoriHost: device, hataoriBack: true }, "");
  };
  const backNarrow = () => {
    // Only entries pushed by this page have a dashboard entry behind them.
    // A status-card link may be the tab's first entry or follow another site.
    if (history.state?.hataoriBack === true) history.back();
    else {
      setOpened(null);
      setOpenedHost(null);
      const url = new URL(location.href);
      url.searchParams.delete("thread");
      history.replaceState({ hataoriThread: null }, "", url);
    }
  };
  // A thread chosen in the wide layout is the one the narrow layout shows.
  useEffect(() => {
    if (narrow && opened !== null && current !== null && current !== opened) {
      setOpened(current);
      history.replaceState({ hataoriThread: current, hataoriBack: history.state?.hataoriBack === true }, "");
    }
  }, [narrow]);
  // A thread that has gone from the list closes, and so does its entry.
  useEffect(() => {
    if (opened !== null && d.threads !== null && !d.threads.some((x) => x.id === opened)) {
      setOpened(null);
      history.replaceState(null, "");
    }
  }, [opened, d.threads]);

  const overview = <DashboardOverview threads={d.threads} workspaces={workspaces} now={now} selected={current}
    attention={d.attention} onOpen={(n) => {
      if (narrow) { setOpenedHost(null); openNarrow(n); }
      else openWorkThread(n);
      setAppView("work");
    }} show={showing} open={open} onShow={chooseShow} scopes={d.scopes} />;
  const settings = <DashboardSettings theme={theme} onTheme={setTheme} density={density}
    onDensity={pickDensity} layout={layout} onLayout={setLayout} me={me} signedOut={d.signedOut}
    clients={d.clients} scopes={d.scopes} threads={d.threads} limits={d.limits} now={now} />;

  if (narrow) {
    const x = opened === null ? undefined : thread(opened);
    const loading = opened !== null && d.threads === null;
    return (
      <ApplicationFrame narrow view={appView} onView={setAppView} signedOut={d.signedOut} plugins={plugins}
        refused={linkRefused()} overview={overview} settings={settings} status={
        <StatusBar
          selected={openedHost !== null ? undefined : x}
          live={d.live}
          limits={d.limits}
          clients={d.clients}
          now={now}
          signedIn={!d.signedOut}
          operating={operating}
        />
      }>
        <div className="narrow-body">
          {openedHost !== null ? (
            <NarrowHost h={host(openedHost)} device={openedHost} now={now} onBack={backNarrow} />
          ) : loading ? null : x ? (
            <NarrowThread
              x={x}
              attention={d.attention.get(x.id)}
              workspace={workspaces.get(x.id)}
              subscribe={d.subscribe}
              opens={d.opens}
              scopes={d.scopes}
              layout={d.layout}
              onBack={backNarrow}
              view={viewOf(threadTab(x.id))}
              onView={chooseView(threadTab(x.id))}
              mayAct={mayAct}
              now={now}
              onOpen={openNarrow}
              offline={d.offline}
            />
          ) : (
            <ChannelNarrowList
              threads={d.threads}
              channels={channels}
              filter={filter}
              onFilter={setFilter}
              stateFilter={stateFilter}
              onStateFilter={chooseStates}
              attention={d.attention}
              now={now}
              onOpen={openNarrow}
              hosts={shownHosts}
              onOpenHost={openNarrowHost}
              show={showing}
              open={open}
              onShow={chooseShow}
              hidden={hiddenThreads}
              hiddenHosts={hiddenHosts}
            />
          )}
        </div>
      </ApplicationFrame>
    );
  }

  return (
    <ApplicationFrame narrow={false} view={appView} onView={setAppView} signedOut={d.signedOut} plugins={plugins}
      refused={linkRefused()} overview={overview} settings={settings} status={
      <StatusBar
        selected={current === null ? undefined : thread(current)}
        live={d.live}
        limits={d.limits}
        clients={d.clients}
        now={now}
        signedIn={!d.signedOut}
        operating={operating}
        attached={attached}
      />
    }>
      <div className="body">
        {layout.tree && (
          <Tree
            channels={channels}
            threads={d.threads}
            scopes={d.scopes}
            layout={d.layout}
            open={open}
            attention={d.attention}
            now={now}
            filter={filter}
            onFilter={setFilter}
            density={density}
            onDensity={pickDensity}
            selected={current}
            onSelect={openWorkThread}
            show={showing}
            hidden={hiddenThreads}
            hiddenHosts={hiddenHosts}
            onShow={chooseShow}
            stateFilter={stateFilter}
            onStateFilter={chooseStates}
            hosts={shownHosts}
            selectedHost={currentHost}
            onOpenHost={openHost}
            clients={d.clients}
            me={me}
            limits={d.limits}
          />
        )}
        <div className="center">
          <TabBar
            open={openTabs}
            active={active(tabs)}
            thread={thread}
            host={host}
            op={opOf}
            att={attOf}
            now={now}
            onView={(k) => { setAppView("work"); setTabs((s) => view(s, k)); }}
            onClose={closeTab}
            split={split}
            onSplit={setSplit}
            layout={layout}
            onLayout={setLayout}
            theme={theme}
            onTheme={setTheme}
          />
          <main className="panes" data-split={split}>
            {panes(tabs, split).map((k, i) => (
              <section
                key={i}
                className={i === 0 ? "pane active" : "pane"}
                data-pane={i}
                data-tab={k ?? ""}
                role={i === 0 ? "tabpanel" : undefined}
                aria-labelledby={i === 0 && k && k !== allTab ? tabID(k) : undefined}
              >
                {k ? (
                  <>
                    <h2 className="pane-name">{paneName(k)}</h2>
                    {k === allTab ? (
                      <p className="empty">{t("nav.openThread")}</p>
                    ) : hostOf(k) !== null ? (
                      <HostPane
                        h={host(hostOf(k)!)}
                        now={now}
                        fit
                        may={may}
                        op={opOf(k)}
                        onSwitch={host(hostOf(k)!)?.tmux ? switchOp(k, host(hostOf(k)!)!.tmux!.pane) : undefined}
                        onKeys={keysTo(k)}
                      />
                    ) : paneThread(k) ? (
                      <ThreadPane
                        key={k}
                        x={paneThread(k)!}
                        now={now}
                        subscribe={d.subscribe}
                        opens={d.opens}
                        fit
                        view={viewOf(k)}
                        onView={chooseView(k)}
                        typing={typingFor(k, paneThread(k)!.id)}
                        attach={switchFor(k, paneThread(k)!.id)}
                        mayAct={mayAct}
                        onOpen={openWorkThread}
                        offline={d.offline}
                      />
                    ) : (
                      <p className="empty">{t("pane.later")}</p>
                    )}
                  </>
                ) : (
                  <p className="empty">{t("pane.empty")}</p>
                )}
              </section>
            ))}
          </main>
        </div>
        {/* With no thread or host terminal in front, the panel would only
            say to open one: it takes no width, and the table gets it. The
            choice to show it stays. */}
        {layout.details && (current !== null || currentHost !== null) && (
          <aside className="details" aria-label={t("details.label")}>
            {currentHost !== null ? (
              host(currentHost) ? <HostDetails h={host(currentHost)!} now={now} /> : <p className="empty">{t("host.gone")}</p>
            ) : (
            <Details
              now={now}
              x={current === null ? undefined : thread(current)}
              attention={current === null ? undefined : d.attention.get(current)}
              workspace={current === null ? undefined : workspaces.get(current)}
              subscribe={d.subscribe}
              opens={d.opens}
              scopes={d.scopes}
              layout={d.layout}
            />
            )}
          </aside>
        )}
      </div>
    </ApplicationFrame>
  );
}


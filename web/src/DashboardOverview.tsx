import { useMemo, useState } from "react";
import { AllThreads } from "./AllThreads";
import { states, type ScopeInfo, type ThreadInfo } from "./api";
import { t } from "./catalog";
import { stateName } from "./format";
import { overviewRows, type OverviewState } from "./overviewRows";
import { shows, type OpenInChat, type Show } from "./show";
import type { Workspace } from "./workspaces";
import "./dashboardOverview.css";

export function DashboardOverview(props: {
  threads: ThreadInfo[] | null; workspaces: ReadonlyMap<number, Workspace>; now: number;
  selected: number | null; onOpen: (n: number) => void; scopes: ScopeInfo[] | null;
  show: Show; onShow: (show: Show) => void; open: OpenInChat | null; attention: ReadonlyMap<number, unknown>;
}) {
  const [state, setState] = useState<OverviewState>("any");
  const [technical, setTechnical] = useState(false);
  const { threads, show, open, attention } = props;
  const projection = useMemo(() => overviewRows((threads ?? []).filter(x => shows(show, x, open)), state, attention), [threads, show, open, state, attention]);
  return <main className="dashboard-overview" data-overview-state={state} data-technical={technical}>
    <header className="overview-heading"><h1>{t("nav.overview")}</h1>
      <div role="group" aria-label={t("overview.mode")}>
        {(["active", "all"] as const).map(s => <button key={s} type="button" data-overview-show={s} aria-pressed={show === s} onClick={() => props.onShow(s)}>{t(s === "active" ? "overview.current" : "overview.history")}</button>)}
      </div>
      <label><input type="checkbox" data-overview-technical="" checked={technical} onChange={e => setTechnical(e.target.checked)} />{t("overview.technical")}</label>
    </header>
    <div className="overview-states" role="group" aria-label={t("tree.counts")}>
      {(["any", "attention", ...states] as const).map(s => <button key={s} type="button" data-overview-filter={s} aria-pressed={state === s} onClick={() => setState(s)}>{s === "any" ? t("overview.anyState") : s === "attention" ? t("overview.attention") : stateName(s)} <span>{t("tree.count", { n: projection.count(s) })}</span></button>)}
    </div>
    <p data-overview-count="">{t("overview.count", { visible: projection.rows.length, total: projection.total })}</p>
    {threads !== null && projection.rows.length === 0 && state !== "any" ? <div className="table-empty">
      <p>{t("overview.empty")}</p><button type="button" data-overview-reset="" onClick={() => setState("any")}>{t("overview.reset")}</button>
    </div> : <AllThreads {...props} threads={threads === null ? null : state === "any" && projection.rows.length === 0 ? threads : projection.rows} show={state === "any" && projection.rows.length === 0 ? show : "all"} compact={!technical} />}
  </main>;
}

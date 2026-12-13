import { useId, useRef, useState } from "react";
import { states, type ThreadInfo } from "./api";
import { type Key, t } from "./catalog";
import { stateName } from "./format";
import { ChannelSelector } from "./ChannelSelector";
import { ShowChoice, type Show } from "./show";
import { ToolIcon } from "./ToolIcon";
import type { ChannelFilterControl } from "./useChannelFilter";
import { filterStates, stateCounts, type StateFilter } from "./stateFilter";
import "./sidebarFilters.css";

export interface SidebarFilterProps {
  threads: ThreadInfo[] | null;
  attention: ReadonlyMap<number, unknown>;
  channels?: ChannelFilterControl;
  stateFilter: readonly StateFilter[];
  onStateFilter: (states: StateFilter[]) => void;
  filter: string;
  onFilter: (query: string) => void;
  show: Show;
  onShow: (show: Show) => void;
  hidden: number;
  hiddenHosts: number;
}

function filterName(state: StateFilter): string {
  if (state === "attention") return t("tree.attention");
  return states.some((v) => v === state) ? stateName(state as (typeof states)[number]) : t(`machine.${state}` as Key);
}

export function StateCounts({ threads, attention, stateFilter, onStateFilter }: Pick<SidebarFilterProps, "threads" | "attention" | "stateFilter" | "onStateFilter">) {
  const counts = stateCounts(threads, attention);
  return (
    <ul className="counts" aria-label={t("tree.counts")}>
      {filterStates.filter((s) => counts.has(s)).map((s) => (
        <li key={s} data-count={s} data-n={counts.get(s)}>
          <button type="button" aria-pressed={stateFilter.includes(s)}
            onClick={() => onStateFilter(stateFilter.includes(s) ? stateFilter.filter((x) => x !== s) : [s])}>
            {s !== "attention" && <span className={`dot state-${s}`} aria-hidden="true" />}
            {t("state.count", { state: filterName(s), n: counts.get(s) ?? 0 })}
          </button>
        </li>
      ))}
    </ul>
  );
}

// The native auto popover supplies top-layer placement, outside dismissal,
// Escape handling and focus restoration to its invoking button.
export function SidebarFilters(props: SidebarFilterProps) {
  const { threads, attention, channels, stateFilter, onStateFilter, filter, onFilter, show, onShow, hidden, hiddenHosts } = props;
  const id = useId();
  const button = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const [expanded, setExpanded] = useState(false);
  const counts = stateCounts(threads, attention);
  const groups = Number(filter.trim() !== "") + Number(stateFilter.length > 0) +
    Number(!!channels && channels.selected.size < channels.options.length) + Number(show === "active" && hidden + hiddenHosts > 0);
  const clear = () => {
    onStateFilter([]);
    onFilter("");
    channels?.onReset();
    onShow("active");
  };
  const place = () => {
    const rect = button.current?.getBoundingClientRect();
    if (!rect || !panel.current) return;
    panel.current.style.left = `${Math.max(8, Math.min(rect.left, innerWidth - Math.min(400, innerWidth - 16) - 8))}px`;
    panel.current.style.top = `${rect.bottom + 6}px`;
    panel.current.style.maxHeight = `${Math.max(100, innerHeight - rect.bottom - 14)}px`;
  };
  return (
    <div className="sidebar-filters">
      <button ref={button} type="button" className="icon-tool filter-trigger" popoverTarget={id}
        aria-label={t("filters.label")} title={t("filters.label")} aria-expanded={expanded} aria-controls={id} aria-haspopup="dialog"
        onClick={place}>
        <ToolIcon name="filter" />
        {groups > 0 && <span className="filter-badge" aria-label={t("filters.groups", { n: groups })}>{t("show.count", { n: groups })}</span>}
      </button>
      <div ref={panel} id={id} popover="auto" className="filter-popover" role="dialog" aria-label={t("filters.label")}
        onToggle={(e) => setExpanded((e.nativeEvent as ToggleEvent).newState === "open")}>
        <div className="filter-heading">
          <strong>{t("filters.label")}</strong>
          <button type="button" onClick={clear}>{t("filters.clear")}</button>
          <button type="button" popoverTarget={id} popoverTargetAction="hide" autoFocus>{t("filters.close")}</button>
        </div>
        <fieldset>
          <legend>{t("filters.state")}</legend>
          <div className="state-filter-options">
            {filterStates.filter((s) => counts.has(s) || stateFilter.includes(s)).map((s) => (
              <button type="button" key={s} data-filter-state={s} aria-pressed={stateFilter.includes(s)}
                onClick={() => onStateFilter(stateFilter.includes(s) ? stateFilter.filter((x) => x !== s) : [...stateFilter, s])}>
                {t("state.count", { state: filterName(s), n: counts.get(s) ?? 0 })}
              </button>
            ))}
          </div>
        </fieldset>
        {channels && <ChannelSelector control={channels} />}
        <fieldset>
          <legend>{t("show.label")}</legend>
          <ShowChoice show={show} onShow={onShow} hidden={hidden} terminals={hiddenHosts} />
        </fieldset>
      </div>
    </div>
  );
}

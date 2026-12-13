import type { ComponentProps } from "react";
import { NarrowList } from "./Narrow";
import { SidebarFilters, StateCounts, type SidebarFilterProps } from "./SidebarFilters";
import { t } from "./catalog";
import { matches } from "./format";
import { matchesState, needsAttention } from "./stateFilter";
import { hostMatches } from "./hostTerminals";

// Project presentation only; the original data and action paths stay in App.
export function ChannelNarrowList(props: ComponentProps<typeof NarrowList> & SidebarFilterProps) {
  const { channels, filter, onFilter, stateFilter, attention } = props;
  const threads = props.threads?.filter((x) => needsAttention(x, attention) ||
    ((!channels || channels.selected.has(`scope:${x.scope}`)) && matches(x, filter) && matchesState(x, stateFilter, attention))) ?? null;
  // NarrowList gets the filtered list, so it is told when the filters, not
  // an empty server, left it with nothing to show.
  const filtered = !!props.threads?.length && threads?.length === 0;
  return (
    <div className="channel-narrow-list">
      <div className="tree-top">
        <input className="filter" type="search" value={filter} placeholder={t("tree.filter")} aria-label={t("tree.filter")}
          onChange={(e) => onFilter(e.target.value)} />
        <SidebarFilters {...props} />
      </div>
      <NarrowList {...props} threads={threads} filtered={filtered} hosts={props.hosts?.filter((h) => hostMatches(h, filter)) ?? null} />
      <StateCounts {...props} />
    </div>
  );
}

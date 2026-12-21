import { renderToStaticMarkup } from "react-dom/server";
import type { ThreadInfo } from "../src/api";
import type { Attention } from "../src/live";
import { NarrowList } from "../src/Narrow";
import { StateCounts } from "../src/SidebarFilters";

export { matchesState, needsAttention, stateCounts } from "../src/stateFilter";

export function narrow(threads: ThreadInfo[], attention: ReadonlyMap<number, Attention>): string {
  return renderToStaticMarkup(<NarrowList threads={threads} attention={attention} now={Date.parse("2026-12-01T00:10:00Z")}
    onOpen={() => {}} hosts={null} onOpenHost={() => {}} show="all" open={null} hidden={0} />);
}

export function counts(threads: ThreadInfo[], attention: ReadonlyMap<number, Attention>): string {
  return renderToStaticMarkup(<StateCounts threads={threads} attention={attention} stateFilter={[]} onStateFilter={() => {}} />);
}

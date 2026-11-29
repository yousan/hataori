import { Children, type ReactNode } from "react";
import type { Entry } from "./conversation";
import { t } from "./catalog";
import { executionGroups } from "./executionGroups";
import "./workSummary.css";

// Keep original Line elements and their machine-availability semantics intact.
export function ExecutionList({ entries, children }: { entries: readonly Entry[]; children: ReactNode }) {
  const lines = Children.toArray(children);
  return <ol className="conv-list">{executionGroups(entries).map(g => g.tools ? <li key={g.pos} data-pos={g.pos} className="execution-group">
    <details><summary>{t("work.details", { n: g.end - g.start })}</summary><ol>{lines.slice(g.start, g.end)}</ol></details>
  </li> : lines[g.start])}</ol>;
}

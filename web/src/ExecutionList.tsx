import { Children, useState, type ReactNode } from "react";
import type { Entry } from "./conversation";
import { t } from "./catalog";
import { identifiedExecutionGroups } from "./executionGroups";
import "./workSummary.css";

// Reconcile group identity before committing new entries, so browser-owned
// expansion and focus survive both prepended history and appended output.
export function ExecutionList({ entries, children }: { entries: readonly Entry[]; children: ReactNode }) {
  const lines = Children.toArray(children);
  const [snapshot, setSnapshot] = useState(() => ({ entries, groups: identifiedExecutionGroups(entries, []) }));
  let groups = snapshot.groups;
  if (snapshot.entries !== entries) {
    groups = identifiedExecutionGroups(entries, snapshot.groups);
    setSnapshot({ entries, groups });
  }
  return <ol className="conv-list">{groups.map(g => {
    if (!g.tools) return lines[g.start];
    return <li key={g.key} data-pos={g.pos} className="execution-group">
      <details><summary>{t("work.details", { n: g.end - g.start })}</summary><ol>{lines.slice(g.start, g.end)}</ol></details>
    </li>;
  })}</ol>;
}

// Use a visible semantic entry when an expanded group is read. A folded group
// anchors its summary instead. Both survive prepending another history page.
export function firstConversationAnchor(box: HTMLElement): HTMLElement | null {
  const first = box.querySelector<HTMLElement>(".conv-list > li");
  if (first?.querySelector(":scope > details[open]")) return first.querySelector<HTMLElement>("li[data-kind]") ?? first;
  return first;
}
export function conversationAnchor(box: HTMLElement, pos: number): HTMLElement | null {
  const entry = box.querySelector<HTMLElement>(`.conv-list li[data-kind][data-pos="${pos}"]`);
  if (entry) return entry.getBoundingClientRect().height > 0 ? entry : entry.closest<HTMLElement>(".conv-list > li");
  return box.querySelector<HTMLElement>(`.conv-list > li[data-pos="${pos}"]`);
}

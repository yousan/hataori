import { Children, useState, type ReactNode } from "react";
import type { Entry } from "./conversation";
import { t } from "./catalog";
import { executionGroups } from "./executionGroups";
import "./workSummary.css";

// A history page can extend the first group. Remember expanded entry positions
// so that extending a group does not collapse details the person is reading.
export function ExecutionList({ entries, children }: { entries: readonly Entry[]; children: ReactNode }) {
  const lines = Children.toArray(children);
  const [expanded, setExpanded] = useState<ReadonlySet<number>>(new Set());
  return <ol className="conv-list">{executionGroups(entries).map(g => {
    if (!g.tools) return lines[g.start];
    const positions = entries.slice(g.start, g.end).map(e => e.pos);
    const open = positions.some(pos => expanded.has(pos));
    return <li key={g.pos} data-pos={g.pos} className="execution-group">
      <details open={open} onToggle={e => {
        const nextOpen = e.currentTarget.open;
        setExpanded(have => {
          const next = new Set(have);
          for (const pos of positions) { if (nextOpen) next.add(pos); else next.delete(pos); }
          return next.size === have.size && [...next].every(pos => have.has(pos)) ? have : next;
        });
      }}><summary>{t("work.details", { n: g.end - g.start })}</summary><ol>{lines.slice(g.start, g.end)}</ol></details>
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

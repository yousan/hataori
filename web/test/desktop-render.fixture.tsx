import { renderToStaticMarkup } from "react-dom/server";
import { DesktopHome, DesktopExamples } from "../src/DesktopHome";
import type { DesktopDraft } from "../src/desktop-home";
import type { ReactElement, ReactNode } from "react";
import { WorkSummary } from "../src/WorkSummary";
import type { Event, ThreadInfo } from "../src/api";
import { CompletedView, DesktopDone } from "../src/DesktopDone";
import type { CompletedTurn } from "../src/desktop-done";
import type { FolderIdentity } from "../src/desktop-work";

export function home() { return renderToStaticMarkup(<DesktopHome />); }
export function summary(x: ThreadInfo) { return renderToStaticMarkup(<WorkSummary x={x} requests={[]} />); }

export function work(x: ThreadInfo, offline?: boolean) { return renderToStaticMarkup(<WorkSummary x={x} requests={[]} offline={offline} />); }
export function workWithRequest(x: ThreadInfo) { return renderToStaticMarkup(<WorkSummary x={x} requests={[{ id: "r1", approval: false, text: "Which branch?", choices: [], multi: false }]} />); }
export { bindDesktopTask, forgetDesktopTasks } from "../src/desktop-work";

export function completed(done: CompletedTurn, folder: FolderIdentity, on: { followUp?: boolean; newRequest?: boolean; open?: boolean; refused?: boolean } = {}) {
  const nothing = () => {};
  return renderToStaticMarkup(<CompletedView done={done} folder={folder} onFollowUp={on.followUp ? nothing : undefined} onNewRequest={on.newRequest ? nothing : undefined} onOpenFolder={on.open ? nothing : undefined} refused={on.refused} />);
}
export function doneCard(x: ThreadInfo) { return renderToStaticMarkup(<DesktopDone x={x} subscribe={() => () => {}} opens={0} />); }
export type { Event };
export function examples(draft: DesktopDraft | null) { return renderToStaticMarkup(<DesktopExamples draft={draft} disabled={false} pick={() => {}} />); }
// DesktopExamples has no hooks, so calling it yields its element tree. Return the
// example buttons' click handlers without a browser.
export function exampleClicks(draft: DesktopDraft, pick: (text: string) => void): Array<() => void> {
  const clicks: Array<() => void> = [];
  const walk = (node: ReactNode) => {
    if (Array.isArray(node)) return node.forEach(walk);
    if (!node || typeof node !== "object") return;
    const element = node as ReactElement<{ onClick?: () => void; children?: ReactNode }>;
    if (element.type === "button" && element.props.onClick) clicks.push(element.props.onClick);
    walk(element.props.children);
  };
  walk(DesktopExamples({ draft, disabled: false, pick }));
  return clicks;
}

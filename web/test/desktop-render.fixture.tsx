import { renderToStaticMarkup } from "react-dom/server";
import { DesktopHome } from "../src/DesktopHome";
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

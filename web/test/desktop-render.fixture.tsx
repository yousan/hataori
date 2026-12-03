import { renderToStaticMarkup } from "react-dom/server";
import { DesktopHome } from "../src/DesktopHome";
import { WorkSummary } from "../src/WorkSummary";
import type { ThreadInfo } from "../src/api";

export function home() { return renderToStaticMarkup(<DesktopHome />); }
export function summary(x: ThreadInfo) { return renderToStaticMarkup(<WorkSummary x={x} requests={[]} />); }

export function work(x: ThreadInfo, offline?: boolean) { return renderToStaticMarkup(<WorkSummary x={x} requests={[]} offline={offline} />); }
export function workWithRequest(x: ThreadInfo) { return renderToStaticMarkup(<WorkSummary x={x} requests={[{ id: "r1", approval: false, text: "Which branch?", choices: [], multi: false }]} />); }
export { bindDesktopTask, forgetDesktopTasks } from "../src/desktop-work";

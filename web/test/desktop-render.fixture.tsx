import { renderToStaticMarkup } from "react-dom/server";
import { DesktopHome } from "../src/DesktopHome";
import { WorkSummary } from "../src/WorkSummary";
import type { ThreadInfo } from "../src/api";

export function home() { return renderToStaticMarkup(<DesktopHome />); }
export function summary(x: ThreadInfo) { return renderToStaticMarkup(<WorkSummary x={x} requests={[]} />); }

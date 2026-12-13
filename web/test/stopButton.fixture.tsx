import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Event, ThreadInfo } from "../src/api";
import { StopButton } from "../src/StopButton";

// mount renders the real StopButton into container, as one ThreadPane
// does: show renders it again for another thread or state, as the narrow
// layout's one pane does when it moves to another thread.
export function mount(container: unknown, subscribe: (f: (e: Event) => void) => () => void) {
  const root = createRoot(container as Element);
  return {
    show(x: ThreadInfo) {
      flushSync(() => root.render(<StopButton x={x} subscribe={subscribe} opens={0} />));
    },
    unmount() {
      root.unmount();
    },
  };
}

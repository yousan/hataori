import type { PluginViewLease } from "./pluginViewLease";
import type { PluginView } from "./pluginViews";

// One discovery poller per session/revision. A refused caller must not keep
// issuing owner-only reads; a new session creates a fresh poller instead.
export function pollPluginViews(lease: PluginViewLease<PluginView[]>, read: (signal: AbortSignal) => Promise<PluginView[]>, isRefused: (error: unknown) => boolean): () => void {
  let stopped = false;
  const poll = () => {
    if (stopped) return;
    void lease.load(read, (error) => {
      if (!isRefused(error)) return false;
      stopped = true;
      clearInterval(timer);
      return true;
    });
  };
  const timer = setInterval(poll, 5000);
  poll();
  return () => { stopped = true; clearInterval(timer); lease.clear(); };
}

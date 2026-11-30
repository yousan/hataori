export interface DesktopDraft {
  key: string;
  text: string;
  folder: string;
  repository: string;
  thread?: number;
}
export interface DesktopReply {
  draft?: DesktopDraft;
  folder?: string;
  cancelled?: boolean;
  status?: "started" | "needs_agent" | "execution_unavailable" | "refresh_agent";
}

// StrictMode may mount twice while the first IPC is pending. Share only this
// initial read; mutations and later explicit reads are never replayed/cached.
let initialDraft: Promise<DesktopReply> | undefined;
export function loadDesktopDraft(): Promise<DesktopReply> {
  initialDraft ??= desktopRequest({ action: "load" }).catch(error => { initialDraft = undefined; throw error; });
  return initialDraft;
}
export type DesktopRequest = { action: "load" | "new" | "choose-folder" } |
  { action: "start"; key: string } |
  { action: "save"; key: string; text: string; folder: string; repository: string };

export async function desktopRequest(request: DesktopRequest): Promise<DesktopReply> {
  const bridge = window.hataoriNative;
  if (location.origin !== "hataori-desktop://instance" || !bridge?.desktop) throw new Error("Private desktop unavailable");
  const reply = await bridge.desktop(request) as DesktopReply;
  if (!reply || typeof reply !== "object") throw new Error("Invalid desktop reply");
  if (reply.draft) {
    const d = reply.draft;
    if (!/^[0-9a-f]{32}$/u.test(d.key) || typeof d.text !== "string" || d.text.length > 32768 || typeof d.repository !== "string" || typeof d.folder !== "string" || d.folder !== "" && !/^[0-9a-f]{32}$/u.test(d.folder) || d.thread !== undefined && (!Number.isSafeInteger(d.thread) || d.thread < 1)) throw new Error("Invalid desktop draft");
  }
  return reply;
}

// Only draft metadata is coalesced. There is one in-flight save and one latest
// pending value. A failure drops the pending save; execution is never queued,
// retried, or inferred from a successful save.
export class DesktopDraftWriter {
  private pending?: DesktopDraft;
  private running?: Promise<void>;
  private readonly request: (request: DesktopRequest) => Promise<DesktopReply>;
  constructor(request: (request: DesktopRequest) => Promise<DesktopReply>) { this.request = request; }
  save(draft: DesktopDraft): Promise<void> {
    this.pending = { ...draft };
    if (this.running) return this.running;
    this.running = this.write().finally(() => { this.running = undefined; });
    return this.running;
  }
  private async write() {
    try {
      while (this.pending) {
        const d = this.pending; this.pending = undefined;
        await this.request({ action: "save", key: d.key, text: d.text, folder: d.folder, repository: d.repository });
      }
    } catch (error) { this.pending = undefined; throw error; }
  }
}

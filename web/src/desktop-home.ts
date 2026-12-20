import type { Key } from "./catalog";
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
  opened?: boolean;
  status?: "started" | "needs_agent" | "execution_unavailable";
}

// StrictMode may mount twice while the first IPC is pending. Share only this
// initial read; mutations and later explicit reads are never replayed/cached.
let initialDraft: Promise<DesktopReply> | undefined;
export function loadDesktopDraft(): Promise<DesktopReply> {
  initialDraft ??= desktopRequest({ action: "load" }).catch(error => { initialDraft = undefined; throw error; });
  return initialDraft;
}

// App also stays mounted when the composer is visible. Use its existing
// history notification so a second accepted task selects that new thread.
export function openDesktopThread(thread: number | undefined) {
  if (thread === undefined) return;
  if (!Number.isSafeInteger(thread) || thread < 1) throw new Error("Invalid desktop task");
  const state = { ...history.state, hataoriThread: thread };
  delete state.hataoriHost;
  history.replaceState(state, "");
  window.dispatchEvent(new PopStateEvent("popstate", { state: history.state }));
}

// Keep every accepted edit within both the Go UTF-8 limit and the bounded JSON
// envelope (including escaped controls), without splitting a Unicode scalar.
export function desktopText(input: string): string {
  const encoder = new TextEncoder();
  let bytes = 0, wire = 0, units = 0;
  for (const scalar of input) {
    const point = scalar.codePointAt(0)!;
    if (point === 0 || point >= 0xd800 && point <= 0xdfff) break;
    const b = encoder.encode(scalar).length;
    // Go's default json.Marshal additionally escapes HTML and JS separators.
    // This must fit the persisted record, as well as the IPC request body.
    const w = /[<>&\u2028\u2029]/u.test(scalar) ? 6 : encoder.encode(JSON.stringify(scalar)).length - 2;
    if (bytes + b > 32768 || wire + w > 48000) break;
    bytes += b; wire += w; units += scalar.length;
  }
  return input.slice(0, units);
}
export type DesktopRequest = { action: "load" | "new" | "choose-folder" } |
  { action: "start"; key: string } |
  { action: "save"; key: string; text: string; folder: string; repository: string } |
  { action: "open-folder"; thread: number };

// openDesktopFolder asks the app to open the folder of task thread in the
// system's file manager. The page names only the task; the app resolves the
// folder from its own records, checks that it is still the one it recorded and
// refuses (the promise rejects) for any other task. No path comes back.
export async function openDesktopFolder(thread: number): Promise<void> {
  if (!Number.isSafeInteger(thread) || thread < 1) throw new Error("Invalid desktop task");
  const r = await desktopRequest({ action: "open-folder", thread });
  if (r.opened !== true) throw new Error("The folder was not opened");
}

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
  async flush(latest: () => DesktopDraft | null, action?: Promise<void>): Promise<void> {
    await action; // an accepted folder/result must reach the synchronous ref first
    const draft = latest();
    if (draft && !draft.thread) await this.save(draft);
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

// Example requests. Each fills the editable request text and does nothing else:
// no submit, agent, service, file inspection, access grant or folder choice.
// Text comes from the catalogue; two are everyday requests, two are for developers.
export const desktopExamples: ReadonlyArray<{ id: string; title: Key; text: Key }> = [
  { id: "trip", title: "desktop.example.tripTitle", text: "desktop.example.tripText" },
  { id: "photos", title: "desktop.example.photosTitle", text: "desktop.example.photosText" },
  { id: "explain", title: "desktop.example.explainTitle", text: "desktop.example.explainText" },
  { id: "test", title: "desktop.example.testTitle", text: "desktop.example.testText" },
];

// The examples are offered only on a genuinely empty request: not once the
// person has typed anything, and not for a request that already became a thread.
export function desktopExamplesVisible(draft: DesktopDraft | null): boolean {
  return draft !== null && !draft.thread && draft.text.trim() === "";
}

// Returns the same draft object when it is not empty, so a retained or edited
// request is never silently overwritten.
export function applyDesktopExample(draft: DesktopDraft, text: string): DesktopDraft {
  if (!desktopExamplesVisible(draft)) return draft;
  return { ...draft, text: desktopText(text) };
}

import { useSyncExternalStore } from "react";
import type { ThreadInfo } from "./api";

// The folder a native task was started with, as the draft records it: the
// opaque folder key chosen for it (empty: the app's own private workspace). It
// carries no path; the native side owns the folder. The page remembers each
// task it saw started, until it is closed, so a new request does not make the
// earlier task forget its folder.
export type DesktopBinding = ReadonlyMap<number, string>;

let bound: DesktopBinding = new Map();
const listeners = new Set<() => void>();

// bindDesktopTask publishes the draft's binding. The snapshot changes only
// when a value does, so typing in a new draft does not redraw a task view.
export function bindDesktopTask(thread: number | undefined, folder: string) {
  if (thread === undefined || bound.get(thread) === folder) return;
  bound = new Map(bound).set(thread, folder);
  for (const f of listeners) f();
}

// forgetDesktopTasks drops every binding, when the native view closes.
export function forgetDesktopTasks() {
  if (bound.size === 0) return;
  bound = new Map();
  for (const f of listeners) f();
}

const subscribe = (f: () => void) => {
  listeners.add(f);
  return () => listeners.delete(f);
};
const snapshot = () => bound;

export function useDesktopBinding(): DesktopBinding {
  return useSyncExternalStore(subscribe, snapshot, snapshot);
}

// FolderIdentity is what may be said about a task's working folder.
// localScope is the scope of the tasks this app starts.
const localScope = "desktop.local";

export type FolderIdentity =
  | { kind: "repository"; text: string } // the task's own repository, as text only
  | { kind: "chosen"; id: string } // a folder the person chose: only its opaque key's start
  | { kind: "managed" } // the app's private workspace for the task
  | { kind: "unknown" };

// folderIdentity says only what the task's own record or the binding for this
// very thread proves. A binding for another thread, or none, says nothing:
// no path is shown or guessed, and no URL is turned into a directory.
export function folderIdentity(x: Pick<ThreadInfo, "id" | "repo" | "scope">, binding: DesktopBinding): FolderIdentity {
  if (x.repo) return { kind: "repository", text: repositoryName(x.repo) };
  // The draft records only this app's own tasks: a thread of another scope
  // that has the same number is not that task.
  if (x.scope !== localScope) return { kind: "unknown" };
  const folder = binding.get(x.id);
  if (folder === undefined) return { kind: "unknown" };
  if (folder === "") return { kind: "managed" };
  if (/^[0-9a-f]{32}$/u.test(folder)) return { kind: "chosen", id: folder.slice(0, 8) };
  return { kind: "unknown" };
}

// repositoryName is the repository as a person can recognise it, without what
// should not sit on a screen that may be shared: a sign-in, a query or a
// fragment. What is not an http(s), ssh or git address is not shown at all.
export function repositoryName(repo: string): string {
  try {
    const u = new URL(repo);
    if (!["https:", "http:", "ssh:", "git:"].includes(u.protocol) || !u.hostname) return "";
    return u.hostname + u.pathname.replace(/\/+$/u, "");
  } catch {
    return "";
  }
}

// isNativeDesktop is true in the native app's page, and only there.
export function isNativeDesktop(): boolean {
  return typeof location !== "undefined" && location.origin === "hataori-desktop://instance";
}

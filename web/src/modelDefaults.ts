import { authorized } from "./session";
import { actCheck } from "./attach";

export interface ModelDefaultField {
  stored: string;
  configured: string;
  requested: string;
  source: string;
  stale: boolean;
}

export interface ModelDefaultView {
  target: { kind: "ordinary-default"; scope: string };
  agent: string;
  model: ModelDefaultField;
  effort: ModelDefaultField;
  resolved_model: string;
  resolved_effort: string;
  compatibility: "supported" | "unsupported" | "unknown";
  reason?: string;
  version: string;
  applicability: string;
}

export interface ModelDefaultChange {
  target: ModelDefaultView["target"];
  model?: string;
  effort?: string;
  version: string;
  key: string;
}

export type ModelDefaultResult = { ok: true; view: ModelDefaultView } | { ok: false; status: number };
const path = "/api/model-defaults";

export async function readModelDefaults(scope: string): Promise<ModelDefaultResult> {
  try {
    const response = await fetch(`${path}?scope=${encodeURIComponent(scope)}`, authorized());
    if (!response.ok) return { ok: false, status: response.status };
    return { ok: true, view: await response.json() as ModelDefaultView };
  } catch { return { ok: false, status: 0 }; }
}

// A proof challenge retries the identical request/key once. Other failures
// never generate a replacement key or silently resubmit against a new version.
export async function saveModelDefaults(change: ModelDefaultChange): Promise<ModelDefaultResult> {
  const post = () => fetch(path, authorized({ method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(change) }));
  try {
    let response = await post();
    if (response.status === 428) {
      if (await actCheck()) return { ok: false, status: 428 };
      response = await post();
    }
    if (!response.ok) return { ok: false, status: response.status };
    return { ok: true, view: await response.json() as ModelDefaultView };
  } catch { return { ok: false, status: 0 }; }
}

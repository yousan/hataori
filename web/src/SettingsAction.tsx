import { useEffect, useState, type ReactNode } from "react";
import { t } from "./catalog";

// Existing read operations determine availability. No browser role flag grants
// an action; its original server checks still run again on every operation.
export function SettingsAction({ check, children }: { check: () => Promise<unknown>; children: ReactNode }) {
  const [state, setState] = useState<"loading" | "allowed" | "failed">("loading");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let closed = false;
    setState("loading");
    void check().then(() => { if (!closed) setState("allowed"); }, () => { if (!closed) setState("failed"); });
    return () => { closed = true; };
  }, [check, attempt]);
  if (state === "loading") return <p>{t("settings.checking")}</p>;
  if (state === "failed") return <div data-settings-action-unavailable=""><p role="status">{t("settings.actionUnavailable")}</p><button type="button" data-settings-action-retry="" onClick={() => setAttempt(n => n + 1)}>{t("settings.retry")}</button></div>;
  return children;
}

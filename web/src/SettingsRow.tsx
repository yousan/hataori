import type { ReactNode } from "react";

// Share the label width across preferences, observations and supported actions.
export function SettingsRow({ label, children }: { label: ReactNode; children: ReactNode }) {
  return <div className="settings-row"><div className="settings-label">{label}</div><div className="settings-value">{children}</div></div>;
}

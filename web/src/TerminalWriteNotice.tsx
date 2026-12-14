import { t } from "./catalog";
import type { TerminalWriteNoticeState } from "./terminal-write-notice";
import "./terminalWriteNotice.css";

// Presentation only: the caller owns retained state and dismissal.
export function TerminalWriteNotice({ pending, onDismiss }: {
  pending: TerminalWriteNoticeState["pending"];
  onDismiss: () => void;
}) {
  if (pending === null) return null;
  return (
    <div className="terminal-write-notice" role="alert" aria-atomic="true">
      <p>{t("terminalWriteNotice.warning")}</p>
      <pre className="terminal-write-notice-details">{pending}</pre>
      <button type="button" onClick={onDismiss}>{t("terminalWriteNotice.dismiss")}</button>
    </div>
  );
}

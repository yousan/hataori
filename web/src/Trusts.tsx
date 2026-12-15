import { useRef, useState } from "react";
import { trusts, type TrustedFile } from "./api";
import { t } from "./catalog";
import { when } from "./format";
import { TrustWithdrawal } from "./TrustWithdrawal";

// Trusts is the button that opens the files the owner trusted from a
// blocked start (#590): each with its scope, repository, who trusted it
// and when. Withdrawal requires a separate authorized exact-record read,
// explicit confirmation and actual removal read-back.
export function Trusts() {
  const dialog = useRef<HTMLDialogElement>(null);
  const [list, setList] = useState<TrustedFile[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [removed, setRemoved] = useState<TrustedFile | null>(null);

  const open = () => {
    setList(null);
    setFailed(false);
    setRemoved(null);
    dialog.current?.showModal();
    trusts().then(setList, () => setFailed(true));
  };

  return (
    <>
      <button type="button" className="passkeys-open" data-tool="trusts" onClick={open}>
        {t("trusts.list")}
      </button>
      <dialog ref={dialog} className="passkeys trusts" aria-label={t("trusts.title")}>
        <h2>{t("trusts.title")}</h2>
        {failed ? (
          <p className="passkey-error">{t("trusts.failed")}</p>
        ) : list === null ? (
          <p className="muted">{t("trusts.loading")}</p>
        ) : list.length === 0 ? (
          <p className="none" data-trusts="none">
            {t("trusts.none")}
          </p>
        ) : (
          <ul>
            {list.map((x) => (
              <li key={x.id} data-trust-id={x.id}>
                <span>{t("trusts.file", { file: x.file, repo: x.repo })}</span>
                <span className="muted">{t("trusts.by", { n: x.id, scope: x.scope, by: x.by, time: when(x.at) })}</span>
                <TrustWithdrawal record={x} onRemoved={record => { setList(old => old?.filter(x => x.id !== record.id) ?? null); setRemoved(record); }} />
              </li>
            ))}
          </ul>
        )}
        <p className="muted">{t("trusts.withdraw")}</p>
        <p className="muted">{t("trustWithdrawal.note")}</p>
        {removed && <p role="status" data-trust-withdrawal-saved>{t("trustWithdrawal.saved", { file: removed.file, scope: removed.scope })}</p>}
        <div className="passkeys-actions">
          <button type="button" data-trusts="close" onClick={() => dialog.current?.close()}>
            {t("passkey.close")}
          </button>
        </div>
      </dialog>
    </>
  );
}

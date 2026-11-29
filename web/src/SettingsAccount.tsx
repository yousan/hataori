import type { Me } from "./api";
import { t } from "./catalog";
import { Passkeys } from "./Passkeys";

// Reuse the existing own-person ceremony and refusal UI. Never store session
// information as a preference or guess identity from cached browser choices.
export function SettingsAccount({ me, signedOut }: { me: Me | null; signedOut: boolean }) {
  return <fieldset data-settings-account="">
    <legend>{t("settings.account")}</legend>
    {signedOut ? <p>{t("app.signedOut")}</p> : !me ? <p>{t("settings.identityUnknown")}</p> : <>
      <dl><dt>{t("settings.person")}</dt><dd>{me.person}</dd>
        <dt>{t("settings.method")}</dt><dd>{t(me.passkey ? "tree.byPasskey" : me.way === "local" ? "tree.byLocalLink" : "tree.byLink")}</dd></dl>
      <Passkeys key={me.person} />
    </>}
  </fieldset>;
}

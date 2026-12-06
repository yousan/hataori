import type { Me } from "./api";
import { t } from "./catalog";
import { Passkeys } from "./Passkeys";
import { listPasskeys } from "./passkeys";
import { SettingsAction } from "./SettingsAction";
import { accountMethod } from "./accountMethod";

// Reuse the existing own-person ceremony and refusal UI. Never store session
// information as a preference or guess identity from cached browser choices.
export function SettingsAccount({ me, signedOut }: { me: Me | null; signedOut: boolean }) {
  return <fieldset data-settings-account="">
    <legend>{t("settings.account")}</legend>
    {signedOut ? <p>{t("app.signedOut")}</p> : !me ? <p>{t("settings.identityUnknown")}</p> : <>
      <dl><dt>{t("settings.person")}</dt><dd>{me.person}</dd>
        <dt>{t("settings.method")}</dt><dd data-sign-in-method={accountMethod(me)}>{t(accountMethod(me))}</dd></dl>
      <SettingsAction key={me.person} check={listPasskeys}><Passkeys /></SettingsAction>
    </>}
  </fieldset>;
}

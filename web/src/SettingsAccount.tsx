import type { Me } from "./api";
import { t } from "./catalog";
import { Passkeys } from "./Passkeys";
import { listPasskeys } from "./passkeys";
import { SettingsAction } from "./SettingsAction";
import { accountMethod } from "./accountMethod";
import { SettingsRow } from "./SettingsRow";

// Reuse the existing own-person ceremony and refusal UI. Never store session
// information as a preference or guess identity from cached browser choices.
export function SettingsAccount({ me, signedOut }: { me: Me | null; signedOut: boolean }) {
  return <section data-settings-account="">
    {signedOut ? <p>{t("app.signedOut")}</p> : !me ? <p>{t("settings.identityUnknown")}</p> : <>
      <SettingsRow label={t("settings.person")}>{me.person}</SettingsRow>
      <SettingsRow label={t("settings.method")}><span data-sign-in-method={accountMethod(me)}>{t(accountMethod(me))}</span></SettingsRow>
      <SettingsRow label={t("passkey.title")}><SettingsAction key={me.person} check={listPasskeys}><Passkeys /></SettingsAction></SettingsRow>
    </>}
  </section>;
}

import type { Me } from "./api";
import type { Key } from "./catalog";

export function accountMethod(me: Me): Key {
  if (me.way === "native") return "settings.byNative";
  if (me.way !== "web" && me.way !== "local") return "settings.methodUnknown";
  return me.passkey ? "tree.byPasskey" : me.way === "local" ? "tree.byLocalLink" : "tree.byLink";
}

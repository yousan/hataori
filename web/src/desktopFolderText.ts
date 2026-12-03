import { t } from "./catalog";
import type { FolderIdentity } from "./desktop-work";

// folderLine says which folder a task works in, in words.
export function folderLine(f: FolderIdentity): string {
  switch (f.kind) {
    case "repository":
      return f.text ? t("desktop.work.folderRepository", { repo: f.text }) : t("desktop.work.folderRepositoryHidden");
    case "chosen":
      return t("desktop.work.folderChosen", { id: f.id });
    case "managed":
      return t("desktop.work.folderManaged");
    default:
      return t("desktop.work.folderUnknown");
  }
}

import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { lang, t } from "./catalog";
import { adoptSession } from "./session";
import { DesktopHome } from "./DesktopHome";
import "./styles.css";

document.documentElement.lang = lang;
document.title = t("app.title");

// The session first: everything the page shows asks the server with it.
adoptSession().finally(async () => {
  const root = document.getElementById("root");
  if (root) {
    createRoot(root).render(
      <StrictMode>
        {location.origin === "hataori-desktop://instance" ? <DesktopHome /> : <App />}
      </StrictMode>,
    );
  }
});

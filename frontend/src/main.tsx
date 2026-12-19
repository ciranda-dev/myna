// SPDX-License-Identifier: AGPL-3.0-only

import React from "react";
import ReactDOM from "react-dom/client";
import App from "@/App";
import { movePrefs } from "@/lib/prefs";
import { startLanguage } from "@/i18n/index";
import "@/styles/tokens.css";
import "@/styles/base.css";
import "@/styles/shell.css";
import "@/styles/posts.css";
import "@/styles/compose.css";
import "@/styles/settings.css";
import "@/styles/overlays.css";
import "@/styles/welcome.css";
import "@/styles/batch.css";
import "@/styles/palette.css";
import "@/styles/scenes.css";
import "@/styles/devices.css";
import "@/styles/stats.css";
import "@/styles/lock.css";

// a binding call cancelled on purpose (a closed dialog) rejects later with "context canceled"
window.addEventListener("unhandledrejection", (e) => {
  if (e.reason?.name === "CancelledRejectionError") e.preventDefault();
});

movePrefs();
startLanguage();

ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);

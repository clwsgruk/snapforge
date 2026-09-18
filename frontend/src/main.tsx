import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import MonitorApp from "@monitor/app/monitor-app";
import "@canonical/styles";

import "@monitor/styles.css";

const root = document.getElementById("root");

if (!root) throw new Error("Application root is missing");

createRoot(root).render(
  <StrictMode>
    <MonitorApp />
  </StrictMode>,
);

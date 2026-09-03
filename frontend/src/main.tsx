import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import DashboardPage from "@monitor/views/dashboard/dashboard-page";
import "@canonical/styles";

import "@monitor/styles.css";

const root = document.getElementById("root");
if (!root) throw new Error("Application root is missing");

createRoot(root).render(
  <StrictMode>
    <DashboardPage />
  </StrictMode>,
);

import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App.tsx";
import { isCompanionPanelView } from "./bridge/desktopBridge.ts";
import "./index.css";
import { PetCompanionPanelApp } from "./panel/PetCompanionPanelApp.tsx";

const rootEl = document.getElementById("root");
if (!rootEl) {
	throw new Error("Root element #root not found");
}

const companionPanelMode = isCompanionPanelView();

createRoot(rootEl).render(
	<StrictMode>{companionPanelMode ? <PetCompanionPanelApp /> : <App />}</StrictMode>,
);

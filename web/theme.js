/** Explicit system/light/dark theme preference, persisted per device. */

import { t } from "./i18n.js";

const STORAGE_KEY = "openbyte-theme";
const MODES = new Set(["system", "light", "dark"]);
let currentMode = storedMode();

function storedMode() {
  try {
    const value = localStorage.getItem(STORAGE_KEY);
    return value === "light" || value === "dark" ? value : "system";
  } catch {
    return "system";
  }
}

function persistMode(mode) {
  try {
    if (mode === "system") {
      localStorage.removeItem(STORAGE_KEY);
    } else {
      localStorage.setItem(STORAGE_KEY, mode);
    }
  } catch {
    // Storage unavailable (private browsing): theme still applies this page.
  }
}

function applyMode(mode) {
  const root = document.documentElement;
  if (mode === "light" || mode === "dark") {
    root.dataset.theme = mode;
  } else {
    delete root.dataset.theme;
  }
}

export function wireThemeOptions(panel) {
  const controls = [...panel.querySelectorAll('input[name="themeMode"]')];
  if (controls.length === 0) return;

  const systemLight = matchMedia("(prefers-color-scheme: light)");
  const label = panel.querySelector("#effectiveTheme");
  function describeMode() {
    if (!label) return;
    const system = t(systemLight.matches ? "theme.light" : "theme.dark");
    label.textContent = currentMode === "system"
      ? t("theme.resolved", { mode: system })
      : t("theme." + currentMode);
  }
  systemLight.addEventListener("change", describeMode);
  describeMode();

  globalThis.addEventListener("storage", (event) => {
    if (event.key !== null && event.key !== STORAGE_KEY) return;
    currentMode = storedMode();
    applyMode(currentMode);
    describeMode();
    for (const control of controls) control.checked = control.value === currentMode;
  });

  for (const control of controls) {
    control.checked = control.value === currentMode;
    control.addEventListener("change", () => {
      if (!control.checked || !MODES.has(control.value)) return;
      currentMode = control.value;
      persistMode(currentMode);
      applyMode(currentMode);
      describeMode();
    });
  }
}

applyMode(currentMode);

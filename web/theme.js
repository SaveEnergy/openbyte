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

const THEME_COLORS = {
  aligned: { light: "#f9fafc", dark: "#0e1219" },
  legal: { light: "#f6f8fb", dark: "#0a0a0f" },
};

const systemLight = globalThis.matchMedia?.("(prefers-color-scheme: light)") ?? null;

function effectiveTheme(mode) {
  if (mode === "light" || mode === "dark") return mode;
  return systemLight?.matches ? "light" : "dark";
}

function syncThemeColor(mode) {
  const meta = document.querySelector('meta[name="theme-color"]');
  if (!meta) return;
  const surface = document.body?.classList.contains("legal-view")
    ? THEME_COLORS.legal
    : THEME_COLORS.aligned;
  meta.setAttribute("content", surface[effectiveTheme(mode)]);
}

function applyMode(mode) {
  const root = document.documentElement;
  if (mode === "light" || mode === "dark") {
    root.dataset.theme = mode;
  } else {
    delete root.dataset.theme;
  }
  syncThemeColor(mode);
}

systemLight?.addEventListener("change", () => {
  if (currentMode === "system") syncThemeColor(currentMode);
});

export function wireThemeOptions(panel) {
  const controls = [...panel.querySelectorAll('input[name="themeMode"]')];
  if (controls.length === 0) return;

  const label = panel.querySelector("#effectiveTheme");
  function describeMode() {
    if (!label) return;
    const system = t(systemLight?.matches ? "theme.light" : "theme.dark");
    label.textContent = currentMode === "system"
      ? t("theme.resolved", { mode: system })
      : t("theme." + currentMode);
  }
  systemLight?.addEventListener("change", describeMode);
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

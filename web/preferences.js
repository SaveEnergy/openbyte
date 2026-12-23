/** Shared disclosure behavior and device-storage preferences. */

import "./branding.js";
import "./i18n.js";

const HISTORY_KEY = "openbyte-history";
const HISTORY_ENABLED_KEY = "openbyte-history-enabled";
export const HISTORY_PREFERENCE_EVENT = "openbyte:history-preference";

export function isHistoryEnabled() {
  try {
    return localStorage.getItem(HISTORY_ENABLED_KEY) === "true";
  } catch {
    return false;
  }
}

function clearStoredHistory() {
  try {
    localStorage.removeItem(HISTORY_KEY);
  } catch {
    // Storage unavailable: there is nothing useful to clear.
  }
}

function setHistoryEnabled(enabled) {
  try {
    if (enabled) {
      localStorage.setItem(HISTORY_ENABLED_KEY, "true");
    } else {
      localStorage.removeItem(HISTORY_ENABLED_KEY);
      localStorage.removeItem(HISTORY_KEY);
    }
    return true;
  } catch {
    return false;
  }
}

function wireDisclosure(menu) {
  const trigger = menu.querySelector("summary");
  let pointerDownInside = false;

  menu.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || !menu.open) return;
    event.preventDefault();
    menu.open = false;
    trigger?.focus();
  });

  menu.addEventListener(
    "pointerdown",
    () => {
      pointerDownInside = true;
    },
    { capture: true },
  );

  menu.addEventListener("focusout", () => {
    // WebKit may clear focus before completing an in-panel label click.
    const fromPointer = pointerDownInside;
    setTimeout(() => {
      if (!fromPointer && !menu.contains(document.activeElement)) {
        menu.open = false;
      }
    });
  });

  const endPointerInteraction = () => {
    pointerDownInside = false;
  };
  document.addEventListener("pointerup", endPointerInteraction);
  document.addEventListener("pointercancel", endPointerInteraction);

  document.addEventListener("pointerdown", (event) => {
    if (menu.open && !menu.contains(event.target)) menu.open = false;
  });
}

function wireHistoryPreference(control) {
  control.checked = isHistoryEnabled();
  if (!control.checked) clearStoredHistory();

  globalThis.addEventListener("storage", (event) => {
    if (event.key !== null && event.key !== HISTORY_ENABLED_KEY && event.key !== HISTORY_KEY) return;
    control.checked = isHistoryEnabled();
    document.dispatchEvent(new Event(HISTORY_PREFERENCE_EVENT));
  });

  control.addEventListener("change", () => {
    if (!setHistoryEnabled(control.checked)) control.checked = false;
    document.dispatchEvent(new Event(HISTORY_PREFERENCE_EVENT));
  });
}

function init() {
  const menu = document.getElementById("preferencesMenu");
  if (menu) wireDisclosure(menu);

  const historyControl = document.getElementById("historyPreference");
  if (historyControl) wireHistoryPreference(historyControl);
}

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", init, { once: true });
} else {
  init();
}

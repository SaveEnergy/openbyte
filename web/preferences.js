/** Shared Preferences dialog for the speed test, shared results and privacy. */

import "./branding.js";
import { localizeDocument, t } from "./i18n.js";
import { wireThemeOptions } from "./theme.js";
import {
  HISTORY_ENABLED_KEY, HISTORY_KEY, HISTORY_UPDATED, MAX_STORED_ENTRIES,
  isHistoryEnabled, loadHistory,
} from "./history-store.js";

export const HISTORY_PREFERENCE_EVENT = "openbyte:history-preference";

function populate(panel) {
  // The markup is fixed. Translated text and saved counts use textContent.
  panel.innerHTML = `
    <div class="preferences-bar">
      <h2 class="preferences-title" id="preferencesTitle" data-i18n="preferences.title"></h2>
      <button type="button" class="preferences-close" data-i18n-aria-label="preferences.close">
        <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m6.5 6.5 11 11m0-11-11 11"/></svg>
      </button>
    </div>
    <div class="preferences-body">
      <fieldset class="preference-fieldset">
        <legend class="preference-label">
          <span data-i18n="preferences.appearance"></span>
          <span id="effectiveTheme" aria-live="polite"></span>
        </legend>
        <svg class="theme-art" width="0" height="0" aria-hidden="true">
          <defs>
            <clipPath id="themeSplit"><path d="M65 0h43v74H43z"/></clipPath>
            <g id="themePreview">
              <rect width="108" height="74" fill="var(--preview-bg)"/>
              <text font-size="8.6" font-weight="700" x="8" y="13" fill="currentColor">open<tspan fill="var(--preview-accent)">Byte</tspan></text>
              <path stroke="currentColor" stroke-width="1.6" stroke-linecap="round" d="M92 8h8m-8 4h8M97 7v2m-3 2v2"/>
              <circle cx="54" cy="38" r="18" stroke="var(--preview-accent)" stroke-width="1.6" fill="none"/>
              <text x="54" y="42" text-anchor="middle" fill="currentColor" font-size="11.5" font-weight="650">GO</text>
              <path stroke="currentColor" opacity=".4" stroke-width="2.4" stroke-linecap="round" d="M26 64h34m5 0h16"/>
            </g>
          </defs>
        </svg>
        <div class="theme-options">
          <label class="theme-option">
            <input type="radio" name="themeMode" value="system">
            <span class="theme-option-control">
              <svg class="theme-option-icon" viewBox="0 0 108 74" aria-hidden="true">
                <use href="#themePreview" class="preview-light"/>
                <use href="#themePreview" class="preview-dark" clip-path="url(#themeSplit)"/>
              </svg>
              <span class="theme-option-label" data-i18n="theme.system"></span>
            </span>
          </label>
          <label class="theme-option">
            <input type="radio" name="themeMode" value="light">
            <span class="theme-option-control">
              <svg class="theme-option-icon" viewBox="0 0 108 74" aria-hidden="true">
                <use href="#themePreview" class="preview-light"/>
              </svg>
              <span class="theme-option-label" data-i18n="theme.light"></span>
            </span>
          </label>
          <label class="theme-option">
            <input type="radio" name="themeMode" value="dark">
            <span class="theme-option-control">
              <svg class="theme-option-icon" viewBox="0 0 108 74" aria-hidden="true">
                <use href="#themePreview" class="preview-dark"/>
              </svg>
              <span class="theme-option-label" data-i18n="theme.dark"></span>
            </span>
          </label>
        </div>
      </fieldset>
      <div class="preference-rows">
        <label class="preference-field" for="languageSelect">
          <span class="preference-label" data-i18n="preferences.language"></span>
          <select class="language-select" id="languageSelect">
            <option value="auto"></option>
            <option value="en" lang="en">English</option>
            <option value="de" lang="de">Deutsch</option>
          </select>
        </label>
        <p id="languageNotice" role="status" hidden></p>
        <label class="history-preference" for="historyPreference">
          <span class="history-preference-copy">
            <span class="history-preference-label" id="historyPreferenceLabel" data-i18n="history.remember"></span>
            <span class="history-preference-hint" id="historyPreferenceHint"></span>
          </span>
          <span class="history-switch-control">
            <input class="history-preference-input" id="historyPreference" type="checkbox" role="switch"
              aria-labelledby="historyPreferenceLabel" aria-describedby="historyPreferenceHint">
            <span class="history-switch" aria-hidden="true"></span>
          </span>
        </label>
        <p id="historyNotice" role="status" hidden></p>
      </div>
    </div>
    <div class="history-review" hidden>
      <p id="historyConsequence"></p>
      <div class="history-decisions">
        <button type="button" id="keepHistory" data-i18n="history.keepTests" aria-describedby="historyConsequence"></button>
        <button type="button" id="deleteHistory"></button>
      </div>
    </div>`;
  localizeDocument(panel);
  wireThemeOptions(panel);
}

function init() {
  const panel = document.getElementById("preferencesMenu");
  const trigger = document.querySelector(".preferences-trigger");
  if (!panel || !trigger || panel.childElementCount) return;
  populate(panel);

  const title = panel.querySelector(".preferences-title");
  const body = panel.querySelector(".preferences-body");
  const review = panel.querySelector(".history-review");
  const control = panel.querySelector("#historyPreference");
  const hint = panel.querySelector("#historyPreferenceHint");
  const notice = panel.querySelector("#historyNotice");
  const keep = panel.querySelector("#keepHistory");
  const remove = panel.querySelector("#deleteHistory");
  let pending = null;

  function sync() {
    control.checked = isHistoryEnabled();
    if (!panel.open) return;
    hint.textContent = t(control.checked ? "history.saved" : "history.rememberHint", {
      count: loadHistory().length, limit: MAX_STORED_ENTRIES,
    });
  }

  function showSettings(message = "") {
    pending = null;
    title.textContent = t("preferences.title");
    review.hidden = true;
    body.hidden = false;
    notice.hidden = !message;
    notice.textContent = message;
    sync();
    if (panel.open) {
      control.focus({ preventScroll: true });
      (message ? notice : control).scrollIntoView({ block: "nearest" });
    }
  }

  function requestDeletion(entries) {
    pending = JSON.stringify(entries);
    const count = entries.length;
    title.textContent = t("history.stop");
    const consequence = t(count === 1 ? "history.clearOne" : "history.clearMany", { count });
    const resultVisible = document.querySelector("#resultsState:not(.hidden), #resultView:not(.hidden)");
    panel.querySelector("#historyConsequence").textContent =
      resultVisible ? consequence + " " + t("history.keepResult") : consequence;
    remove.textContent = t(count === 1 ? "history.deleteOne" : "history.deleteMany", { count });
    body.hidden = true;
    review.hidden = false;
    review.scrollTop = 0;
    keep.focus();
  }

  function save(enabled) {
    let error = "";
    try {
      if (enabled) {
        localStorage.setItem(HISTORY_ENABLED_KEY, "true");
      } else {
        localStorage.removeItem(HISTORY_KEY);
        localStorage.removeItem(HISTORY_ENABLED_KEY);
      }
    } catch {
      error = t("history.unavailable");
    }
    showSettings(error);
    document.dispatchEvent(new Event(HISTORY_PREFERENCE_EVENT));
  }

  function historyChanged() {
    // A finished run can replace an older entry without changing the count.
    if (pending !== null && pending !== JSON.stringify(loadHistory())) {
      showSettings(t("history.changed"));
    } else {
      sync();
    }
  }

  function close() {
    panel.close();
    showSettings();
    trigger.focus({ preventScroll: true });
  }

  trigger.addEventListener("click", () => {
    panel.showModal();
    body.scrollTop = 0;
    sync();
  });
  panel.querySelector(".preferences-close").addEventListener("click", close);
  panel.addEventListener("cancel", (event) => {
    event.preventDefault();
    if (pending !== null) showSettings();
    else close();
  });
  panel.addEventListener("click", (event) => {
    if (event.target !== panel) return;
    const rect = panel.getBoundingClientRect();
    if (event.clientX < rect.left || event.clientX >= rect.right ||
        event.clientY < rect.top || event.clientY >= rect.bottom) close();
  });

  control.addEventListener("change", () => {
    if (control.checked) return save(true);
    const entries = loadHistory();
    if (!entries.length) return save(false);
    control.checked = true;
    requestDeletion(entries);
  });
  keep.addEventListener("click", () => showSettings());
  remove.addEventListener("click", () => {
    if (pending === null) return;
    if (pending !== JSON.stringify(loadHistory())) return showSettings(t("history.changed"));
    save(false);
  });

  document.addEventListener(HISTORY_UPDATED, historyChanged);
  globalThis.addEventListener("storage", (event) => {
    if (event.key !== null && event.key !== HISTORY_ENABLED_KEY && event.key !== HISTORY_KEY) return;
    historyChanged();
    document.dispatchEvent(new Event(HISTORY_PREFERENCE_EVENT));
  });
  sync();
  if (!control.checked) {
    try {
      localStorage.removeItem(HISTORY_KEY);
    } catch {
      // Storage may be disabled by the browser.
    }
  }
}

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", init, { once: true });
} else {
  init();
}

/** Optional recent-results history stored locally on this device. */

import { formatDateTime, formatNumber, formatRelativeTime, t } from "./i18n.js";
import { formatLatency, formatSpeedText } from "./presentation.js";
import { isHistoryEnabled } from "./preferences.js";

const STORAGE_KEY = "openbyte-history";
const MAX_STORED_ENTRIES = 10;
const MAX_DISPLAY_ENTRIES = 5;

function isValidEntry(entry) {
  return (
    entry !== null &&
    typeof entry === "object" &&
    Number.isFinite(entry.ts) &&
    Number.isFinite(entry.down) &&
    Number.isFinite(entry.up)
  );
}

function loadHistory() {
  if (!isHistoryEnabled()) return [];
  try {
    const parsed = JSON.parse(localStorage.getItem(STORAGE_KEY) || "[]");
    return Array.isArray(parsed) ? parsed.filter(isValidEntry) : [];
  } catch {
    return [];
  }
}

export function saveHistoryEntry(entry) {
  if (!isHistoryEnabled() || !isValidEntry(entry)) return;
  try {
    const recent = loadHistory();
    const entries = [entry, ...recent].slice(0, MAX_STORED_ENTRIES);
    localStorage.setItem(STORAGE_KEY, JSON.stringify(entries));
    return recent[0];
  } catch {
    // Storage unavailable: history is a convenience, ignore.
  }
}

function formatWhen(ts) {
  const minutes = Math.round((Date.now() - ts) / 60000);
  if (minutes < 1) return t("history.justNow");
  if (minutes < 60) {
    return formatRelativeTime(-minutes, "minute", { numeric: "always" });
  }
  const hours = Math.round(minutes / 60);
  if (hours < 24) {
    return formatRelativeTime(-hours, "hour", { numeric: "always" });
  }
  return formatDateTime(new Date(ts), { dateStyle: "medium" });
}

export function renderHistory(listEl, sectionEl) {
  if (!listEl) return;
  const entries = loadHistory();
  listEl.replaceChildren();
  if (sectionEl) {
    sectionEl.open = false;
    sectionEl.classList.toggle("hidden", entries.length === 0);
  }

  for (const entry of entries.slice(0, MAX_DISPLAY_ENTRIES)) {
    const item = document.createElement("li");
    item.className = "history-item";

    const when = document.createElement("span");
    when.className = "history-when";
    when.textContent = formatWhen(entry.ts);

    const speeds = document.createElement("span");
    speeds.className = "history-speeds";
    speeds.textContent = `↓ ${formatSpeedText(entry.down)}  ↑ ${formatSpeedText(entry.up)}`;

    const meta = document.createElement("span");
    meta.className = "history-meta";
    const formattedLatency = formatLatency(entry.latency);
    const latency = formattedLatency === "-" ? "—" : formattedLatency;
    meta.textContent = entry.grade ? `${latency} · ${entry.grade}` : latency;

    item.append(when, speeds, meta);
    listEl.append(item);
  }
}

// Comparisons are local to this result. Never look up a "previous" run on
// the shared page or include comparison text in the exported measurements.
export function clearComparison(section) {
  for (const note of section?.querySelectorAll(".comparison") ?? []) note.remove();
}

export function renderComparison(section, current, previous) {
  clearComparison(section);
  if (!section || !previous || !isHistoryEnabled()) return;
  const speed = (value) => {
    const sign = value < 0 ? "−" : value > 0 ? "+" : "";
    return sign + formatSpeedText(Math.abs(value));
  };
  const ms = (value) => formatNumber(value, {
    maximumFractionDigits: 1, signDisplay: "exceptZero",
  }) + " ms";
  function note(id, text) {
    const value = section.querySelector("#" + id);
    if (!value) return;
    const label = document.createElement("span");
    label.className = "comparison";
    label.textContent = text;
    (value.closest(".reading") || value).after(label);
  }
  function delta(id, now, last, format) {
    if (Number.isFinite(now) && Number.isFinite(last)) note(id, format(now - last));
  }
  delta("downloadResult", current.downloadResult, previous.down, speed);
  delta("uploadResult", current.uploadResult, previous.up, speed);
  const loaded = Math.max(current.downloadLatency, current.uploadLatency);
  delta("latencyResult", current.latencyResult || null, previous.latency || null, ms);
  delta("loadedLatencyResult", loaded || null, previous.loaded, ms);
  delta("jitterResult", current.jitterResult, previous.jitter, ms);
  if (loaded > 0 && current.latencyResult > 0 && previous.loaded > 0 && previous.latency > 0) {
    delta("latencyChangeResult", loaded - current.latencyResult, previous.loaded - previous.latency, ms);
  }
  if (previous.grade) note("bufferbloatResult", t("history.was", { grade: previous.grade }));
  const caption = document.createElement("p");
  caption.className = "comparison comparison-caption";
  caption.textContent = t("history.compared", { time: formatWhen(previous.ts) });
  section.querySelector(".results-extra")?.after(caption);
}

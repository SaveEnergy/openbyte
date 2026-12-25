/** Shared storage for the recent list and the Preferences deletion review. */

export const HISTORY_ENABLED_KEY = "openbyte-history-enabled";
export const HISTORY_UPDATED = "openbyte:history-updated";
export const HISTORY_KEY = "openbyte-history";
export const MAX_STORED_ENTRIES = 10;

export function isHistoryEnabled() {
  try {
    return localStorage.getItem(HISTORY_ENABLED_KEY) === "true";
  } catch {
    return false;
  }
}

export function isValidEntry(entry) {
  return (
    entry !== null &&
    typeof entry === "object" &&
    Number.isFinite(entry.ts) && Number.isFinite(new Date(entry.ts).getTime()) &&
    Number.isFinite(entry.down) && entry.down >= 0 &&
    Number.isFinite(entry.up) && entry.up >= 0
  );
}

export function loadHistory() {
  if (!isHistoryEnabled()) return [];
  try {
    const parsed = JSON.parse(localStorage.getItem(HISTORY_KEY) || "[]");
    return Array.isArray(parsed) ? parsed.filter(isValidEntry).slice(0, MAX_STORED_ENTRIES) : [];
  } catch {
    return [];
  }
}

export function saveHistory(entries) {
  if (entries.length) localStorage.setItem(HISTORY_KEY, JSON.stringify(entries));
  else localStorage.removeItem(HISTORY_KEY);
  // A test can finish in this tab while Preferences is open.
  document.dispatchEvent(new Event(HISTORY_UPDATED));
}

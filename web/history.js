/** Optional recent-results history stored locally on this device. */

import { formatDateTime, t } from "./i18n.js";
import {
  buildSmoothPath,
  formatLatency,
  formatSpeedText,
  latencyDelta,
  renderSpeed,
  speedDelta,
} from "./presentation.js";
import {
  isHistoryEnabled, isValidEntry, loadHistory, MAX_STORED_ENTRIES, saveHistory,
} from "./history-store.js";
import { elements, state } from "./state.js";
import { computeBufferbloatGrade } from "./utils.js";

function currentEntry() {
  const loaded = Math.max(state.downloadLatency, state.uploadLatency) || null;
  return {
    ts: state.completedAt,
    down: state.downloadResult,
    up: state.uploadResult,
    latency: state.latencyResult,
    loaded,
    jitter: state.jitterResult,
    grade: computeBufferbloatGrade(state.latencyResult, loaded) || "",
  };
}

export function recordRunInHistory() {
  const entry = currentEntry();
  if (!isHistoryEnabled() || !isValidEntry(entry)) return;
  try {
    const entries = [entry, ...loadHistory()].slice(0, MAX_STORED_ENTRIES);
    saveHistory(entries);
  } catch {
    // Storage unavailable: history is a convenience, ignore.
  }
}

function timestamp(entry) {
  return formatDateTime(entry.ts, { dateStyle: "medium", timeStyle: "medium" });
}

function node(tag, className, text) {
  const el = document.createElement(tag);
  el.className = className;
  if (text) el.textContent = text;
  return el;
}

let trendGradientId = 0;

// Plot oldest to newest. Each line starts from a zero baseline and includes
// every saved run, so small fluctuations don't fill the entire chart.
function drawTrend(entries, key, label, comparedTs = null) {
  const ordered = entries.slice().reverse();
  const series = ordered.map((entry) => entry[key]);
  const peak = Math.max(...series) || 1;
  const figure = node("div", "history-trend " + key);
  figure.append(node("span", "trend-label", label));
  const svgNS = "http://www.w3.org/2000/svg";
  const svg = document.createElementNS(svgNS, "svg");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("viewBox", "0 0 160 42");

  const gradId = `trendGrad${++trendGradientId}`;
  const defs = document.createElementNS(svgNS, "defs");
  const grad = document.createElementNS(svgNS, "linearGradient");
  grad.setAttribute("id", gradId);
  grad.setAttribute("x1", "0");
  grad.setAttribute("y1", "0");
  grad.setAttribute("x2", "0");
  grad.setAttribute("y2", "1");
  const topStop = document.createElementNS(svgNS, "stop");
  topStop.setAttribute("offset", "0%");
  topStop.setAttribute("stop-color", "currentColor");
  topStop.setAttribute("stop-opacity", "0.2");
  const bottomStop = document.createElementNS(svgNS, "stop");
  bottomStop.setAttribute("offset", "100%");
  bottomStop.setAttribute("stop-color", "currentColor");
  bottomStop.setAttribute("stop-opacity", "0");
  grad.append(topStop, bottomStop);
  defs.append(grad);
  svg.append(defs);

  const baseline = document.createElementNS(svgNS, "line");
  baseline.setAttribute("class", "trend-baseline");
  baseline.setAttribute("x1", "5");
  baseline.setAttribute("y1", "37");
  baseline.setAttribute("x2", "155");
  baseline.setAttribute("y2", "37");
  svg.append(baseline);

  const points = series.map((value, i) => ({
    x: 5 + (150 * i) / (series.length - 1),
    y: 37 - (32 * value) / peak,
    ts: ordered[i].ts,
  }));

  const pathData = buildSmoothPath(points);
  const fill = document.createElementNS(svgNS, "path");
  fill.setAttribute("class", "trend-fill");
  fill.setAttribute("fill", `url(#${gradId})`);
  fill.setAttribute(
    "d",
    `${pathData}L${points.at(-1).x.toFixed(2)} 37L${points[0].x.toFixed(2)} 37Z`,
  );
  svg.append(fill);

  const line = document.createElementNS(svgNS, "path");
  line.setAttribute("class", "trend-line");
  line.setAttribute("d", pathData);
  svg.append(line);

  for (let i = 0; i < points.length; i++) {
    const { x, y, ts } = points[i];
    const dot = document.createElementNS(svgNS, "circle");
    dot.setAttribute("cx", x.toFixed(2));
    dot.setAttribute("cy", y.toFixed(2));
    const isLatest = i === points.length - 1;
    const isCompared = comparedTs != null && ts === comparedTs;
    dot.setAttribute("r", isLatest || isCompared ? "3.8" : "2.4");
    if (isCompared) dot.setAttribute("class", "trend-compared");
    svg.append(dot);
  }
  figure.append(svg);
  return figure;
}

function changes(now, last) {
  const notes = [];
  function add(id, key, text) {
    if (text) notes.push({ id, label: t(key), text });
  }
  add("downloadResult", "result.download", speedDelta(now.down, last.down));
  add("uploadResult", "result.upload", speedDelta(now.up, last.up));
  function delta(id, key, current, previous, allowZero = false) {
    const valid = (value) => Number.isFinite(value) && (value > 0 || (allowZero && value === 0));
    if (valid(current) && valid(previous)) {
      add(id, key, latencyDelta(current, previous));
    }
  }
  delta("latencyResult", "metric.idleLatency", now.latency, last.latency);
  delta("loadedLatencyResult", "metric.loadedLatency", now.loaded, last.loaded);
  if (now.latency > 0 && last.latency > 0 && now.loaded > 0 && last.loaded > 0) {
    add("latencyChangeResult", "metric.latencyChange", latencyDelta(
      now.loaded - now.latency, last.loaded - last.latency,
    ));
  }
  delta("jitterResult", "metric.jitter", now.jitter, last.jitter, true);
  if (now.grade && last.grade && last.grade !== now.grade) {
    add("bufferbloatResult", "metric.bufferbloat", t("history.was", { grade: last.grade }));
  }
  return notes;
}

// Follow the container query, including when a text-size change stacks the columns.
let sideBySide = false;
function syncHistoryLayout() {
  const { resultsState, historySection } = elements;
  if (!resultsState || !historySection) return;
  const wide = getComputedStyle(resultsState).getPropertyValue("--history-beside").trim() === "1";
  if (wide === sideBySide) return;
  sideBySide = wide;
  if (state.phase !== "results" || state.compareAt == null) return;
  // When the list folds away, keep keyboard focus on the same comparison.
  const returnToPicker = !wide && elements.historyList?.contains(document.activeElement);
  historySection.open = wide;
  if (returnToPicker) document.getElementById("comparisonSelect")?.focus();
}

export function initHistoryLayout() {
  if (elements.resultsState && typeof ResizeObserver === "function") {
    new ResizeObserver(syncHistoryLayout).observe(elements.resultsState);
  }
}

function renderPicker(options, previous) {
  const picker = document.getElementById("comparisonPicker");
  const select = document.getElementById("comparisonSelect");
  const older = document.getElementById("compareOlder");
  const newer = document.getElementById("compareNewer");
  const time = document.getElementById("comparisonTime");
  const status = document.getElementById("comparisonStatus");
  if (!picker || !select || !older || !newer || !time || !status) return;
  picker.hidden = !previous;
  if (!previous) {
    select.replaceChildren();
    time.textContent = status.textContent = "";
    older.onclick = newer.onclick = select.onchange = null;
    return;
  }
  const index = options.indexOf(previous);
  select.replaceChildren(...options.map(entry => new Option(timestamp(entry), String(entry.ts))));
  select.selectedIndex = index;
  // Avoid dropping keyboard focus when an arrow reaches the end of the list.
  if ((index === options.length - 1 && document.activeElement === older) ||
      (index === 0 && document.activeElement === newer)) {
    select.focus({ preventScroll: true });
  }
  older.disabled = index === options.length - 1;
  newer.disabled = index === 0;
  time.textContent = formatDateTime(previous.ts, {
    year: new Date(previous.ts).getFullYear() === new Date(state.completedAt ?? Date.now()).getFullYear() ? undefined : "numeric",
    month: "short", day: "numeric",
    hour: "numeric", minute: "2-digit", second: "2-digit",
  });
  status.textContent = t("history.compared", { time: timestamp(previous) });
  function choose(i) {
    if (!options[i]) return;
    state.compareAt = options[i].ts;
    renderHistory();
  }
  select.onchange = () => choose(select.selectedIndex);
  older.onclick = () => choose(index + 1);
  newer.onclick = () => choose(index - 1);
}

// The list also works before a new test, using the latest stored run.
// Never add these annotations to a shared result or exported image.
function renderComparison(current, previous, live) {
  const section = elements.resultsState;
  for (const note of section?.querySelectorAll(".comparison") ?? []) note.remove();
  const summary = document.getElementById("historySummary");
  summary?.replaceChildren();
  if (!previous) return;

  const notes = changes(current, previous);
  const caption = t("history.compared", { time: timestamp(previous) });
  if (summary) {
    summary.append(node("span", "history-caption", caption));
    const list = node("span", "history-changes", notes.length ? "" : t("history.unchanged"));
    for (const note of notes) list.append(node("span", "", note.label + " " + note.text));
    summary.append(list);
  }
  if (!live || !section || !notes.length) return;
  for (const { id, text } of notes) {
    const value = section.querySelector("#" + id);
    if (!value) continue;
    const target = value.closest(".reading") || value;
    target.after(node("span", "comparison", text));
  }
}

function confirmDeleteEntry(entry) {
  const dialog = document.getElementById("historyDeleteDialog");
  const message = document.getElementById("historyDeleteMessage");
  const cancelBtn = document.getElementById("cancelDeleteItem");
  const confirmBtn = document.getElementById("confirmDeleteItem");
  const promptText = t("history.confirm", { time: timestamp(entry) });
  if (
    !dialog ||
    !message ||
    !cancelBtn ||
    !confirmBtn ||
    typeof dialog.showModal !== "function"
  ) {
    return Promise.resolve(globalThis.confirm(promptText));
  }
  if (dialog.open) return Promise.resolve(false);

  message.textContent = promptText;
  return new Promise((resolve) => {
    const onCancel = () => dialog.close("cancel");
    const onConfirm = () => dialog.close("delete");
    const onBackdrop = (event) => {
      if (event.target === dialog) dialog.close("cancel");
    };
    const onClose = () => {
      cancelBtn.removeEventListener("click", onCancel);
      confirmBtn.removeEventListener("click", onConfirm);
      dialog.removeEventListener("click", onBackdrop);
      resolve(dialog.returnValue === "delete");
    };
    cancelBtn.addEventListener("click", onCancel);
    confirmBtn.addEventListener("click", onConfirm);
    dialog.addEventListener("click", onBackdrop);
    dialog.addEventListener("close", onClose, { once: true });
    dialog.showModal();
    cancelBtn.focus();
  });
}

async function removeTest(entry, index, trigger) {
  if (!(await confirmDeleteEntry(entry))) {
    if (trigger?.isConnected) trigger.focus();
    return;
  }
  // Reread in case a second tab saved another test while the dialog was open.
  const entries = loadHistory();
  const target = entries.findIndex((e) => e.ts === entry.ts);
  if (target < 0) {
    renderHistory();
    return;
  }
  entries.splice(target, 1);
  try {
    saveHistory(entries);
  } catch {
    const status = document.getElementById("historySummary");
    if (status) status.textContent = t("history.deleteFailed");
    return;
  }
  renderHistory();
  const buttons = elements.historyList.querySelectorAll(".history-remove");
  const fallback = state.phase === "results" ? elements.restartBtn : elements.startBtn;
  (buttons[index] || buttons[index - 1] || fallback)?.focus();
}

function historyRow(entry, current, previous, index, live) {
  const item = node("li", "history-item");
  const time = timestamp(entry);
  const canCompare = current.ts !== entry.ts;
  const row = node(canCompare ? "button" : "div", "history-reading");
  if (canCompare) {
    row.type = "button";
    row.setAttribute("aria-pressed", String(entry.ts === previous?.ts));
    row.append(node("span", "visually-hidden", t("history.compare", { time })));
    row.addEventListener("click", () => {
      state.compareAt = entry.ts;
      renderHistory();
      elements.historyList.querySelector('[aria-pressed="true"]')?.focus({ preventScroll: true });
      if (!live || !sideBySide) {
        document.getElementById("historySummary")?.scrollIntoView({ block: "nearest" });
      }
    });
  }
  const when = node("span", "history-when");
  const clock = node("time", "", formatDateTime(entry.ts, { timeStyle: "medium" }));
  clock.dateTime = new Date(entry.ts).toISOString();
  clock.title = time;
  // The comparison button already announces the full date and time.
  if (canCompare) clock.setAttribute("aria-hidden", "true");
  when.append(clock);
  if (!canCompare) {
    when.append(node("span", "history-current", t(live ? "history.current" : "history.latest")));
  }
  const speeds = node("span", "history-speeds");
  speeds.append(
    node("span", "down", "↓ " + formatSpeedText(entry.down)),
    node("span", "up", "↑ " + formatSpeedText(entry.up)),
  );
  const latency = formatLatency(entry.latency);
  const meta = [latency === "-" ? "—" : latency, entry.grade].filter(Boolean).join(" · ");
  row.append(when, speeds, node("span", "history-meta", meta));
  const remove = node("button", "history-remove");
  remove.type = "button";
  remove.setAttribute("aria-label", t("history.remove", { time }));
  const icon = document.getElementById("historyDeleteIcon");
  if (icon) remove.append(icon.content.cloneNode(true));
  remove.addEventListener("click", () => removeTest(entry, index, remove));
  item.append(row, remove);
  return item;
}

function renderDays(list, entries, current, previous, live) {
  const fragment = document.createDocumentFragment();
  const days = new Map();
  entries.forEach((entry, index) => {
    // Both the group and the clock use the browser's local time zone.
    const date = formatDateTime(entry.ts, { dateStyle: "long" });
    let group = days.get(date);
    if (!group) {
      const heading = node("h3", "history-date", date);
      heading.id = "historyDate" + index;
      group = node("ol", "history-list");
      group.setAttribute("aria-labelledby", heading.id);
      days.set(date, group);
      fragment.append(heading, group);
    }
    group.append(historyRow(entry, current, previous, index, live));
  });
  list.replaceChildren(fragment);
}

function renderLastTest(entry) {
  if (!elements.idleHistory) return;
  elements.idleHistory.hidden = !entry;
  renderSpeed(document.getElementById("lastDownload"), entry?.down);
  renderSpeed(document.getElementById("lastUpload"), entry?.up);
  const time = document.getElementById("lastTestTime");
  if (!time) return;
  if (!entry) {
    time.removeAttribute("datetime");
    time.textContent = "";
    return;
  }
  const date = new Date(entry.ts);
  time.dateTime = date.toISOString();
  time.textContent = formatDateTime(date, {
    year: date.getFullYear() === new Date().getFullYear() ? undefined : "numeric",
    month: "short", day: "numeric", hour: "2-digit", minute: "2-digit",
  });
}

export function renderHistory({ collapse = false } = {}) {
  const { historyList: list, historySection: section } = elements;
  if (!list || !section) return;
  const entries = loadHistory();
  renderLastTest(entries[0]);
  // Keep the picker in place while measuring. The new run will occupy one
  // history slot, and only completed runs can supply deltas.
  if (state.isRunning && state.phase !== "results") {
    const options = entries.slice(0, MAX_STORED_ENTRIES - 1);
    const previous = options.find(entry => entry.ts === state.compareAt) || options[0];
    state.compareAt = previous?.ts ?? null;
    renderPicker(options, previous);
    for (const note of elements.testingState?.querySelectorAll(".comparison") ?? []) note.remove();
    return;
  }
  const live = state.phase === "results";
  const summary = section.querySelector("summary");
  if (summary) summary.textContent = t(live ? "history.heading" : "history.all");
  const current = live ? currentEntry() : entries[0];
  const options = entries.filter((entry) => entry.ts !== current.ts);
  // A test completed in another tab must not silently become the baseline.
  const previous = options.find((entry) => entry.ts === state.compareAt)
    || (live ? options.find((entry) => entry.ts < current.ts) : null);
  state.compareAt = previous?.ts ?? null;
  renderPicker(options, live ? previous : null);
  renderComparison(current, previous, live);

  if (collapse) {
    syncHistoryLayout();
    section.open = live && sideBySide && !!previous;
  }
  if (!entries.length) section.open = false;
  section.classList.toggle("hidden", !entries.length);
  const trends = document.getElementById("historyTrends");
  trends?.replaceChildren();
  if (entries.length > 1) {
    trends?.append(
      drawTrend(entries, "down", t("result.download"), previous?.ts ?? null),
      drawTrend(entries, "up", t("result.upload"), previous?.ts ?? null),
    );
  }
  const hint = document.getElementById("historyHint");
  if (hint) hint.textContent = options.length ? t(live ? "history.pickCurrent" : "history.pick") : "";
  renderDays(list, entries, current, previous, live);
}

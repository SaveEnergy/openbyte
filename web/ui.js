/** DOM updates: progress, speed display, state views and feedback. */

import { elements, TEST_CONFIG } from "./state.js";
import { formatNumber, t } from "./i18n.js";
import { positionReadings, renderProgress, renderSpeed } from "./presentation.js";
import { enterResults } from "./ui-results.js";
import { renderHistory } from "./history.js";

function focusStateAction(stateName) {
  const targets = {
    idle: elements.startBtn,
    testing: elements.cancelBtn,
    results: elements.restartBtn,
  };
  const target = targets[stateName];
  if (!target || typeof target.focus !== "function") return;
  requestAnimationFrame(() => {
    if (!target.getClientRects().length) return;
    const actions = stateName === "results" && target.closest(".results-actions");
    if (actions) {
      // Start at the readings if scrolling to the actions would hide them.
      const result = elements.resultsState;
      const top = result.getBoundingClientRect().top;
      if (actions.getBoundingClientRect().bottom - top > window.innerHeight - 8) {
        result.querySelector("h2")?.focus({ preventScroll: true });
        result.scrollIntoView({ block: "start" });
        return;
      }
      if (top < 0) result.scrollIntoView({ block: "start" });
    }
    target.focus({ preventScroll: true });
    (actions || target).scrollIntoView({ block: "nearest" });
  });
}

let successTimer;

/* ---- Live sparkline ---- */

const sparkline = {
  samples: [],
  direction: "download",
  canvas: null,
  ctx: null,
  ratio: 0,
  sized: false,
  color: "",
  colorKey: "",
  shade: null,
  shadeColor: "",
  shadeHeight: 0,
  observer: null,
};
// In URL mode only, keep the completed download line until upload finishes.
const showTraces =
  new URLSearchParams(globalThis.location?.search).get("traces") === "1";
let downloadTrace;

function attachSparklineObserver(canvas) {
  if (sparkline.canvas === canvas) return;
  sparkline.observer?.disconnect();
  sparkline.canvas = canvas;
  sparkline.ctx = canvas.getContext("2d");
  sparkline.sized = false;
  sparkline.color = "";
  sparkline.colorKey = "";
  sparkline.shade = null;
  if (typeof ResizeObserver === "function") {
    sparkline.observer = new ResizeObserver(() => {
      sparkline.sized = false;
    });
    sparkline.observer.observe(canvas);
  }
}

function sparklineColorFor(direction, element) {
  const root = globalThis.document?.documentElement;
  const theme = root?.dataset?.theme || "";
  const key = `${direction}|${theme}`;
  if (sparkline.color && sparkline.colorKey === key) {
    return sparkline.color;
  }
  const property =
    direction === "upload" ? "--upload-color" : "--download-color";
  const color = getComputedStyle(element).getPropertyValue(property).trim();
  sparkline.color = color;
  sparkline.colorKey = key;
  return color;
}

function ensureSparklineScale(canvas) {
  const ratio = globalThis.devicePixelRatio || 1;
  if (sparkline.sized && sparkline.ratio === ratio) return;
  const cssWidth = canvas.clientWidth;
  const cssHeight = canvas.clientHeight;
  if (cssWidth <= 0 || cssHeight <= 0) return;

  const width = Math.round(cssWidth * ratio);
  const height = Math.round(cssHeight * ratio);
  if (canvas.width !== width || canvas.height !== height) {
    canvas.width = width;
    canvas.height = height;
    sparkline.shade = null;
  }
  sparkline.ratio = ratio;
  sparkline.sized = true;
}

function sparklineShade(ctx, color, height) {
  if (
    sparkline.shade &&
    sparkline.shadeColor === color &&
    sparkline.shadeHeight === height
  ) {
    return sparkline.shade;
  }
  const shade = ctx.createLinearGradient(0, 0, 0, height);
  shade.addColorStop(0, color);
  shade.addColorStop(1, "transparent");
  sparkline.shade = shade;
  sparkline.shadeColor = color;
  sparkline.shadeHeight = height;
  return shade;
}

function drawSparkline() {
  const canvas = elements.speedSparkline;
  if (!canvas || typeof canvas.getContext !== "function") return;
  attachSparklineObserver(canvas);
  const ctx = sparkline.ctx;
  if (!ctx) return;
  ensureSparklineScale(canvas);

  const { width, height } = canvas;
  const ratio = globalThis.devicePixelRatio || 1;
  ctx.clearRect(0, 0, width, height);

  const samples = sparkline.samples;
  if (samples.length < 2) return;
  let max = 0;
  for (let i = 0; i < samples.length; i++) {
    if (samples[i] > max) max = samples[i];
  }
  if (max <= 0) return;
  const color = sparklineColorFor(sparkline.direction, canvas);

  const padding = 4 * ratio;
  const stepX = (width - 2 * padding) / (samples.length - 1);
  const usableHeight = height - 2 * padding;

  ctx.beginPath();
  for (let i = 0; i < samples.length; i++) {
    const x = padding + i * stepX;
    const y = height - padding - (samples[i] / max) * usableHeight;
    if (i === 0) {
      ctx.moveTo(x, y);
    } else {
      ctx.lineTo(x, y);
    }
  }
  ctx.strokeStyle = color;
  ctx.lineWidth = 2 * ratio;
  ctx.lineJoin = "round";
  ctx.lineCap = "round";
  ctx.stroke();

  ctx.lineTo(padding + (samples.length - 1) * stepX, height);
  ctx.lineTo(padding, height);
  ctx.closePath();
  ctx.fillStyle = sparklineShade(ctx, ctx.strokeStyle, height);
  ctx.globalAlpha = 0.28;
  ctx.fill();
  ctx.globalAlpha = 1;
  const lastY = height - padding - (samples.at(-1) / max) * usableHeight;
  ctx.beginPath();
  ctx.arc(width - padding, lastY, 3 * ratio, 0, 2 * Math.PI);
  ctx.fillStyle = color;
  ctx.fill();
}

export function resetSparkline() {
  sparkline.samples = [];
  sparkline.sized = false;
  sparkline.color = "";
  sparkline.colorKey = "";
  sparkline.shade = null;
  drawSparkline();
}

function recordSparklinePoint(speed, direction) {
  if (direction !== "download" && direction !== "upload") return;
  sparkline.direction = direction;
  sparkline.samples.push(speed);
  if (sparkline.samples.length > TEST_CONFIG.SPARKLINE_MAX_POINTS) {
    sparkline.samples.shift();
  }
  drawSparkline();
}

/* ---- Live measurements ---- */

let phase = "ping";

export function updateSpeed(speed, direction) {
  if (!Number.isFinite(speed) || speed < 0) speed = 0;
  if (direction === "latency") {
    const text = formatNumber(speed, { maximumFractionDigits: 0 }) + " ms";
    if (elements.liveLatency && elements.liveLatency.textContent !== text) {
      elements.liveLatency.textContent = text;
    }
    return;
  }
  recordSparklinePoint(speed, direction);
  renderSpeed(direction === "download" ? elements.downloadResult : elements.uploadResult, speed);
}

export function updateProgress(progress) {
  renderProgress(elements.progressMeter, elements.progressPercent, phase, progress);
}

export function resetProgress() {
  phase = "ping";
  updateProgress(0);
  renderSpeed(elements.downloadResult, null);
  renderSpeed(elements.uploadResult, null);
  if (elements.liveLatency) elements.liveLatency.textContent = "—";
}

export function setTestPhase(next) {
  if (showTraces && next === "upload" && sparkline.direction === "download") {
    downloadTrace = sparkline.samples;
  }
  phase = next;
  resetSparkline();
  updateProgress(0);
  if (elements.testingState) elements.testingState.dataset.phase = phase;
  if (elements.testType) elements.testType.textContent = t("test.live." + phase);
  elements.progressMeter?.setAttribute(
    "aria-label",
    t("test.phaseInProgress", { phase: t("test.phase." + phase) }),
  );
}

export function showState(stateName) {
  if (!elements.idleState || !elements.testingState || !elements.resultsState)
    return;
  elements.idleState.classList.add("hidden");
  elements.testingState.classList.add("hidden");
  elements.resultsState.classList.add("hidden");
  document.body.classList.toggle("results-view", stateName !== "idle");
  positionReadings(document, stateName === "testing");
  if (stateName === "idle") resetSparkline();
  if (showTraces && stateName !== "results") {
    downloadTrace = null;
    for (const trace of document.querySelectorAll(".result-trace")) {
      trace.remove();
    }
  }

  switch (stateName) {
    case "idle":
      if (elements.historySection) {
        (elements.idleHistory || elements.idleState).append(elements.historySection);
        renderHistory({ collapse: true });
      }
      elements.idleState.classList.remove("hidden");
      break;
    case "testing":
      renderHistory();
      elements.testingState.classList.remove("hidden");
      break;
    case "results":
      if (elements.historySection) {
        const slot = document.getElementById("historySlot") || elements.resultsState;
        slot.append(elements.historySection);
      }
      elements.resultsState.classList.remove("hidden");
      break;
  }
  focusStateAction(stateName);
}

export function showResults() {
  showState("results");
  enterResults();
  const upload = sparkline.samples;
  if (
    downloadTrace?.length >= 2 &&
    upload.length >= 2 &&
    sparkline.direction === "upload"
  ) {
    const peak = Math.max(...downloadTrace, ...upload);
    if (peak > 0) {
      appendTrace(elements.downloadResult, downloadTrace, peak);
      appendTrace(elements.uploadResult, upload, peak);
    }
  }
  downloadTrace = null;
  sparkline.samples = [];
}

// Both lines share one Mbps scale. SVG adapts to resizing and palette changes
// without keeping the test samples or a resize listener on the results screen.
function appendTrace(value, samples, peak) {
  const card = value?.closest(".result-card");
  if (!card) return;
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.classList.add("result-trace");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("viewBox", "0 0 240 60");
  svg.setAttribute("preserveAspectRatio", "none");
  const line = document.createElementNS(svg.namespaceURI, "path");
  const points = samples.map((value, i) => {
    const x = (240 * i) / (samples.length - 1);
    return x.toFixed(2) + " " + (58 - (value / peak) * 55).toFixed(2);
  });
  line.setAttribute("d", "M" + points.join("L"));
  const area = line.cloneNode();
  area.setAttribute("d", line.getAttribute("d") + "V60H0Z");
  svg.append(area, line);
  card.append(svg);
}

export function showError(key) {
  const { errorToast, errorMessage, resultsState, startBtn } = elements;
  if (!errorToast || !errorMessage) return;
  hideError();
  const inResults = resultsState && !resultsState.classList.contains("hidden");
  const anchor = inResults
    ? resultsState.querySelector("#cardPanel:not([hidden]) .card-tools") ||
      resultsState.querySelector(".results-actions")
    : startBtn;
  anchor?.after(errorToast);
  errorMessage.textContent = t(key);
  errorToast.classList.remove("hidden");
  errorToast.scrollIntoView({ block: "nearest" });
}

export function showSuccess(key) {
  if (!elements.successToast || !elements.successMessage) return;
  hideError();
  elements.successMessage.textContent = t(key);
  elements.successToast.classList.remove("hidden");
  successTimer = setTimeout(hideError, TEST_CONFIG.TOAST_SUCCESS_MS);
}

export function hideError() {
  clearTimeout(successTimer);
  elements.errorToast?.classList.add("hidden");
  elements.successToast?.classList.add("hidden");
}

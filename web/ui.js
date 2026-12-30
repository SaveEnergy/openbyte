/** DOM updates: progress, speed display, state views and feedback. */

import { elements, state, TEST_CONFIG } from "./state.js";
import { formatNumber, t } from "./i18n.js";
import {
  createTrace,
  drawTrace,
  positionReadings,
  renderProgress,
  renderSpeed,
  sampleValue,
} from "./presentation.js";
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
      if (elements.cardPanel?.open) return;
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
// Keep the single live sparkline available via ?traces=0.
const showTraces =
  new URLSearchParams(globalThis.location?.search).get("traces") !== "0";
let downloadTrace;
let liveTraces;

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

function prefersReducedMotion() {
  return globalThis.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches === true;
}

function drawSparkline() {
  if (showTraces) return;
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
    const v = sampleValue(samples[i]);
    if (v > max) max = v;
  }
  if (max <= 0) return;
  const color = sparklineColorFor(sparkline.direction, canvas);

  const padding = 4 * ratio;
  const stepX = (width - 2 * padding) / (samples.length - 1);
  const usableHeight = height - 2 * padding;

  const pts = samples.map((s, i) => ({
    x: padding + i * stepX,
    y: height - padding - (sampleValue(s) / max) * usableHeight,
  }));

  ctx.beginPath();
  ctx.moveTo(pts[0].x, pts[0].y);
  for (let i = 1; i < pts.length - 1; i++) {
    const midX = (pts[i].x + pts[i + 1].x) / 2;
    const midY = (pts[i].y + pts[i + 1].y) / 2;
    ctx.quadraticCurveTo(pts[i].x, pts[i].y, midX, midY);
  }
  ctx.lineTo(pts.at(-1).x, pts.at(-1).y);
  ctx.strokeStyle = color;
  ctx.lineWidth = 2 * ratio;
  ctx.lineJoin = "round";
  ctx.lineCap = "round";
  ctx.stroke();

  ctx.lineTo(pts.at(-1).x, height);
  ctx.lineTo(padding, height);
  ctx.closePath();
  ctx.fillStyle = sparklineShade(ctx, ctx.strokeStyle, height);
  ctx.globalAlpha = 0.28;
  ctx.fill();
  ctx.globalAlpha = 1;
  const lastY = pts.at(-1).y;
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
  sparkline.samples.push({ value: speed, p: phaseProgress });
  if (sparkline.samples.length > TEST_CONFIG.SPARKLINE_MAX_POINTS) {
    sparkline.samples.shift();
  }
  drawSparkline();
}

/* ---- Live measurements ---- */

let phase = "ping";
let phaseProgress = 0;

const traceAnim = {
  rafId: 0,
  lastAt: 0,
  displayPeak: 0,
  targetPeak: 0,
  displayProgress: 0,
  targetProgress: 0,
  displayTip: 0,
  targetTip: 0,
  downloadDrawnPeak: 0,
};

function stopTraceAnimation() {
  if (traceAnim.rafId && typeof cancelAnimationFrame === "function") {
    cancelAnimationFrame(traceAnim.rafId);
  }
  traceAnim.rafId = 0;
  traceAnim.lastAt = 0;
}

function resetTraceAnimation(keepPeak = false) {
  stopTraceAnimation();
  if (!keepPeak) {
    traceAnim.displayPeak = 0;
    traceAnim.targetPeak = 0;
    traceAnim.downloadDrawnPeak = 0;
  }
  traceAnim.displayProgress = 0;
  traceAnim.targetProgress = 0;
  traceAnim.displayTip = 0;
  traceAnim.targetTip = 0;
}

function computeTargetPeak() {
  let peak = 0;
  if (downloadTrace) {
    for (let i = 0; i < downloadTrace.length; i++) {
      const v = sampleValue(downloadTrace[i]);
      if (v > peak) peak = v;
    }
  }
  for (let i = 0; i < sparkline.samples.length; i++) {
    const v = sampleValue(sparkline.samples[i]);
    if (v > peak) peak = v;
  }
  return peak;
}

function shouldAnimateTraces() {
  return (
    Boolean(liveTraces) &&
    phase !== "ping" &&
    state.isRunning &&
    !prefersReducedMotion() &&
    typeof requestAnimationFrame === "function"
  );
}

function renderAnimatedTraces(now) {
  traceAnim.rafId = 0;
  if (!liveTraces || phase === "ping") return;
  const dt = traceAnim.lastAt ? Math.min(64, Math.max(0, now - traceAnim.lastAt)) : 16;
  traceAnim.lastAt = now;

  const damp = (current, target, tau) =>
    current + (target - current) * (1 - Math.exp(-dt / tau));

  if (traceAnim.targetPeak > 0) {
    if (traceAnim.displayPeak <= 0) {
      traceAnim.displayPeak = traceAnim.targetPeak;
    } else {
      traceAnim.displayPeak = damp(traceAnim.displayPeak, traceAnim.targetPeak, 180);
    }
  }
  traceAnim.displayProgress = Math.max(
    traceAnim.displayProgress,
    damp(traceAnim.displayProgress, traceAnim.targetProgress, 85),
  );
  traceAnim.displayTip = damp(traceAnim.displayTip, traceAnim.targetTip, 110);

  const peak = traceAnim.displayPeak;
  if (peak > 0) {
    if (
      downloadTrace &&
      Math.abs(peak - traceAnim.downloadDrawnPeak) > Math.max(0.05, peak * 0.001)
    ) {
      drawTrace(liveTraces.download, downloadTrace, peak);
      traceAnim.downloadDrawnPeak = peak;
    }
    if (sparkline.samples.length > 0) {
      drawTrace(liveTraces[phase], sparkline.samples, peak, traceAnim.displayProgress, {
        tipValue: traceAnim.displayTip,
      });
    }
  }

  const settled =
    Math.abs(traceAnim.displayPeak - traceAnim.targetPeak) <= Math.max(0.05, traceAnim.targetPeak * 0.001) &&
    Math.abs(traceAnim.displayProgress - traceAnim.targetProgress) <= 0.05 &&
    Math.abs(traceAnim.displayTip - traceAnim.targetTip) <= Math.max(0.05, traceAnim.targetTip * 0.001);

  if (!settled && shouldAnimateTraces()) {
    traceAnim.rafId = requestAnimationFrame(renderAnimatedTraces);
  }
}

function scheduleLiveTraces(progress) {
  traceAnim.targetProgress = progress;
  traceAnim.targetPeak = computeTargetPeak();
  if (!shouldAnimateTraces()) {
    stopTraceAnimation();
    drawLiveTraces(progress);
    return;
  }
  if (sparkline.samples.length === 1 && traceAnim.displayTip === 0) {
    traceAnim.displayTip = sampleValue(sparkline.samples[0]);
  }
  if (traceAnim.displayPeak === 0 && traceAnim.targetPeak > 0) {
    traceAnim.displayPeak = traceAnim.targetPeak * 1.08;
    // Draw the first point immediately so live feedback begins on frame 1.
    drawTrace(liveTraces[phase], sparkline.samples, traceAnim.displayPeak, progress, {
      tipValue: traceAnim.displayTip,
    });
  }
  if (!traceAnim.rafId) {
    traceAnim.lastAt = performance.now();
    traceAnim.rafId = requestAnimationFrame(renderAnimatedTraces);
  }
}

export function updateSpeed(speed, direction, { renderText = true } = {}) {
  if (!Number.isFinite(speed) || speed < 0) speed = 0;
  if (direction === "latency") {
    const text = formatNumber(speed, { maximumFractionDigits: 0 }) + " ms";
    if (elements.liveLatency && elements.liveLatency.textContent !== text) {
      elements.liveLatency.textContent = text;
    }
    return;
  }
  recordSparklinePoint(speed, direction);
  traceAnim.targetTip = speed;
  if (liveTraces && phase !== "ping") {
    scheduleLiveTraces(phaseProgress);
  }
  if (renderText) {
    renderSpeed(direction === "download" ? elements.downloadResult : elements.uploadResult, speed);
  }
}

export function updateProgress(progress) {
  phaseProgress = progress;
  renderProgress(elements.progressMeter, elements.progressPercent, phase, progress);
  if (liveTraces && phase !== "ping") scheduleLiveTraces(progress);
}

export function resetProgress() {
  phase = "ping";
  phaseProgress = 0;
  resetTraceAnimation();
  updateProgress(0);
  renderSpeed(elements.downloadResult, null);
  renderSpeed(elements.uploadResult, null);
  if (elements.liveLatency) elements.liveLatency.textContent = "—";
}

export function setTestPhase(next) {
  if (showTraces && next === "upload" && sparkline.direction === "download") {
    downloadTrace = sparkline.samples;
    if (liveTraces && downloadTrace.length) {
      const peak = computeTargetPeak();
      if (peak > 0) {
        drawTrace(liveTraces.download, downloadTrace, peak);
        traceAnim.displayPeak = peak;
        traceAnim.targetPeak = peak;
        traceAnim.downloadDrawnPeak = peak;
        liveTraces.peak = peak;
      }
    }
  }
  phase = next;
  phaseProgress = 0;
  resetTraceAnimation(next === "upload");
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
  stopTraceAnimation();
  elements.idleState.classList.add("hidden");
  elements.testingState.classList.add("hidden");
  elements.resultsState.classList.add("hidden");
  document.body.classList.toggle("results-view", stateName !== "idle");
  positionReadings(document, stateName === "testing");
  if (stateName === "idle") {
    resetSparkline();
    resetTraceAnimation();
  }
  if (showTraces) {
    if (stateName !== "results") downloadTrace = null;
    liveTraces = null;
    for (const trace of document.querySelectorAll(".result-trace, .live-trace")) {
      trace.remove();
    }
    if (stateName === "testing") {
      resetTraceAnimation();
      liveTraces = {
        download: createTrace(elements.downloadResult, "live-trace"),
        upload: createTrace(elements.uploadResult, "live-trace"),
        peak: 0,
      };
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
  if (showTraces) {
    const dl = downloadTrace?.length >= 2 ? downloadTrace : null;
    const ul = sparkline.samples.length >= 2 && sparkline.direction === "upload"
      ? sparkline.samples
      : null;
    if (dl || ul) {
      const peak = Math.max(
        0,
        ...(dl ?? []).map(sampleValue),
        ...(ul ?? []).map(sampleValue),
      );
      if (peak > 0) {
        if (dl) drawTrace(createTrace(elements.downloadResult, "result-trace"), dl, peak);
        if (ul) drawTrace(createTrace(elements.uploadResult, "result-trace"), ul, peak);
      }
    }
  }
  downloadTrace = null;
  sparkline.samples = [];
}

function drawLiveTraces(progress) {
  const peak = computeTargetPeak();
  // Keep the finished line still unless upload sets a higher peak.
  if (downloadTrace && peak !== liveTraces.peak) {
    drawTrace(liveTraces.download, downloadTrace, peak);
    liveTraces.peak = peak;
    traceAnim.downloadDrawnPeak = peak;
  }
  drawTrace(liveTraces[phase], sparkline.samples, peak, progress);
}

export function showError(key) {
  const { errorToast, errorMessage, resultsState, startBtn } = elements;
  if (!errorToast || !errorMessage) return;
  hideError();
  const inResults = resultsState && !resultsState.classList.contains("hidden");
  const anchor = inResults
    ? resultsState.querySelector("#cardPanel[open] .card-tools") ||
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

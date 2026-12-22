/** DOM updates: progress, speed display, state views, toast. */

import { elements, TEST_CONFIG } from "./state.js";
import { formatNumber, t } from "./i18n.js";
import { formatSpeed } from "./presentation.js";
import { enterResults } from "./ui-results.js";

/** Circumference of the progress ring arc (r=90 in the 200x200 viewBox). */
const RING_CIRCUMFERENCE = 2 * Math.PI * 90;

const PHASE_ORDER = ["ping", "download", "upload"];

function focusStateAction(stateName) {
  const targets = {
    idle: elements.startBtn,
    testing: elements.cancelBtn,
    results: elements.restartBtn,
  };
  const target = targets[stateName];
  if (!target || typeof target.focus !== "function") return;
  requestAnimationFrame(() => {
    if (target.classList.contains("hidden")) return;
    // Keep the dial and primary readings anchored on short screens.
    target.focus({ preventScroll: true });
    target.scrollIntoView({ block: "nearest" });
  });
}

let toastTimer;

function getToastElements(isError) {
  if (isError) {
    return {
      toastEl: elements.errorToast,
      messageEl: elements.errorMessage,
      duration: TEST_CONFIG.TOAST_ERROR_MS,
    };
  }
  return {
    toastEl: elements.successToast,
    messageEl: elements.successMessage,
    duration: TEST_CONFIG.TOAST_SUCCESS_MS,
  };
}

function setInstrumentActivity(speed, direction) {
  if (!elements.testingState) return;

  const normalized =
    direction === "latency"
      ? Math.max(0.1, Math.min(1, 1 - speed / 180))
      : Math.max(0.08, Math.min(1, Math.log10(speed + 1) / 3));

  const glowSize = 18 + normalized * 34;
  elements.testingState.style.setProperty(
    "--instrument-glow-size",
    `${glowSize.toFixed(0)}px`,
  );
  elements.testingState.style.setProperty(
    "--instrument-opacity",
    (0.32 + normalized * 0.3).toFixed(2),
  );
}

/* ---- Live sparkline ---- */

const sparkline = { samples: [], direction: "download" };
// In URL mode only, keep the completed download line until upload finishes.
const showTraces =
  new URLSearchParams(globalThis.location?.search).get("traces") === "1";
let downloadTrace;

function sparklineColorFor(direction, element) {
  const property =
    direction === "upload" ? "--upload-color" : "--download-color";
  return getComputedStyle(element).getPropertyValue(property).trim();
}

function ensureSparklineScale(canvas) {
  const ratio = globalThis.devicePixelRatio || 1;
  const cssWidth = canvas.clientWidth;
  const cssHeight = canvas.clientHeight;
  if (cssWidth <= 0 || cssHeight <= 0) return;

  const width = Math.round(cssWidth * ratio);
  const height = Math.round(cssHeight * ratio);
  if (canvas.width !== width || canvas.height !== height) {
    canvas.width = width;
    canvas.height = height;
  }
}

function drawSparkline() {
  const canvas = elements.speedSparkline;
  if (!canvas || typeof canvas.getContext !== "function") return;
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  ensureSparklineScale(canvas);

  const { width, height } = canvas;
  const ratio = globalThis.devicePixelRatio || 1;
  ctx.clearRect(0, 0, width, height);

  const samples = sparkline.samples;
  if (samples.length < 2) return;
  const max = Math.max(...samples);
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
  const shade = ctx.createLinearGradient(0, 0, 0, height);
  shade.addColorStop(0, ctx.strokeStyle);
  shade.addColorStop(1, "transparent");
  ctx.fillStyle = shade;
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

/* ---- Phase stepper ---- */

export function resetPhaseSteps() {
  for (const phase of PHASE_ORDER) {
    const step = elements.phaseSteps?.[phase];
    const value = elements.phaseValues?.[phase];
    if (step) step.dataset.status = "pending";
    if (value) value.textContent = "";
  }
}

export function setActivePhaseStep(activePhase) {
  const activeIndex = PHASE_ORDER.indexOf(activePhase);
  if (activeIndex === -1) return;
  PHASE_ORDER.forEach((phase, index) => {
    const step = elements.phaseSteps?.[phase];
    if (!step) return;
    if (index < activeIndex) {
      step.dataset.status = "done";
    } else if (index === activeIndex) {
      step.dataset.status = "active";
    } else {
      step.dataset.status = "pending";
    }
  });
}

export function setPhaseStepValue(phase, text) {
  const step = elements.phaseSteps?.[phase];
  const value = elements.phaseValues?.[phase];
  if (step) step.dataset.status = "done";
  if (value) value.textContent = text;
}

/* ---- Speed and progress display ---- */

export function updateSpeed(speed, direction) {
  if (typeof speed !== "number" || !Number.isFinite(speed) || speed < 0)
    speed = 0;
  if (!elements.speedNumber || !elements.speedUnit) return;
  setInstrumentActivity(speed, direction);
  recordSparklinePoint(speed, direction);

  let displaySpeed, unit;

  if (direction === "latency") {
    displaySpeed = formatNumber(speed, { maximumFractionDigits: 0 });
    unit = "ms";
    elements.speedNumber.className = "speed-number measuring";
  } else {
    ({ value: displaySpeed, unit } = formatSpeed(speed));
    elements.speedNumber.className =
      "speed-number " +
      (direction === "download" ? "downloading" : "uploading");
  }

  elements.speedNumber.textContent = displaySpeed;
  elements.speedUnit.textContent = unit;
}

export function updateProgress(progress) {
  const clamped = Math.min(100, Math.max(0, progress));
  elements.testingState?.style.setProperty("--phase-progress", String(clamped / 100));

  if (elements.progressMeter) {
    elements.progressMeter.value = clamped;
  }
  if (elements.progressRing) {
    const arcLength = (clamped / 100) * RING_CIRCUMFERENCE;
    elements.progressRing.style.strokeDasharray = `${arcLength.toFixed(1)} ${RING_CIRCUMFERENCE.toFixed(1)}`;
  }
}

export function resetProgress() {
  if (!elements.speedNumber) return;
  if (elements.progressMeter) {
    elements.progressMeter.value = 0;
    elements.progressMeter.textContent = t("test.progressText");
    elements.progressMeter.setAttribute("aria-label", t("test.progressAria"));
  }
  if (elements.progressRing) {
    elements.progressRing.style.strokeDasharray = `0 ${RING_CIRCUMFERENCE.toFixed(1)}`;
  }
  if (elements.testingState) {
    elements.testingState.style.removeProperty("--instrument-glow-size");
    elements.testingState.style.removeProperty("--instrument-opacity");
    elements.testingState.style.removeProperty("--phase-progress");
  }
  elements.speedNumber.textContent = "0";
}

export function updateTestType(key, className, icon) {
  if (!elements.testType || !elements.speedNumber) return;
  const phase = t(key);
  const text = `${icon} ${phase}`;
  elements.testType.textContent = text;
  if (elements.progressMeter) {
    elements.progressMeter.setAttribute(
      "aria-label",
      t("test.phaseInProgress", { phase }),
    );
    elements.progressMeter.textContent = text;
  }

  const phaseChanged = elements.testingState?.dataset.phase !== className;
  if (phaseChanged) {
    // Only reset the live displays on a real phase transition; ramp windows
    // within a phase re-label without wiping the current reading.
    elements.speedNumber.textContent = "0";
    if (elements.speedUnit) {
      elements.speedUnit.textContent =
        className === "measuring" ? "ms" : "Mbps";
    }
    if (
      showTraces &&
      className === "uploading" &&
      sparkline.direction === "download"
    ) {
      downloadTrace = sparkline.samples;
    }
    resetSparkline();
    if (elements.testingState) {
      elements.testingState.dataset.phase = className;
    }
    if (elements.progressRing) {
      elements.progressRing.setAttribute(
        "class",
        "instrument-ring-arc " + className,
      );
    }
    elements.speedNumber.className = "speed-number " + className;
  }
}

export function showState(stateName) {
  if (!elements.idleState || !elements.testingState || !elements.resultsState)
    return;
  elements.idleState.classList.add("hidden");
  elements.testingState.classList.add("hidden");
  elements.resultsState.classList.add("hidden");
  elements.testingState.setAttribute(
    "aria-busy",
    stateName === "testing" ? "true" : "false",
  );
  document.body.classList.toggle("results-view", stateName === "results");
  if (stateName === "idle") resetSparkline();
  if (showTraces && stateName !== "results") {
    downloadTrace = null;
    for (const trace of elements.resultsState.querySelectorAll(".result-trace")) {
      trace.remove();
    }
  }

  switch (stateName) {
    case "idle":
      elements.idleState.classList.remove("hidden");
      break;
    case "testing":
      elements.testingState.classList.remove("hidden");
      break;
    case "results":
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

export function showError(key, isError = true) {
  const { toastEl, messageEl, duration } = getToastElements(isError);
  if (!toastEl || !messageEl) return;
  hideError();
  messageEl.textContent = t(key);
  toastEl.classList.remove("hidden");
  toastTimer = setTimeout(hideError, duration);
}

export function hideError() {
  clearTimeout(toastTimer);
  elements.errorToast?.classList.add("hidden");
  elements.successToast?.classList.add("hidden");
}

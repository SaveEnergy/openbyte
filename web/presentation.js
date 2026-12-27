/** Main-thread localized formatting for speed-test values and advisories. */

import { formatNumber, t } from "./i18n.js";
import { computeBufferbloatGrade } from "./utils.js";

// Break between address groups without adding characters to copied addresses.
export function renderIPv6(element, value) {
  if (!element || element.textContent === value) return;
  const parts = String(value).split(/(:+)/);
  element.replaceChildren(
    ...parts.flatMap((part) =>
      part.startsWith(":") ? [part, document.createElement("wbr")] : part,
    ),
  );
}

function speedUnit(speed) {
  if (speed >= 1000) return { scale: 1000, digits: 2, unit: "Gbps" };
  if (speed > 0 && speed < 1) return { scale: 0.001, digits: 1, unit: "kbps" };
  return { scale: 1, digits: 1, unit: "Mbps" };
}

function speedIn(speed, { scale, digits, unit }) {
  return {
    value: formatNumber(speed / scale, {
      minimumFractionDigits: digits,
      maximumFractionDigits: digits,
    }),
    unit,
  };
}

export function formatSpeed(speed) {
  const safe = Number.isFinite(speed) && speed >= 0 ? speed : 0;
  return speedIn(safe, speedUnit(safe));
}

// Keep the numbers and units in the same elements throughout the run.
export function positionReadings(doc, testing) {
  const headline = doc.querySelector(".result-headline");
  const slot = doc.querySelector(testing ? "#testingState .readings" : "#resultsState .readings");
  if (headline && slot && headline.parentElement !== slot) slot.prepend(headline);
}

export function renderSpeed(number, speed) {
  if (!number) return;
  const { value, unit } = speed == null ? { value: "—", unit: "" } : formatSpeed(speed);
  if (number.textContent !== value) number.textContent = value;
  const label = number.nextElementSibling;
  if (label?.classList.contains("result-unit") && label.textContent !== unit) label.textContent = unit;
}

// SVG responds to resizes and palette changes without layout reads on each tick.
export function createTrace(value, className) {
  const card = value?.closest?.(".result-card");
  if (!card) return;
  const svg = card.ownerDocument.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.classList.add(className);
  if (className === "live-trace") svg.setAttribute("aria-hidden", "true");
  else svg.setAttribute("role", "img");
  svg.setAttribute("viewBox", "0 0 240 60");
  svg.setAttribute("preserveAspectRatio", "none");
  const line = card.ownerDocument.createElementNS(svg.namespaceURI, "path");
  svg.append(line.cloneNode(), line);
  card.append(svg);
  return svg;
}

export function drawTrace(svg, samples, peak, progress = 100) {
  if (!svg || !samples.length || peak <= 0) return;
  const width = 240 * Math.max(0, Math.min(1, progress / 100));
  const points = samples.map((value, i) => {
    const x = samples.length === 1 ? width : (width * i) / (samples.length - 1);
    return x.toFixed(2) + " " + (58 - (value / peak) * 55).toFixed(2);
  });
  const path = "M" + points.join("L");
  svg.lastElementChild.setAttribute("d", path);
  // A round stroke marks the live endpoint. Only completed results get a fill.
  if (svg.classList.contains("live-trace")) {
    svg.firstElementChild.setAttribute("d", "M" + points.at(-1) + "h0");
    return;
  }
  svg.firstElementChild.setAttribute("d", path + "V60H0Z");
  svg.setAttribute("aria-label", t("result.traceRange", {
    direction: t(svg.closest(".result-primary") ? "result.download" : "result.upload"),
    low: formatSpeedText(Math.min(...samples)),
    high: formatSpeedText(Math.max(...samples)),
  }));
}

const phaseBounds = { ping: [0, 10], download: [10, 55], upload: [55, 100] };

export function renderProgress(meter, label, phase, percent) {
  const [start, end] = phaseBounds[phase];
  const overall = start + (end - start) * Math.max(0, Math.min(100, percent)) / 100;
  const previous = meter?.value;
  if (meter && previous !== overall) meter.value = overall;
  if (Math.floor(previous) === Math.floor(overall) && overall !== 0) return;
  // Only a completed upload should ever read 100%.
  const text = formatNumber(Math.floor(overall) / 100, { style: "percent" });
  if (label && label.textContent !== text) label.textContent = text;
}

// Round the two readings individually, using the same decimal rounding as
// the UI. A fixed numeric locale avoids parsing localized display strings.
const rounding = new Map();
function displayedNumber(value, digits = 1) {
  if (!rounding.has(digits)) {
    rounding.set(digits, new Intl.NumberFormat("en", {
      maximumFractionDigits: digits, useGrouping: false,
    }));
  }
  return Number(rounding.get(digits).format(value));
}

function displayedSpeed(speed) {
  const { scale, digits } = speedUnit(speed);
  return displayedNumber(speed / scale, digits) * scale;
}

export function speedDelta(current, previous) {
  const diff = displayedSpeed(current) - displayedSpeed(previous);
  if (!diff) return "";
  const unit = speedUnit(current);
  const magnitude = Math.abs(diff);
  const reading = unit.unit === speedUnit(previous).unit
    ? speedIn(magnitude, unit)
    : formatSpeed(magnitude);
  return (diff < 0 ? "−" : "+") + reading.value + " " + reading.unit;
}

export function latencyDelta(current, previous) {
  const diff = displayedNumber(current) - displayedNumber(previous);
  if (!diff) return "";
  return formatNumber(diff, { maximumFractionDigits: 1, signDisplay: "exceptZero" }) + " ms";
}

export function formatSpeedText(speed) {
  const formatted = formatSpeed(speed);
  return `${formatted.value} ${formatted.unit}`;
}

export function formatJitter(value) {
  return Number.isFinite(value) && value >= 0 ? milliseconds(value) : "—";
}

export function formatLatency(value) {
  return Number.isFinite(value) && value > 0 ? milliseconds(value) : "-";
}

function milliseconds(value) {
  return `${formatNumber(value, {
    minimumFractionDigits: 1,
    maximumFractionDigits: 1,
  })} ms`;
}

export function formatLatencyChange(idleLatency, loadedLatency) {
  if (!computeBufferbloatGrade(idleLatency, loadedLatency)) return "—";
  return formatNumber(loadedLatency - idleLatency, {
    maximumFractionDigits: 1,
    signDisplay: "exceptZero",
  }) + " ms";
}

export function formatLoadedLatencyAdvisory({ idleLatency, loadedLatency }) {
  const grade = computeBufferbloatGrade(idleLatency, loadedLatency);
  return grade === "C" || grade === "D" || grade === "F"
    ? t("result.loadedLatencyAdvisory")
    : "";
}

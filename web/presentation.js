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

// Both tracks start at zero and use the larger reading as their shared maximum.
export function renderLatencyTracks(idle, loaded, root = document) {
  const valid = Boolean(computeBufferbloatGrade(idle, loaded));
  for (const [id, value] of [["latencyResult", idle], ["loadedLatencyResult", loaded]]) {
    const track = root.getElementById(id)?.nextElementSibling;
    if (!track?.classList.contains("latency-track") || !track.firstElementChild) continue;
    track.hidden = !valid;
    if (valid) track.firstElementChild.style.width = (100 * value / Math.max(idle, loaded)) + "%";
  }
}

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

let traceGradientId = 0;

export function sampleValue(sample) {
  return typeof sample === "number" ? sample : sample.value;
}

/**
 * Steffen / Fritsch–Carlson monotone cubic spline for SVG paths.
 * Produces a smooth C1 curve without overshooting peaks or dipping below zero.
 */
export function buildSmoothPath(points) {
  if (!points.length) return "";
  const fmt = (n) => n.toFixed(2);
  if (points.length === 1) {
    return `M${fmt(points[0].x)} ${fmt(points[0].y)}`;
  }
  if (points.length === 2) {
    return `M${fmt(points[0].x)} ${fmt(points[0].y)}L${fmt(points[1].x)} ${fmt(points[1].y)}`;
  }

  const n = points.length;
  const dx = new Array(n - 1);
  const slope = new Array(n - 1);
  for (let i = 0; i < n - 1; i++) {
    dx[i] = points[i + 1].x - points[i].x;
    slope[i] = dx[i] > 1e-4 ? (points[i + 1].y - points[i].y) / dx[i] : 0;
  }

  const m = new Array(n);
  m[0] = slope[0];
  m[n - 1] = slope[n - 2];
  for (let i = 1; i < n - 1; i++) {
    const s0 = slope[i - 1];
    const s1 = slope[i];
    if (s0 * s1 <= 0 || dx[i - 1] <= 1e-4 || dx[i] <= 1e-4) {
      m[i] = 0;
    } else {
      const w1 = 2 * dx[i] + dx[i - 1];
      const w2 = dx[i] + 2 * dx[i - 1];
      m[i] = (w1 + w2) / (w1 / s0 + w2 / s1);
    }
  }

  for (let i = 0; i < n - 1; i++) {
    const s = slope[i];
    if (Math.abs(s) < 1e-6) {
      m[i] = 0;
      m[i + 1] = 0;
    } else {
      const a = m[i] / s;
      const b = m[i + 1] / s;
      const h = Math.hypot(a, b);
      if (h > 3) {
        const scale = 3 / h;
        m[i] = scale * a * s;
        m[i + 1] = scale * b * s;
      }
    }
  }

  let d = `M${fmt(points[0].x)} ${fmt(points[0].y)}`;
  for (let i = 0; i < n - 1; i++) {
    const p0 = points[i];
    const p1 = points[i + 1];
    if (dx[i] <= 1e-4) {
      d += `L${fmt(p1.x)} ${fmt(p1.y)}`;
      continue;
    }
    const cx1 = p0.x + dx[i] / 3;
    const cx2 = p1.x - dx[i] / 3;
    const minY = Math.min(p0.y, p1.y);
    const maxY = Math.max(p0.y, p1.y);
    const cy1 = Math.max(minY, Math.min(maxY, p0.y + (m[i] * dx[i]) / 3));
    const cy2 = Math.max(minY, Math.min(maxY, p1.y - (m[i + 1] * dx[i]) / 3));
    d += `C${fmt(cx1)} ${fmt(cy1)} ${fmt(cx2)} ${fmt(cy2)} ${fmt(p1.x)} ${fmt(p1.y)}`;
  }
  return d;
}

// SVG responds to resizes and palette changes without layout reads on each tick.
export function createTrace(value, className) {
  const card = value?.closest?.(".result-card");
  if (!card) return;
  const doc = card.ownerDocument;
  const ns = "http://www.w3.org/2000/svg";
  const svg = doc.createElementNS(ns, "svg");
  svg.classList.add(className);
  if (className === "live-trace") svg.setAttribute("aria-hidden", "true");
  else svg.setAttribute("role", "img");
  svg.setAttribute("viewBox", "0 0 240 60");
  svg.setAttribute("preserveAspectRatio", "none");

  const gradId = `traceFill-${++traceGradientId}`;
  const defs = doc.createElementNS(ns, "defs");
  const grad = doc.createElementNS(ns, "linearGradient");
  grad.setAttribute("id", gradId);
  grad.setAttribute("x1", "0");
  grad.setAttribute("y1", "0");
  grad.setAttribute("x2", "0");
  grad.setAttribute("y2", "1");
  const topStop = doc.createElementNS(ns, "stop");
  topStop.setAttribute("offset", "0");
  topStop.setAttribute("stop-color", "currentColor");
  topStop.setAttribute("stop-opacity", "0.2");
  const bottomStop = doc.createElementNS(ns, "stop");
  bottomStop.setAttribute("offset", "1");
  bottomStop.setAttribute("stop-color", "currentColor");
  bottomStop.setAttribute("stop-opacity", "0");
  grad.append(topStop, bottomStop);
  defs.append(grad);

  const fill = doc.createElementNS(ns, "path");
  fill.classList.add("trace-fill");
  fill.setAttribute("fill", `url(#${gradId})`);

  const line = doc.createElementNS(ns, "path");
  line.classList.add("trace-line");

  if (className === "live-trace") {
    const halo = doc.createElementNS(ns, "path");
    halo.classList.add("trace-halo");
    const dot = doc.createElementNS(ns, "path");
    dot.classList.add("trace-dot");
    svg.append(defs, fill, halo, dot, line);
  } else {
    svg.append(defs, fill, line);
  }
  card.append(svg);
  return svg;
}

export function drawTrace(svg, samples, peak, progress = 100, options = {}) {
  if (!svg || !samples.length || peak <= 0) return;
  const width = 240 * Math.max(0, Math.min(1, progress / 100));
  const yFor = (v) => 58 - (Math.max(0, Math.min(v, peak)) / peak) * 55;
  const first = samples[0];
  const last = samples.at(-1);
  const hasProgress =
    typeof first === "object" &&
    typeof first.p === "number" &&
    typeof last === "object" &&
    typeof last.p === "number" &&
    last.p > first.p;

  const points = [];
  if (hasProgress) {
    const origin = Math.min(first.p, 15);
    const span = Math.max(1, 100 - origin);
    const xFor = (p) => Math.max(0, Math.min(width, ((p - origin) / span) * 240));
    for (let i = 0; i < samples.length; i++) {
      const x = i === 0 && first.p <= 15 ? 0 : xFor(samples[i].p);
      points.push({ x, y: yFor(sampleValue(samples[i])) });
    }
    const tipValue = Number.isFinite(options.tipValue)
      ? options.tipValue
      : sampleValue(last);
    const tipY = yFor(tipValue);
    const lastPt = points.at(-1);
    if (width > lastPt.x + 0.05) {
      points.push({ x: width, y: tipY });
    } else {
      lastPt.y = tipY;
    }
  } else if (samples.length === 1) {
    const y = yFor(
      Number.isFinite(options.tipValue) ? options.tipValue : sampleValue(first),
    );
    if (width > 0.05) points.push({ x: 0, y }, { x: width, y });
    else points.push({ x: width, y });
  } else {
    for (let i = 0; i < samples.length; i++) {
      const x = (width * i) / (samples.length - 1);
      const val =
        i === samples.length - 1 && Number.isFinite(options.tipValue)
          ? options.tipValue
          : sampleValue(samples[i]);
      points.push({ x, y: yFor(val) });
    }
  }

  const path = buildSmoothPath(points);
  svg.lastElementChild.setAttribute("d", path);

  const firstPt = points[0];
  const lastPt = points.at(-1);
  const fill = svg.querySelector(".trace-fill");
  if (fill) {
    if (lastPt.x > firstPt.x + 0.05) {
      fill.setAttribute(
        "d",
        `${path}L${lastPt.x.toFixed(2)} 60L${firstPt.x.toFixed(2)} 60Z`,
      );
    } else {
      fill.removeAttribute("d");
    }
  }

  if (svg.classList.contains("live-trace")) {
    const dot = svg.querySelector(".trace-dot");
    const halo = svg.querySelector(".trace-halo");
    if (progress === undefined) {
      dot?.removeAttribute("d");
      halo?.removeAttribute("d");
    } else {
      const endpoint = `M${lastPt.x.toFixed(2)} ${lastPt.y.toFixed(2)}h0`;
      dot?.setAttribute("d", endpoint);
      halo?.setAttribute("d", endpoint);
    }
    return;
  }

  const values = samples.map(sampleValue);
  svg.setAttribute(
    "aria-label",
    t("result.traceRange", {
      direction: t(
        svg.closest(".result-primary") ? "result.download" : "result.upload",
      ),
      low: formatSpeedText(Math.min(...values)),
      high: formatSpeedText(Math.max(...values)),
    }),
  );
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

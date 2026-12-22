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

export function formatSpeed(speed) {
  const safeSpeed =
    typeof speed === "number" && Number.isFinite(speed) && speed >= 0 ? speed : 0;
  if (safeSpeed >= 1000) {
    return {
      value: formatNumber(safeSpeed / 1000, {
        minimumFractionDigits: 2,
        maximumFractionDigits: 2,
      }),
      unit: "Gbps",
    };
  }
  const useKbps = safeSpeed > 0 && safeSpeed < 1;
  return {
    value: formatNumber(useKbps ? safeSpeed * 1000 : safeSpeed, {
      minimumFractionDigits: 1,
      maximumFractionDigits: 1,
    }),
    unit: useKbps ? "kbps" : "Mbps",
  };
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
    ? t("result.loadedLatencyAdvisory", {
        increase: formatNumber(loadedLatency - idleLatency, { maximumFractionDigits: 1 }),
      })
    : "";
}

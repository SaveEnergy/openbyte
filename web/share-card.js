/** Draw exactly the image that will be downloaded. No DOM screenshots,
 * remote resources, local history or unselected addresses enter the card. */
import { elements, state } from "./state.js";
import { t } from "./i18n.js";
import { formatJitter, formatLatency, formatSpeed } from "./presentation.js";
import { computeBufferbloatGrade } from "./utils.js";
import { resolveServerName } from "./network.js";
import { showError } from "./ui.js";

const palettes = {
  ocean: ["#09275c", "#1449b3", "#342795", "#72f6ff", "#cfbaff"],
  sunset: ["#6e1739", "#a00d5c", "#501d8d", "#ffcd91", "#ffb5ef"],
  night: ["#0f233e", "#101827", "#201738", "#90f4d0", "#b4c7fc"],
};

export function cardColor() {
  const name = elements.cardColors?.querySelector(":checked")?.value;
  return Object.hasOwn(palettes, name) ? name : "ocean";
}

function drawCard(canvas) {
  const addresses = elements.includeIPs?.checked
    ? [state.networkInfo.ipv4, state.networkInfo.ipv6].filter(Boolean)
    : [];
  const color = cardColor();
  const [start, middle, end, down, up] = palettes[color];
  const loaded = Math.max(state.downloadLatency, state.uploadLatency);
  const metrics = [
    [t("metric.idleLatency"), formatLatency(state.latencyResult)],
    [t("metric.loadedLatency"), formatLatency(loaded)],
    [t("metric.jitter"), formatJitter(state.jitterResult)],
    [t("metric.bufferbloat"), computeBufferbloatGrade(state.latencyResult, loaded) || "—"],
  ];
  const width = 1200;
  const height = 680 + addresses.length * 52;
  canvas.width = width;
  canvas.height = height;
  const ctx = canvas.getContext("2d");
  const background = ctx.createLinearGradient(0, 0, width, height);
  background.addColorStop(0, start);
  background.addColorStop(.52, middle);
  background.addColorStop(1, end);
  ctx.fillStyle = background;
  ctx.fillRect(0, 0, width, height);

  // The threads form a decorative divider, independent of transfer samples.
  const ribbon = ctx.createLinearGradient(0, 0, width, 0);
  ribbon.addColorStop(0, down);
  ribbon.addColorStop(1, up);
  ctx.strokeStyle = ribbon;
  ctx.lineWidth = 2;
  for (let i = 0; i < 32; i++) {
    ctx.globalAlpha = .12 + i / 135;
    ctx.beginPath();
    ctx.moveTo(0, 481 - 2 * i);
    ctx.bezierCurveTo(400, 288 + 5 * i, 690, 590 - 6 * i, width, 387 + 2 * i);
    ctx.stroke();
  }
  ctx.globalAlpha = 1;
  const description = [t("share." + color)];
  function text(value, x, y, size, weight, ink, limit) {
    ctx.fillStyle = ink;
    ctx.font = weight + " " + size + 'px "DM Sans", sans-serif';
    ctx.fillText(value, x, y, limit);
    return Math.min(limit, ctx.measureText(value).width);
  }
  text("openByte", 64, 95, 55, 700, "white", 300);
  const server = resolveServerName();
  description.push("openByte", server);
  ctx.textAlign = "right";
  text(server.length > 42 ? server.slice(0, 41) + "…" : server, 1136, 90, 34, 500, "#e1ecff", 730);
  ctx.textAlign = "left";
  function speed(value, label, x, accent) {
    const reading = formatSpeed(value);
    description.push(label + " " + reading.value + " " + reading.unit);
    text(label, x, 218, 45, 600, accent, 492);
    const used = text(reading.value, x - 4, 346, 116, 700, "white", 365);
    text(reading.unit, x + used + 9, 343, 41, 500, "#eef4ff", 125);
  }
  speed(state.downloadResult, "↓ " + t("result.download"), 64, down);
  speed(state.uploadResult, "↑ " + t("result.upload"), 632, up);
  metrics.forEach(([label, value], i) => {
    description.push(label + " " + value);
    const x = 64 + i * 275;
    text(label, x, 551, 34, 500, "#dce6ff", 250);
    text(value, x, 616, 51, 600, "white", 251);
  });
  addresses.forEach((value, i) => text(value, 64, 683 + 52 * i, 36, 500, "#edf4ff", 1072));
  canvas.setAttribute("aria-label", [...description, ...addresses].join(" · "));
}

export function initResultCard() {
  const { cardPanel, cardToggle, cardPreview, cardColors, includeIPs, downloadCard } = elements;
  if (!cardPanel || !cardToggle || !cardPreview || !downloadCard) return;
  function refresh() {
    if (cardPanel.hidden) return;
    try {
      drawCard(cardPreview);
      downloadCard.disabled = false;
    } catch {
      cardPreview.width = 0;
      cardPreview.removeAttribute("aria-label");
      downloadCard.disabled = true;
      showError("share.failed");
    }
  }
  cardToggle.addEventListener("click", () => {
    cardPanel.hidden = !cardPanel.hidden;
    cardToggle.setAttribute("aria-expanded", String(!cardPanel.hidden));
    if (cardPanel.hidden) {
      cardPreview.width = 0;
      cardPreview.removeAttribute("aria-label");
    } else {
      refresh();
      cardPanel.scrollIntoView({ block: "nearest" });
    }
  });
  cardColors?.addEventListener("change", refresh);
  includeIPs?.addEventListener("change", refresh);
  downloadCard.addEventListener("click", () => {
    // Use the user gesture directly, including on mobile Safari.
    refresh();
    if (downloadCard.disabled || cardPanel.hidden || state.phase !== "results") return;
    try {
      const file = document.createElement("a");
      file.download = "openbyte-" + cardColor() + ".png";
      file.href = cardPreview.toDataURL("image/png");
      file.click();
    } catch {
      showError("share.failed");
    }
  });
}

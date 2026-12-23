/** Draw exactly the image that will be downloaded. No DOM screenshots,
 * remote resources, local history or unselected addresses enter the card. */
import { elements, state } from "./state.js";
import { t } from "./i18n.js";
import { formatJitter, formatLatency, formatSpeed } from "./presentation.js";
import { computeBufferbloatGrade } from "./utils.js";
import { resolveServerName } from "./network.js";
import { hideError, showError } from "./ui.js";
import { closeSharing } from "./ui-results.js";

const palettes = {
  ocean: ["#09275c", "#1449b3", "#342795", "#72f6ff", "#cfbaff"],
  sunset: ["#6e1739", "#a00d5c", "#501d8d", "#ffcd91", "#ffb5ef"],
  night: ["#0f233e", "#101827", "#201738", "#90f4d0", "#b4c7fc"],
};

export function cardColor() {
  const name = elements.cardColors?.querySelector(":checked")?.value;
  return Object.hasOwn(palettes, name) ? name : "ocean";
}

// Decorative artwork stays clear of the measurement rows. All four
// designs work offline and use the same three user-selectable palettes.
function drawArtwork(ctx, design, down, up) {
  ctx.save();
  const gradient = ctx.createLinearGradient(0, 0, 1200, 0);
  gradient.addColorStop(0, down);
  gradient.addColorStop(1, up);
  ctx.strokeStyle = gradient;
  ctx.fillStyle = gradient;
  if (design === "orbit") {
    ctx.fillStyle = "#ffffff0e";
    ctx.strokeStyle = "#ffffff38";
    ctx.lineWidth = 2;
    ctx.beginPath();
    ctx.roundRect(32, 132, 1136, 248, 48);
    ctx.fill();
    ctx.stroke();
    ctx.fillRect(599, 169, 2, 170);
    ctx.strokeStyle = gradient;
    const glow = ctx.createRadialGradient(910, 430, 10, 910, 430, 490);
    glow.addColorStop(0, down + "65");
    glow.addColorStop(1, up + "00");
    ctx.fillStyle = glow;
    ctx.fillRect(0, 0, 1200, 680);
    ctx.shadowColor = down;
    ctx.shadowBlur = 16;
    for (let i = 0; i < 4; i++) {
      ctx.lineWidth = i === 1 ? 4 : 2;
      ctx.globalAlpha = i === 1 ? 1 : .35;
      ctx.beginPath();
      ctx.ellipse(608, 436, 700, 32 + 11 * i, -.045, 0, Math.PI * 2);
      ctx.stroke();
    }
    ctx.globalAlpha = 1;
    ctx.fillStyle = "white";
    ctx.beginPath();
    ctx.arc(910, 461, 9, 0, Math.PI * 2);
    ctx.fill();
  } else if (design === "bloom") {
    // Opposite corners echo the two measurement tiles in Bloom.
    for (const [x, color, radii] of [
      [32, "#e8d9ff", [60, 24, 24, 24]],
      [600, "#ffdccd", [24, 24, 60, 24]],
    ]) {
      ctx.fillStyle = color;
      ctx.beginPath();
      ctx.roundRect(x, 132, 554, 248, radii);
      ctx.fill();
    }
    // Alternating rosettes, discs and rounded diamonds.
    const colors = [down, "#ffbbd9", "#ffda77", up];
    for (let i = 0; i < 13; i++) {
      ctx.save();
      ctx.translate(48 + i * 92, 439);
      ctx.fillStyle = colors[i % 4];
      if (i % 3 === 0) {
        for (let j = 0; j < 8; j++) {
          ctx.rotate(Math.PI / 4);
          ctx.beginPath();
          ctx.ellipse(0, 18, 12, 24, 0, 0, Math.PI * 2);
          ctx.fill();
        }
      } else {
        ctx.beginPath();
        if (i % 3 === 1) ctx.arc(0, 0, 28, 0, Math.PI * 2);
        else {
          ctx.rotate(Math.PI / 4);
          ctx.roundRect(-29, -29, 58, 58, 12);
        }
        ctx.fill();
      }
      ctx.restore();
    }
  } else if (design === "current") {
    ctx.lineWidth = 2;
    for (let layer = 0; layer < 3; layer++) {
      for (let i = 0; i < 28; i++) {
        ctx.globalAlpha = .25 + i / 56;
        ctx.beginPath();
        for (let x = 0; x <= 1200; x += 6) {
          const phase = x / 110 + layer * 1.8 + i / 48;
          const y = 436 + (30 + layer * 5) * Math.sin(phase) + i - 14;
          ctx.lineTo(x, y);
        }
        ctx.stroke();
      }
    }
  } else {
    ctx.fillStyle = "#71e5c4";
    ctx.fillRect(64, 434, 84, 6);
    ctx.fillStyle = "#ffffff45";
    ctx.fillRect(148, 436, 988, 2);
  }
  ctx.restore();
}

function drawCard(canvas) {
  const addresses = elements.includeIPs?.checked
    ? [state.networkInfo.ipv4, state.networkInfo.ipv6].filter(Boolean)
    : [];
  const color = cardColor();
  const design = getComputedStyle(canvas).getPropertyValue("--card-design").trim() || "classic";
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
  background.addColorStop(.52, design === "orbit" ? start : middle);
  background.addColorStop(1, end);
  ctx.fillStyle = background;
  ctx.fillRect(0, 0, width, height);

  drawArtwork(ctx, design, down, up);
  const description = [t("share." + color)];
  function text(value, x, y, size, weight, ink, limit) {
    ctx.fillStyle = ink;
    ctx.font = weight + " " + size + 'px "DM Sans", sans-serif';
    ctx.fillText(value, x, y, limit);
    return Math.min(limit, ctx.measureText(value).width);
  }
  if (design === "classic") {
    const word = text("open", 64, 95, 55, 700, "white", 160);
    text("Byte", 64 + word, 95, 55, 700, "#71e5c4", 150);
  } else {
    text("openByte", 64, 95, 55, 700, "white", 300);
  }
  const server = resolveServerName();
  description.push("openByte", server);
  ctx.textAlign = "right";
  text(server.length > 42 ? server.slice(0, 41) + "…" : server, 1136, 90, 34, 500, "#e1ecff", 730);
  ctx.textAlign = "left";
  function speed(value, label, x, accent) {
    const reading = formatSpeed(value);
    description.push(label + " " + reading.value + " " + reading.unit);
    const ink = design === "bloom" ? "#36152b" : "white";
    text(label, x, 218, 45, 600, design === "bloom" ? ink : accent, 492);
    const used = text(reading.value, x - 4, 346, 116, 700, ink, 365);
    text(reading.unit, x + used + 9, 343, 41, 500, ink, 125);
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
  const { cardPanel, shareBtn, cardPreview, cardColors, includeIPs, downloadCard, shareImage } = elements;
  if (!cardPanel || !shareBtn || !cardPreview || !downloadCard) return;
  const filename = () => "openbyte-" + cardColor() + ".png";
  // Encode before the tap so navigator.share runs with user activation.
  // Never reuse an earlier image after an address or color change.
  let version = 0;
  function prepareImage() {
    if (!shareImage || typeof navigator.share !== "function" ||
        typeof navigator.canShare !== "function" || !cardPreview.toBlob) return;
    const rendered = version;
    cardPreview.toBlob((blob) => {
      if (!blob || rendered !== version || cardPanel.hidden || !cardPreview.width) return;
      try {
        const file = new File([blob], filename(), { type: "image/png" });
        if (!navigator.canShare({ files: [file] })) return;
        state.shareImageFile = file;
        shareImage.hidden = false;
      } catch {
        // File sharing is optional. Saving the PNG still works.
      }
    }, "image/png");
  }
  function refresh() {
    version++;
    state.shareImageFile = null;
    if (shareImage) shareImage.hidden = true;
    if (cardPanel.hidden) {
      cardPreview.width = 0;
      cardPreview.removeAttribute("aria-label");
      return;
    }
    try {
      drawCard(cardPreview);
      downloadCard.disabled = false;
      prepareImage();
    } catch {
      cardPreview.width = 0;
      cardPreview.removeAttribute("aria-label");
      downloadCard.disabled = true;
      showError("share.failed");
    }
  }
  function closePanel() {
    version++;
    closeSharing();
    if (cardPanel.contains(elements.errorToast)) hideError();
  }
  shareBtn.addEventListener("click", () => {
    if (!cardPanel.hidden) return closePanel();
    cardPanel.hidden = false;
    shareBtn.setAttribute("aria-expanded", "true");
    refresh();
  });
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || cardPanel.hidden || event.defaultPrevented) return;
    if (event.target !== document.body && !elements.resultsState?.contains(event.target)) return;
    closePanel();
    shareBtn.focus();
  });
  cardColors?.addEventListener("change", refresh);
  includeIPs?.addEventListener("change", refresh);
  shareImage?.addEventListener("click", async () => {
    const shared = state.shareImageFile;
    if (!shared || cardPanel.hidden || state.phase !== "results") return;
    try {
      await navigator.share({ files: [shared], title: t("share.nativeTitle") });
    } catch (error) {
      if (error.name !== "AbortError" && shared === state.shareImageFile && state.phase === "results") {
        showError("share.imageFailed");
      }
    }
  });
  downloadCard.addEventListener("click", () => {
    // Use the user gesture directly, including on mobile Safari.
    if (downloadCard.disabled || cardPanel.hidden || state.phase !== "results") return;
    try {
      const file = document.createElement("a");
      file.download = filename();
      file.href = cardPreview.toDataURL("image/png");
      file.click();
    } catch {
      showError("share.failed");
    }
  });
}

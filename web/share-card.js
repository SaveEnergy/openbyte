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
  ocean: ["#061f46", "#11469c", "#036fa5", "#7affef", "#80deff"],
  sunset: ["#3b122e", "#81204f", "#c03743", "#ffe3aa", "#ffbfda"],
  night: ["#101426", "#222340", "#37316a", "#acffee", "#d1c7ff"],
};

export function cardColor() {
  const name = elements.cardColors?.querySelector(":checked")?.value;
  return Object.hasOwn(palettes, name) ? name : "ocean";
}

// Decorative artwork stays clear of the measurement rows. All four
// designs work offline and use the same three user-selectable palettes.
function drawArtwork(ctx, design, down, up) {
  ctx.save();
  // Keep the divider clear of decimal commas and the first latency row.
  const divider = 492;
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
    ctx.roundRect(32, 196, 1136, 258, 48);
    ctx.fill();
    ctx.stroke();
    ctx.fillRect(599, 225, 2, 200);
    ctx.strokeStyle = gradient;
    const glow = ctx.createRadialGradient(910, divider, 10, 910, divider, 490);
    glow.addColorStop(0, down + "65");
    glow.addColorStop(1, up + "00");
    ctx.fillStyle = glow;
    ctx.fillRect(0, 0, 1200, ctx.canvas.height);
    ctx.shadowColor = down;
    ctx.shadowBlur = 16;
    for (let i = 0; i < 4; i++) {
      ctx.lineWidth = i === 1 ? 4 : 2;
      ctx.globalAlpha = i === 1 ? 1 : .35;
      ctx.beginPath();
      ctx.ellipse(608, divider, 700, 17 + 5 * i, -.017, 0, Math.PI * 2);
      ctx.stroke();
    }
    ctx.globalAlpha = 1;
    ctx.fillStyle = "white";
    ctx.beginPath();
    ctx.arc(910, divider + 15, 9, 0, Math.PI * 2);
    ctx.fill();
  } else if (design === "bloom") {
    // Opposite corners echo the two measurement tiles in Bloom.
    for (const [x, color, radii] of [
      [32, "#e8d9ff", [60, 24, 24, 24]],
      [600, "#ffdccd", [24, 24, 60, 24]],
    ]) {
      ctx.fillStyle = color;
      ctx.beginPath();
      ctx.roundRect(x, 196, 554, 258, radii);
      ctx.fill();
    }
    // Alternating rosettes, discs and rounded diamonds.
    const colors = [down, "#ffbbd9", "#ffda77", up];
    for (let i = 0; i < 13; i++) {
      ctx.save();
      ctx.translate(48 + i * 92, divider + 4);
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
          const y = divider + (18 + layer * 3) * Math.sin(phase) + (i - 14) * .72;
          ctx.lineTo(x, y);
        }
        ctx.stroke();
      }
    }
  } else {
    // Classic keeps the engraving in the corner, clear of the server name.
    const fade = ctx.createLinearGradient(670, 0, 1190, 0);
    fade.addColorStop(0, down + "00");
    fade.addColorStop(.55, down + "80");
    fade.addColorStop(1, down + "e0");
    ctx.strokeStyle = fade;
    for (let i = 0; i < 64; i++) {
      const k = i / 63;
      ctx.lineWidth = 2.3 + 1.6 * Math.sin(k * Math.PI);
      ctx.beginPath();
      ctx.moveTo(615 + 100 * k, -50);
      ctx.bezierCurveTo(783, 55 - 172 * k, 805, 194 - 275 * k, 978, 87 - 194 * k);
      ctx.bezierCurveTo(1145, -18 - 182 * k, 1176, 217 - 300 * k, 1340, 165 - 280 * k);
      ctx.stroke();
    }
    ctx.fillStyle = "#ffffff46";
    ctx.fillRect(60, divider, 1080, 2);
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
  canvas.width = 1200;
  canvas.height = 752 + (addresses.length ? 24 + addresses.length * 72 : 0);
  const ctx = canvas.getContext("2d");
  const background = ctx.createLinearGradient(360, canvas.height, 1080, -40);
  background.addColorStop(0, start);
  background.addColorStop(.67, design === "orbit" ? start : middle);
  background.addColorStop(1, end);
  ctx.fillStyle = background;
  ctx.fillRect(0, 0, canvas.width, canvas.height);
  drawArtwork(ctx, design, down, up);

  const server = resolveServerName();
  const description = [t("share." + color), "openByte", server];
  function font(size, weight, spacing, family = "DM Sans") {
    ctx.font = weight + " " + size + 'px "' + family + '", sans-serif';
    ctx.letterSpacing = spacing + "px";
  }
  function text(value, x, y, limit, ink = "white") {
    ctx.fillStyle = ink;
    ctx.fillText(value, x, y, limit);
    return Math.min(limit, ctx.measureText(value).width);
  }

  if (design === "classic") {
    font(64, 600, -3.1, "JetBrains Mono");
    const word = text("open", 60, 97, 180);
    text("Byte", 60 + word, 97, 180, down);
  } else {
    font(64, 700, -2);
    text("openByte", 60, 97, 360);
  }
  font(45, 450, -.6);
  const name = Array.from(server);
  text(name.length > 42 ? name.slice(0, 41).join("") + "…" : server, 60, 166, 1080, "#e1edff");

  // Give both speeds the same type size, reserving room for the widest
  // localized number (including the second decimal in Gbps) and its unit.
  const readings = [formatSpeed(state.downloadResult), formatSpeed(state.uploadResult)];
  font(149, 600, -7);
  const widest = Math.max(...readings.map(r => ctx.measureText(r.value).width));
  const size = 149 * Math.min(1, 368 / widest);
  readings.forEach((reading, i) => {
    const x = i ? 632 : 60;
    const label = t(i ? "result.upload" : "result.download");
    const ink = design === "bloom" ? "#36152b" : "white";
    description.push((i ? "↑ " : "↓ ") + label + " " + reading.value + " " + reading.unit);
    ctx.save();
    ctx.translate(x + 19, 260);
    ctx.scale(1, i ? -1 : 1);
    ctx.lineWidth = 5.5;
    ctx.strokeStyle = design === "bloom" ? ink : i ? up : down;
    ctx.lineCap = ctx.lineJoin = "round";
    ctx.beginPath();
    ctx.moveTo(0, -19);
    ctx.lineTo(0, 19);
    ctx.moveTo(-14, 5);
    ctx.lineTo(0, 19);
    ctx.lineTo(14, 5);
    ctx.stroke();
    ctx.restore();
    font(53, 550, -1);
    text(label, x + 55, 279, 450, ink);
    font(size, 600, -size * .047);
    const used = text(reading.value, x - 6, 427, 368, ink);
    font(49, 500, -1.1);
    text(reading.unit, x + used + 14, 424, 126, design === "bloom" ? ink : "#e4edff");
  });

  metrics.forEach(([label, value], i) => {
    description.push(label + " " + value);
    const x = i % 2 ? 632 : 60;
    const y = i < 2 ? 590 : 685;
    font(48, 450, -.9);
    const used = text(label, x, y, 263, "#deebff");
    ctx.textAlign = "right";
    font(56, 600, -1.5);
    text(value, x + 508, y, 490 - used);
    ctx.textAlign = "left";
  });
  if (addresses.length) {
    ctx.fillStyle = "#ffffff46";
    ctx.fillRect(60, 746, 1080, 2);
    font(46, 500, -.7, "JetBrains Mono");
    addresses.forEach((ip, i) => text(ip, 60, 828 + i * 72, 1080, "#f3f5ff"));
  }
  canvas.setAttribute("aria-label", [...description, ...addresses].join(" · "));
}

export function initResultCard() {
  const { cardPanel, shareBtn, cardPreview, cardColors, includeIPs, downloadCard, shareImage } = elements;
  const dismiss = cardPanel?.querySelector("#closeShare");
  const body = cardPanel?.querySelector(".share-body");
  const tools = cardPanel?.querySelector(".share-tools");
  if (!dismiss || !body || !shareBtn || !cardPreview || !downloadCard) return;
  const filename = () => "openbyte-" + cardColor() + ".png";
  // Encode before the tap so navigator.share runs with user activation.
  // Never reuse an earlier image after an address or color change.
  let version = 0;
  function prepareImage() {
    if (!shareImage || typeof navigator.share !== "function" ||
        typeof navigator.canShare !== "function" || !cardPreview.toBlob) return;
    const rendered = version;
    cardPreview.toBlob((blob) => {
      if (rendered !== version || !cardPanel.open || !cardPreview.width) return;
      try {
        if (!blob) return;
        const file = new File([blob], filename(), { type: "image/png" });
        if (!navigator.canShare({ files: [file] })) return;
        state.shareImageFile = file;
      } catch {
        // File sharing is optional. Saving the PNG still works.
      } finally {
        shareImage.hidden = !state.shareImageFile;
        shareImage.disabled = false;
      }
    }, "image/png");
  }
  function refresh() {
    version++;
    state.shareImageFile = null;
    if (!cardPanel.open) return;
    // Keep an available image action in place while replacing its file.
    if (shareImage) shareImage.disabled = true;
    try {
      drawCard(cardPreview);
      downloadCard.disabled = false;
      prepareImage();
    } catch {
      cardPreview.width = 0;
      cardPreview.removeAttribute("aria-label");
      downloadCard.disabled = true;
      if (shareImage) shareImage.hidden = true;
      showError("share.failed");
    }
  }
  function closePanel() {
    version++;
    hideError();
    closeSharing();
    shareBtn.focus({ preventScroll: true });
  }

  // In a short split view the palette fits next to the title. Keep one
  // radio group and preserve the keyboard selection through rotation.
  function placeColors() {
    if (!cardPanel.open || !tools || !cardColors) return;
    const header = getComputedStyle(cardPanel).getPropertyValue("--colors-in-header").trim() === "1";
    if (header === (cardColors.parentElement === dismiss.parentElement)) return;
    const active = document.activeElement;
    if (header) dismiss.before(cardColors);
    else tools.prepend(cardColors);
    if (cardColors.contains(active)) active.focus({ preventScroll: true });
  }
  const observer = new ResizeObserver(placeColors);
  observer.observe(cardPanel);
  shareBtn.addEventListener("click", () => {
    if (cardPanel.open) return;
    hideError();
    cardPanel.toggleAttribute("data-gutter", window.innerWidth > document.documentElement.clientWidth);
    cardPanel.showModal();
    placeColors();
    shareBtn.setAttribute("aria-expanded", "true");
    refresh();
    body.scrollTop = 0;
  });
  dismiss.addEventListener("click", closePanel);
  cardPanel.addEventListener("cancel", (event) => {
    event.preventDefault();
    closePanel();
  });
  cardPanel.addEventListener("click", (event) => {
    if (event.target !== cardPanel) return;
    const rect = cardPanel.getBoundingClientRect();
    if (event.clientX < rect.left || event.clientX >= rect.right ||
        event.clientY < rect.top || event.clientY >= rect.bottom) closePanel();
  });
  cardColors?.addEventListener("change", refresh);
  includeIPs?.addEventListener("change", refresh);
  shareImage?.addEventListener("click", async () => {
    const shared = state.shareImageFile;
    if (!shared || !cardPanel.open || state.phase !== "results") return;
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
    if (downloadCard.disabled || !cardPanel.open || state.phase !== "results") return;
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

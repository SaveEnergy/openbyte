/** Result-state rendering for the main speed-test page. */

import { state, elements } from "./state.js";
import { t } from "./i18n.js";
import {
  formatJitter,
  formatLatency,
  formatLatencyChange,
  renderLatencyTracks,
  formatLoadedLatencyAdvisory,
  formatSpeed,
  formatSpeedText,
} from "./presentation.js";
import { computeBufferbloatGrade } from "./utils.js";
import { updateNetworkDisplay } from "./network.js";
import { renderHistory } from "./history.js";

function bufferbloatBadgeClass(grade) {
  if (grade === "A+" || grade === "A") return "bb-good";
  if (grade === "B" || grade === "C") return "bb-mid";
  if (grade === "D" || grade === "F") return "bb-bad";
  return "";
}

function renderBufferbloat(grade) {
  const el = elements.bufferbloatResult;
  if (!el) return;
  el.classList.remove("bb-good", "bb-mid", "bb-bad");
  el.textContent = grade || "-";
  const badgeClass = bufferbloatBadgeClass(grade);
  if (badgeClass) el.classList.add(badgeClass);
}

function renderAdvisory(loadedLatency) {
  renderLatencyTracks(state.latencyResult, loadedLatency);
  const advisory = formatLoadedLatencyAdvisory({
    idleLatency: state.latencyResult,
    loadedLatency,
  });
  if (elements.resultsAdvisory) {
    elements.resultsAdvisory.textContent = advisory;
    elements.resultsAdvisory.classList.toggle("hidden", advisory === "");
  }
}

function announceResults(grade) {
  if (!elements.resultsAnnouncement) return;
  const download = formatSpeedText(state.downloadResult);
  const key = grade ? "announcement.completeWithGrade" : "announcement.complete";
  elements.resultsAnnouncement.textContent = t(key, {
    download,
    upload: formatSpeedText(state.uploadResult),
    latency: formatLatency(state.latencyResult),
    grade,
  });
}

export function setSharePreparing(preparing) {
  const native = typeof navigator.share === "function";
  if (elements.shareLink) elements.shareLink.disabled = preparing;
  if (elements.includeIPs) elements.includeIPs.disabled = preparing;
  if (elements.cardColors) elements.cardColors.disabled = preparing;
  if (elements.shareLabel) {
    const action = native ? "share.link" : "action.copyLink";
    elements.shareLabel.textContent = t(preparing ? "share.preparing" : action);
  }
}

export function updateShareNotice() {
  const included = elements.includeIPs?.checked === true;
  elements.shareNotice?.classList.toggle("hidden", !included);
  for (const action of [elements.shareLink, elements.downloadCard, elements.shareImage]) {
    if (included) action?.setAttribute("aria-describedby", "shareNotice");
    else action?.removeAttribute("aria-describedby");
  }
}

export function closeSharing() {
  // An outstanding save may finish, but its link must not surface after closing.
  state.shareRevision++;
  state.shareImageFile = null;
  if (elements.shareImage) elements.shareImage.hidden = true;
  if (elements.includeIPs) elements.includeIPs.checked = false;
  if (elements.cardPanel) elements.cardPanel.hidden = true;
  elements.shareBtn?.setAttribute("aria-expanded", "false");
  if (elements.cardPreview) {
    elements.cardPreview.width = 0;
    elements.cardPreview.removeAttribute("aria-label");
  }
  updateShareNotice();
}

export function resetSharing() {
  closeSharing();
  state.resultId = null;
  state.resultIdWithIPs = null;
  state.shareSavePromise = null;
  const ocean = elements.cardColors?.querySelector('[value="ocean"]');
  if (ocean) ocean.checked = true;
  setSharePreparing(false);
}

function renderResultsContent() {
  if (
    !elements.downloadResult ||
    !elements.uploadResult ||
    !elements.latencyResult ||
    !elements.jitterResult
  ) {
    return;
  }

  const download = formatSpeed(state.downloadResult);
  elements.downloadResult.textContent = download.value;

  const downloadUnit = document.querySelector(".result-primary .result-unit");
  const uploadUnit = document.querySelector(".result-secondary .result-unit");
  if (downloadUnit) downloadUnit.textContent = download.unit;

  const upload = formatSpeed(state.uploadResult);
  elements.uploadResult.textContent = upload.value;
  if (uploadUnit) uploadUnit.textContent = upload.unit;

  elements.latencyResult.textContent = formatLatency(state.latencyResult);
  elements.jitterResult.textContent = formatJitter(state.jitterResult);

  const loadedLatency = Math.max(state.downloadLatency, state.uploadLatency);
  if (elements.loadedLatencyResult) {
    elements.loadedLatencyResult.textContent = formatLatency(loadedLatency);
  }
  if (elements.latencyChangeResult) {
    elements.latencyChangeResult.textContent = formatLatencyChange(
      state.latencyResult,
      loadedLatency,
    );
  }

  const grade = computeBufferbloatGrade(state.latencyResult, loadedLatency);
  renderBufferbloat(grade);
  renderAdvisory(loadedLatency);
  announceResults(grade);

  updateNetworkDisplay();
  renderHistory({ collapse: true });
}

export function enterResults() {
  state.completedAt ??= Date.now();
  resetSharing();
  elements.includeIPs?.closest(".share-choice")?.classList.toggle(
    "hidden",
    !state.networkInfo.ipv4 && !state.networkInfo.ipv6,
  );
  elements.shareBtn?.classList.remove("hidden");
  renderResultsContent();
}

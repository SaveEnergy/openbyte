/** Main entry: wiring, network detection, share/init, and test lifecycle. */

import { HISTORY_PREFERENCE_EVENT } from "./preferences.js";
import "./stats-help.js";
import {
  state,
  elements,
  API_BASE,
  initElements,
  TEST_CONFIG,
} from "./state.js";
import { t } from "./i18n.js";
import { cardColor, initResultCard } from "./share-card.js";
import { computeBufferbloatGrade, fetchWithTimeout } from "./utils.js";
import { formatLatency, formatSpeedText } from "./presentation.js";
import {
  showState,
  showResults,
  showError,
  showSuccess,
  hideError,
  resetProgress,
  updateTestType,
  resetPhaseSteps,
  setActivePhaseStep,
  setPhaseStepValue,
} from "./ui.js";
import { resetSharing, setSharePreparing, updateShareNotice } from "./ui-results.js";
import { measureLatency, runDirectionPhase } from "./speedtest.js";
import {
  detectNetworkInfo,
  resolveServerName,
  checkServer,
  renderNetworkState,
} from "./network.js";
import { clearComparison, renderHistory, saveHistoryEntry } from "./history.js";

function testErrorKey(error) {
  const code = error?.code;
  return typeof code === "string" && t(code) ? code : "error.testFailed";
}

function clearRunResults() {
  resetSharing();
  elements.shareBtn?.classList.add("hidden");
  const sections = elements.resultsState?.querySelectorAll("details[open]");
  for (const section of sections ?? []) {
    section.open = false;
  }
  state.downloadResult = 0;
  state.uploadResult = 0;
  state.latencyResult = null;
  state.jitterResult = null;
  state.downloadLatency = 0;
  state.uploadLatency = 0;
}

function isCurrentRun(signal) {
  return state.abortController?.signal === signal;
}

function recordRunInHistory() {
  return saveHistoryEntry({
    ts: Date.now(),
    down: state.downloadResult,
    up: state.uploadResult,
    latency: state.latencyResult,
    loaded: Math.max(state.downloadLatency, state.uploadLatency) || null,
    jitter: state.jitterResult,
    grade:
      computeBufferbloatGrade(
        state.latencyResult,
        Math.max(state.downloadLatency, state.uploadLatency),
      ) || "",
  });
}

async function startTest() {
  if (state.isRunning) {
    showError("error.testInProgress");
    return;
  }
  if (!state.serverOnline) {
    // The idle screen already has a live status tied to the readiness probe.
    if (state.phase === "results") showError("error.serverNotReady");
    return;
  }

  state.isRunning = true;
  state.abortController = new AbortController();
  const signal = state.abortController.signal;
  state.runGeneration += 1;
  clearRunResults();
  hideError();

  try {
    state.phase = "latency";
    resetProgress();
    resetPhaseSteps();
    setActivePhaseStep("ping");
    updateTestType("test.phase.ping", "measuring", "↔");
    showState("testing");
    const latency = await measureLatency(signal);

    if (!isCurrentRun(signal)) return;
    if (signal.aborted) {
      resetToIdle();
      return;
    }
    state.latencyResult = latency.value;
    state.jitterResult = latency.jitter;

    setPhaseStepValue("ping", formatLatency(state.latencyResult));
    setActivePhaseStep("download");
    const downloadResult = await runDirectionPhase(signal, "download");

    if (!isCurrentRun(signal)) return;
    if (signal.aborted) {
      resetToIdle();
      return;
    }
    state.downloadResult = downloadResult;

    setPhaseStepValue("download", formatSpeedText(state.downloadResult));
    setActivePhaseStep("upload");
    const uploadResult = await runDirectionPhase(signal, "upload");

    if (!isCurrentRun(signal)) return;
    if (signal.aborted) {
      resetToIdle();
      return;
    }
    state.uploadResult = uploadResult;

    setPhaseStepValue("upload", formatSpeedText(state.uploadResult));
    state.phase = "results";
    const previous = recordRunInHistory();
    showResults(previous);
  } catch (e) {
    if (!isCurrentRun(signal)) return;
    resetToIdle();
    if (e.name !== "AbortError") {
      console.error("Test failed:", e);
      showError(testErrorKey(e));
    }
  } finally {
    if (isCurrentRun(signal)) {
      state.isRunning = false;
      state.abortController = null;
    }
  }
}

function resetToIdle() {
  state.abortController?.abort();
  state.isRunning = false;
  state.abortController = null;

  state.runGeneration += 1;
  state.phase = "idle";
  clearRunResults();
  resetProgress();
  showState("idle");
  hideError();
}

// Never reuse a link with addresses for an address-free share.
function linkKey(includeIPs) {
  return includeIPs ? "resultIdWithIPs" : "resultId";
}

export async function saveAndEnableShare(includeIPs = false) {
  const key = linkKey(includeIPs);
  const generation = state.runGeneration;
  if (state[key]) return state[key];
  if (state.shareSavePromise) {
    await state.shareSavePromise;
    return state.runGeneration === generation ? state[key] : null;
  }
  const loadedLat = Math.max(state.downloadLatency, state.uploadLatency);
  const bbGrade = computeBufferbloatGrade(state.latencyResult, loadedLat) || "";

  const savePromise = (async () => {
    const res = await fetchWithTimeout(`${API_BASE}/results`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        download_mbps: state.downloadResult,
        upload_mbps: state.uploadResult,
        latency_ms: state.latencyResult || 0,
        jitter_ms: state.jitterResult ?? undefined,
        loaded_latency_ms: loadedLat,
        bufferbloat_grade: bbGrade,
        ipv4: includeIPs ? state.networkInfo.ipv4 || undefined : undefined,
        ipv6: includeIPs ? state.networkInfo.ipv6 || undefined : undefined,
        server_name: resolveServerName(),
      }),
    }, 20000);
    if (!res.ok) {
      await res.text().catch(() => {});
      throw new Error(`share save failed: HTTP ${res.status}`);
    }
    const data = await res.json();
    if (state.phase !== "results" || state.runGeneration !== generation) {
      return null;
    }
    if (typeof data?.id !== "string" || data.id.length === 0) {
      throw new Error("share save failed: invalid response");
    }
    state[key] = data.id;
    return data.id;
  })();
  state.shareSavePromise = savePromise;

  try {
    return await savePromise;
  } finally {
    if (state.shareSavePromise === savePromise) {
      state.shareSavePromise = null;
    }
  }
}

async function shareLink(url, current) {
  if (typeof navigator.share === "function") {
    try {
      await navigator.share({ title: t("share.nativeTitle"), url });
      return;
    } catch (error) {
      // Cancelling the system sheet must leave the clipboard alone.
      if (error.name === "AbortError" || !current()) return;
    }
  }

  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(url);
      if (current()) showSuccess("share.copied");
      return;
    } catch {
      // The first save can outlast the browser's user activation window.
    }
  }
  if (current()) globalThis.prompt(t("share.copyPrompt"), url);
}

async function handleShare() {
  if (state.phase !== "results" || elements.shareBtn?.disabled) return;

  const generation = state.runGeneration;
  const includeIPs = elements.includeIPs?.checked === true;
  // Card colors only affect the URL fragment, never the saved payload.
  const tone = cardColor();
  const fragment = tone === "sunset" || tone === "night" ? "#card-" + tone : "";
  const current = () => state.phase === "results" && state.runGeneration === generation;
  hideError();
  setSharePreparing(true);
  try {
    // Use a cached link synchronously while the tap is still active.
    const id = state[linkKey(includeIPs)] || (await saveAndEnableShare(includeIPs));
    if (id && current()) {
      await shareLink(globalThis.location.origin + "/results/" + id + fragment, current);
    }
  } catch (err) {
    console.debug("Share save unavailable:", err);
    if (current()) showError("share.unavailable");
  } finally {
    if (current()) setSharePreparing(false);
  }
}

function bindEvents() {
  if (!elements.startBtn || !elements.restartBtn) {
    console.warn("Core UI elements missing; skipping event binding");
    return;
  }
  elements.startBtn.addEventListener("click", startTest);
  elements.restartBtn.addEventListener("click", async () => {
    // An idle probe can finish offline during the preceding test. Recheck
    // on demand because automatic probes pause while results are displayed.
    if (!state.serverOnline) await checkServer();
    if (state.phase === "results") startTest();
  });
  elements.cancelBtn?.addEventListener("click", resetToIdle);
  elements.shareBtn?.addEventListener("click", handleShare);
  elements.includeIPs?.addEventListener("change", updateShareNotice);
  initResultCard();
}

function init() {
  initElements();
  const refreshHistory = () => {
    clearComparison(elements.resultsState);
    renderHistory(elements.historyList, elements.historySection);
  };
  document.addEventListener(HISTORY_PREFERENCE_EVENT, refreshHistory);
  refreshHistory();
  renderNetworkState("connecting");
  bindEvents();
  detectNetworkInfo();
  setInterval(() => {
    if (!state.isRunning && state.phase === "idle") checkServer();
  }, TEST_CONFIG.SERVER_RECHECK_MS);
}

init();

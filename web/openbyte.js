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
import { LANGUAGE_RELOAD_EVENT, syncLanguagePreference, t } from "./i18n.js";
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
  initAddressToggle,
  resolveServerName,
  checkServer,
  renderNetworkState,
} from "./network.js";
import { initHistoryLayout, recordRunInHistory, renderHistory } from "./history.js";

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
  state.completedAt = null;
  state.compareAt = null;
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
    state.completedAt = Date.now();
    recordRunInHistory();
    showResults();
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
      syncLanguagePreference();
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
  syncLanguagePreference();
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
  if (state.phase !== "results" || elements.cardPanel?.hidden || elements.shareLink?.disabled) return;

  const generation = state.runGeneration;
  const includeIPs = elements.includeIPs?.checked === true;
  // Card colors only affect the URL fragment, never the saved payload.
  const tone = cardColor();
  const revision = state.shareRevision;
  const fragment = tone === "sunset" || tone === "night" ? "#card-" + tone : "";
  const current = () => state.phase === "results" && state.runGeneration === generation &&
    state.shareRevision === revision;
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
    if (state.runGeneration === generation) setSharePreparing(false);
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
  elements.shareLink?.addEventListener("click", handleShare);
  elements.includeIPs?.addEventListener("change", updateShareNotice);
  initResultCard();
}

// A language reload consumes this once, even with recent tests disabled.
// Do not replay a normal refresh, re-save history or restore IP sharing consent.
const RELOAD_KEY = "openbyte-language-result";
const resultFields = [
  "completedAt", "compareAt", "downloadResult", "uploadResult", "latencyResult",
  "jitterResult", "downloadLatency", "uploadLatency",
];

function beforeLanguageReload(event) {
  if (!state.isRunning && state.phase !== "results") return;
  let message = "language.pending";
  if (!state.isRunning) {
    try {
      const result = Object.fromEntries(resultFields.map((key) => [key, state[key]]));
      sessionStorage.setItem(RELOAD_KEY, JSON.stringify({
        saved: Date.now(), result, ipv4: state.networkInfo.ipv4, ipv6: state.networkInfo.ipv6,
      }));
      return;
    } catch {
      message = "language.keep";
    }
  }
  event.preventDefault();
  const notice = document.getElementById("languageNotice");
  if (notice) {
    notice.textContent = t(message);
    notice.hidden = false;
  }
}

function restoreLanguageResult() {
  try {
    const raw = sessionStorage.getItem(RELOAD_KEY);
    if (!raw) return;
    sessionStorage.removeItem(RELOAD_KEY);
    if (performance.getEntriesByType("navigation")[0]?.type !== "reload") return;
    const { saved, result, ipv4, ipv6 } = JSON.parse(raw);
    if (!Number.isFinite(saved) || Math.abs(Date.now() - saved) > 60000 ||
        !Number.isFinite(result?.completedAt) ||
        !Number.isFinite(result.downloadResult) || !Number.isFinite(result.uploadResult) ||
        !resultFields.every((key) => result[key] === null || Number.isFinite(result[key])) ||
        ![ipv4, ipv6].every((ip) => ip == null || typeof ip === "string")) return;
    for (const key of resultFields) state[key] = result[key];
    state.networkInfo = { ipv4, ipv6, complete: true };
    state.phase = "results";
  } catch {
    // Blocked or corrupt storage must never block the start screen.
  }
}

function init() {
  initElements();
  initHistoryLayout();
  initAddressToggle();
  document.addEventListener(LANGUAGE_RELOAD_EVENT, beforeLanguageReload);
  restoreLanguageResult();
  document.addEventListener(HISTORY_PREFERENCE_EVENT, () => renderHistory());
  if (state.phase === "results") showResults();
  else renderHistory();
  renderNetworkState("connecting");
  bindEvents();
  detectNetworkInfo();
  setInterval(() => {
    if (!state.isRunning && state.phase === "idle") checkServer();
  }, TEST_CONFIG.SERVER_RECHECK_MS);
}

init();

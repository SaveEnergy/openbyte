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
import { computeBufferbloatGrade } from "./utils.js";
import { formatLatency, formatSpeedText } from "./presentation.js";
import {
  showState,
  showResults,
  showError,
  hideError,
  resetProgress,
  updateTestType,
  resetPhaseSteps,
  setActivePhaseStep,
  setPhaseStepValue,
} from "./ui.js";
import { setSharePreparing } from "./ui-results.js";
import { measureLatency, runDirectionPhase } from "./speedtest.js";
import {
  detectNetworkInfo,
  resolveServerName,
  checkServer,
  renderNetworkState,
} from "./network.js";
import { renderHistory, saveHistoryEntry } from "./history.js";

function testErrorKey(error) {
  const code = error?.code;
  return typeof code === "string" && t(code) ? code : "error.testFailed";
}

function clearRunResults() {
  state.resultId = null;
  state.shareSavePromise = null;
  elements.shareBtn?.classList.add("hidden");
  setSharePreparing(false);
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
  saveHistoryEntry({
    ts: Date.now(),
    down: state.downloadResult,
    up: state.uploadResult,
    latency: Number.isFinite(state.latencyResult) ? state.latencyResult : 0,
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
    showError("error.serverNotReady");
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

export async function saveAndEnableShare() {
  if (state.resultId) return state.resultId;
  if (state.shareSavePromise) return state.shareSavePromise;

  const generation = state.runGeneration;
  const loadedLat = Math.max(state.downloadLatency, state.uploadLatency);
  const bbGrade = computeBufferbloatGrade(state.latencyResult, loadedLat) || "";

  const savePromise = (async () => {
    const res = await fetch(`${API_BASE}/results`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        download_mbps: state.downloadResult,
        upload_mbps: state.uploadResult,
        latency_ms: state.latencyResult || 0,
        jitter_ms: state.jitterResult || 0,
        loaded_latency_ms: loadedLat,
        bufferbloat_grade: bbGrade,
        ipv4: state.networkInfo.ipv4 || "",
        ipv6: state.networkInfo.ipv6 || "",
        server_name: resolveServerName(),
      }),
    });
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
    state.resultId = data.id;
    return state.resultId;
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

function copyShareUrl(resultId = state.resultId) {
  if (!resultId) return;
  const url = globalThis.location.origin + "/results/" + resultId;
  if (navigator.clipboard?.writeText) {
    navigator.clipboard
      .writeText(url)
      .then(() => {
        showError("share.copied", false);
      })
      .catch(() => {
        promptShareUrl(url);
      });
  } else {
    promptShareUrl(url);
  }
}

/** One tap: save the result (first time) and hand over the link. */
async function handleShare() {
  if (state.phase !== "results") return;

  const generation = state.runGeneration;
  if (state.resultId) {
    copyShareUrl();
    return;
  }

  setSharePreparing(true);
  try {
    const resultId = await saveAndEnableShare();
    if (
      resultId &&
      state.phase === "results" &&
      state.runGeneration === generation
    ) {
      copyShareUrl(resultId);
    }
  } catch (err) {
    console.debug("Share save unavailable:", err);
    if (state.phase === "results" && state.runGeneration === generation) {
      showError("share.unavailable");
    }
  } finally {
    if (state.phase === "results" && state.runGeneration === generation) {
      setSharePreparing(false);
    }
  }
}

function promptShareUrl(url) {
  if (navigator.share) {
    navigator
      .share({ title: t("share.nativeTitle"), url })
      .catch((err) => {
        if (err?.name !== "AbortError") {
          globalThis.prompt(t("share.copyPrompt"), url);
        }
      });
  } else {
    globalThis.prompt(t("share.copyPrompt"), url);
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
}

function init() {
  initElements();
  document.addEventListener(HISTORY_PREFERENCE_EVENT, () => {
    renderHistory(elements.historyList, elements.historySection);
  });
  renderNetworkState("connecting");
  bindEvents();
  detectNetworkInfo();
  setInterval(() => {
    if (!state.isRunning && state.phase === "idle") checkServer();
  }, TEST_CONFIG.SERVER_RECHECK_MS);
}

init();

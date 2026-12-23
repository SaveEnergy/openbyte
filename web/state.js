/** Shared state, DOM element refs, and config constants. */

export const API_BASE = "/api/v1";

// Shared by the page bundle and direct module imports. Never persist
// failed optional probe hosts beyond this document.
export const probeSkips = Object.create(null);

export const state = {
  phase: "idle",
  completedAt: null,
  compareAt: null,
  addressesHidden: false,
  isRunning: false,
  downloadResult: 0,
  uploadResult: 0,
  latencyResult: null,
  jitterResult: null,
  downloadLatency: 0,
  uploadLatency: 0,
  abortController: null,
  runGeneration: 0,
  networkInfo: {
    ipv4: null,
    ipv6: null,
    complete: false,
  },
  serverName: "openByte Server",
  resultId: null,
  resultIdWithIPs: null,
  shareSavePromise: null,
  shareRevision: 0,
  shareImageFile: null,
  serverOnline: false,
};

/** Populated by `initElements()` after the document is ready (module load can precede DOM). */
export const elements = {};

export function initElements() {
  elements.idleState = document.getElementById("idleState");
  elements.testingState = document.getElementById("testingState");
  elements.themeProgress =
    elements.testingState?.querySelector(".theme-progress") || null;
  elements.resultsState = document.getElementById("resultsState");
  elements.startBtn = document.getElementById("startBtn");
  elements.speedNumber = document.getElementById("speedNumber");
  elements.speedUnit = document.getElementById("speedUnit");
  elements.testType = document.getElementById("testType");
  elements.progressMeter = document.getElementById("progressMeter");
  elements.progressRing = document.getElementById("progressRing");
  elements.downloadResult = document.getElementById("downloadResult");
  elements.uploadResult = document.getElementById("uploadResult");
  elements.latencyResult = document.getElementById("latencyResult");
  elements.jitterResult = document.getElementById("jitterResult");
  elements.loadedLatencyResult = document.getElementById("loadedLatencyResult");
  elements.latencyChangeResult = document.getElementById("latencyChangeResult");
  elements.bufferbloatResult = document.getElementById("bufferbloatResult");
  elements.serverName = document.getElementById("serverName");
  elements.idleNetworkInfo = document.getElementById("idleNetworkInfo");
  elements.idleNetworkIPv4 = document.getElementById("idleNetworkIPv4");
  elements.idleNetworkIPv6 = document.getElementById("idleNetworkIPv6");
  elements.networkIPv4 = document.getElementById("networkIPv4");
  elements.networkIPv6 = document.getElementById("networkIPv6");
  elements.restartBtn = document.getElementById("restartBtn");
  elements.cancelBtn = document.getElementById("cancelBtn");
  elements.serverDot = document.querySelector(".server-dot");
  elements.serverText = document.querySelector(".server-text");
  elements.errorToast = document.getElementById("errorToast");
  elements.errorMessage = document.getElementById("errorMessage");
  elements.successToast = document.getElementById("successToast");
  elements.successMessage = document.getElementById("successMessage");
  elements.shareBtn = document.getElementById("shareBtn");
  elements.shareLabel = document.getElementById("shareLabel");
  elements.shareLink = document.getElementById("shareLink");
  elements.cardPanel = document.getElementById("cardPanel");
  elements.cardPreview = document.getElementById("cardPreview");
  elements.shareImage = document.getElementById("shareImage");
  elements.downloadCard = document.getElementById("downloadCard");
  elements.cardColors = document.getElementById("cardColors");
  elements.includeIPs = document.getElementById("includeIPs");
  elements.shareNotice = document.getElementById("shareNotice");
  elements.speedSparkline = document.getElementById("speedSparkline");
  elements.phaseSteps = {
    ping: document.getElementById("phaseStepPing"),
    download: document.getElementById("phaseStepDownload"),
    upload: document.getElementById("phaseStepUpload"),
  };
  elements.phaseValues = {
    ping: document.getElementById("phaseValuePing"),
    download: document.getElementById("phaseValueDownload"),
    upload: document.getElementById("phaseValueUpload"),
  };
  elements.resultsAdvisory = document.getElementById("resultsAdvisory");
  elements.resultsAnnouncement = document.getElementById(
    "resultsAnnouncement",
  );
  elements.historySection = document.getElementById("historySection");
  elements.historyList = document.getElementById("historyList");
  elements.startBtnHint = document.querySelector(".start-btn-hint");
}

export const TEST_CONFIG = {
  HTTP_TIMEOUT_BUFFER_MS: 10000,
  HEALTH_CHECK_TIMEOUT_MS: 5000,
  ADAPTIVE_MIN_STREAMS: 1,
  ADAPTIVE_MAX_STREAMS: 64,
  ADAPTIVE_HTTP1_MAX_STREAMS: 6,
  ADAPTIVE_RAMP_SECONDS: 1,
  ADAPTIVE_MAX_RAMP_SECONDS: 5,
  ADAPTIVE_MEASURE_SECONDS: 5,
  ADAPTIVE_GBPS_MEASURE_SECONDS: 4,
  ADAPTIVE_FAST_MEASURE_SECONDS: 3,
  ADAPTIVE_MAX_MEASURE_SECONDS: 30,
  ADAPTIVE_GAIN_THRESHOLD: 0.08,
  ADAPTIVE_STREAM_DELAY_MS: 20,
  ADAPTIVE_MAX_STREAM_SPREAD_MS: 250,
  MAX_NETWORK_RETRIES: 2,
  NETWORK_RETRY_DELAY_MS: 250,
  UPLOAD_RANDOM_CHUNK_BYTES: 65536,
  UPLOAD_MAX_PAYLOAD_BYTES: 64 * 1024 * 1024,
  UPLOAD_TARGET_REQUEST_MS: 500,
  DOWNLOAD_READ_BUFFER_BYTES: 1024 * 1024,
  MIN_MEASURE_SECONDS: 0.001,
  PROGRESS_TICK_MS: 100,
  SPEED_UPDATE_MIN_INTERVAL_MS: 200,
  EWMA_ALPHA: 0.3,
  LATENCY_SAMPLE_COUNT: 24,
  LATENCY_WARMUP_PINGS: 2,
  LOADED_LATENCY_POLL_MS: 500,
  WARMUP_WINDOW_MS: 500,
  WARMUP_STABILITY_THRESHOLD: 0.15,
  WARMUP_REQUIRED_WINDOWS: 3,
  WARMUP_MAX_GRACE_RATIO: 0.3,
  WARMUP_MAX_GRACE_MS: 5000,
  TOAST_SUCCESS_MS: 2000,
  SERVER_RECHECK_MS: 30000,
  SPARKLINE_MAX_POINTS: 120,
};

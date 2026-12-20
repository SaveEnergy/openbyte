/** HTTP upload test: blob streaming, retries, warm-up, and measurement. */

import { getApiBase, TEST_CONFIG } from "./state.js";
import {
  runAdaptiveHTTPTest,
  streamDelayForIndex,
} from "./speedtest-adaptive.js";
import {
  sleep,
  retryAfterMs,
  isNetworkError,
  fetchWithTimeout,
  createCodedError,
} from "./utils.js";
import {
  HTTP_CHUNK_BYTES,
  throwIfZeroBytes,
  applyHttpMeasureIntervalTick,
  createWarmUpDetector,
  createEarlyStopDetector,
} from "./speedtest-http-shared.js";

// Match the server's 4 MiB random source. Reusing an immutable Blob lets
// browsers compose large POST bodies without allocating a full-size JS array.
const RANDOM_SOURCE_BYTES = 4 * HTTP_CHUNK_BYTES;

async function sendUploadRequest(blob, duration, signal) {
  return fetchWithTimeout(
    `${getApiBase()}/upload`,
    {
      method: "POST",
      body: blob,
      headers: { "Content-Type": "application/octet-stream" },
      cache: "no-store",
      credentials: "omit",
      signal,
    },
    duration * 1000 + TEST_CONFIG.HTTP_TIMEOUT_BUFFER_MS,
  );
}

// One source per test. Grow it only when the ramp calls for a larger body.
// Slow links need just the initial probe, and all streams share one Blob.
export function createUploadPayloadBuilder() {
  let source = new Blob();
  return (size) => {
    const target = Math.min(size, RANDOM_SOURCE_BYTES);
    if (source.size < target) {
      const bytes = new Uint8Array(target - source.size);
      const unit = TEST_CONFIG.UPLOAD_RANDOM_CHUNK_BYTES;
      for (let i = 0; i < bytes.length; i += unit) {
        crypto.getRandomValues(bytes.subarray(i, i + unit));
      }
      source = new Blob([source, bytes]);
    }
    if (size === source.size) return source;
    if (size < source.size) return source.slice(0, size);
    const parts = Array(Math.floor(size / source.size)).fill(source);
    const tail = size % source.size;
    if (tail) parts.push(source.slice(0, tail));
    return new Blob(parts);
  };
}

function roundPayloadSize(bytes) {
  const unit = TEST_CONFIG.UPLOAD_RANDOM_CHUNK_BYTES;
  return Math.ceil(bytes / unit) * unit;
}

function resolveUploadPayloadSize({ bestMbps, streams, duration, isRamp }) {
  if (!Number.isFinite(bestMbps) || bestMbps <= 0) return HTTP_CHUNK_BYTES;
  // Fetch reports bytes at completion. Aim for at least six responses per
  // stream so short windows can get samples on both sides of warm-up.
  const targetMs = Math.min(
    (duration * 1000) / 6,
    TEST_CONFIG.UPLOAD_TARGET_REQUEST_MS,
  );
  const maxBytes =
    isRamp || duration < TEST_CONFIG.ADAPTIVE_FAST_MEASURE_SECONDS
      ? HTTP_CHUNK_BYTES
      : TEST_CONFIG.UPLOAD_MAX_PAYLOAD_BYTES;
  const bytesPerMs = (bestMbps * 1_000_000) / 8 / streams / 1000;
  return roundPayloadSize(Math.min(maxBytes, bytesPerMs * targetMs));
}

async function readUploadResponseBytes(res, fallbackBytes) {
  const text = await res.text().catch(() => "");
  if (!text) return fallbackBytes;
  try {
    const payload = JSON.parse(text);
    const bytes = Number(payload?.bytes);
    if (Number.isFinite(bytes) && bytes >= 0) {
      return Math.min(bytes, fallbackBytes);
    }
  } catch (err) {
    console.debug("upload response parse failed", err);
  }
  return fallbackBytes;
}

async function runSingleUploadStream(index, options) {
  const {
    blob,
    endTimeRef,
    duration,
    signal,
    warmUp,
    metricsState,
    onProgress,
    measureContext,
  } = options;
  await sleep(streamDelayForIndex(index));

  let consecutiveErrors = 0;
  while (performance.now() < endTimeRef.value && !signal.aborted) {
    try {
      const requestStart = performance.now();
      const res = await sendUploadRequest(blob, duration, signal);
      if (res.ok) {
        const uploadedBytes = await readUploadResponseBytes(res, blob.size);
        metricsState.successfulStreams += 1;
        applyHttpMeasureIntervalTick(
          metricsState,
          warmUp,
          uploadedBytes,
          requestStart,
          performance.now(),
          onProgress,
          measureContext,
        );
        consecutiveErrors = 0;
        continue;
      }

      await res.text().catch(() => {});
      if (res.status === 503 || res.status === 429) {
        metricsState.sawOverload = true;
        await sleep(retryAfterMs(res, 500));
        break;
      }

      consecutiveErrors += 1;
      if (consecutiveErrors > TEST_CONFIG.MAX_NETWORK_RETRIES) break;
      await sleep(TEST_CONFIG.NETWORK_RETRY_DELAY_MS);
    } catch (error) {
      if (error.name === "AbortError") break;
      if (!isNetworkError(error)) throw error;
      metricsState.sawNetworkError = true;
      consecutiveErrors += 1;
      if (consecutiveErrors > TEST_CONFIG.MAX_NETWORK_RETRIES) {
        throw createCodedError("upload.network");
      }
      await sleep(TEST_CONFIG.NETWORK_RETRY_DELAY_MS);
    }
  }
}

async function runUploadWindow(options) {
  const {
    duration,
    streams,
    onProgress,
    signal,
    isRamp = false,
  } = options;
  const blob = options.buildPayload(resolveUploadPayloadSize(options));
  const startTime = performance.now();
  const metricsState = {
    totalBytes: 0,
    allBytes: 0,
    sawNetworkError: false,
    sawOverload: false,
    successfulStreams: 0,
    measureStartTime: 0,
  };

  const warmUp = createWarmUpDetector(duration * 1000);
  const earlyStop = createEarlyStopDetector(() => warmUp.settled());
  const endTimeRef = { value: startTime + duration * 1000 };
  const measureContext = { earlyStop, endTimeRef };
  const streamContext = {
    blob,
    endTimeRef,
    duration,
    signal,
    warmUp,
    metricsState,
    onProgress,
    measureContext,
  };

  const streamPromises = [];
  for (let i = 0; i < streams; i++) {
    streamPromises.push(runSingleUploadStream(i, streamContext));
  }
  await Promise.all(streamPromises);

  const finishedAt = performance.now();
  const endNow = Math.min(finishedAt, endTimeRef.value);
  const actualMeasureStart =
    metricsState.measureStartTime > 0
      ? metricsState.measureStartTime
      : startTime;
  const measureTime = Math.max(
    TEST_CONFIG.MIN_MEASURE_SECONDS,
    (endNow - actualMeasureStart) / 1000,
  );
  const avgSpeed = (metricsState.totalBytes * 8) / measureTime / 1_000_000;

  throwIfZeroBytes(metricsState, metricsState.totalBytes, "upload");
  if (isRamp && metricsState.sawOverload) {
    throw createCodedError("server.overloaded");
  }
  // A slow first POST can outlast the ramp. Use its full elapsed time only
  // for sizing the next window. Never report warm-up bytes as the result.
  if (isRamp && metricsState.totalBytes === 0 && metricsState.allBytes > 0) {
    const elapsedMs = Math.max(finishedAt - startTime, 1);
    return (metricsState.allBytes * 8) / elapsedMs / 1000;
  }

  return Math.max(avgSpeed, 0);
}

export async function runUploadTest(onProgress, signal, options = {}) {
  const buildPayload = createUploadPayloadBuilder();
  return runAdaptiveHTTPTest({
    signal,
    config: options.config,
    onPhase: options.onPhase,
    onMeasureStart: options.onMeasureStart,
    runWindow: (windowOptions) =>
      runUploadWindow({
        ...windowOptions,
        buildPayload,
        onProgress,
        signal,
      }),
  });
}

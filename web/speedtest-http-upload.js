/** HTTP upload test: blob streaming, retries, warm-up, and measurement. */

import { API_BASE, TEST_CONFIG } from "./state.js";
import {
  resolveAdaptiveConfig,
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
const PROBE_BYTES = 4 * 1024;
const PROBE_GROWTH_MS = 250; // A quarter of the shortest ramp.
const HTTP1_RAMP_MAX_BYTES = 8 * HTTP_CHUNK_BYTES;

function sendUploadRequest(blob, duration, signal) {
  return fetchWithTimeout(
    `${API_BASE}/upload`,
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

// One source per test. Parallel streams always share one immutable Blob.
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

function payloadUnit(bytes) {
  // A 64 KiB minimum takes more than four seconds on a 128 kbit/s uplink.
  return bytes < 64 * 1024 ? 1024 : 64 * 1024;
}

function payloadForRate(probe, bytesPerMs, observedBytesPerMs, duration, isRamp) {
  // Budget a sixth of the window per body to leave room for warm-up.
  const targetMs = Math.min(
    (duration * 1000) / 6,
    TEST_CONFIG.UPLOAD_TARGET_REQUEST_MS,
  );
  let maxBytes = probe.maxBytes;
  if (isRamp || duration < TEST_CONFIG.ADAPTIVE_FAST_MEASURE_SECONDS) {
    // Let fast streams batch more than 1 MiB only when the acknowledged
    // rate, including response time, can carry it in a quarter of the
    // usual time budget. Keep enough samples for adaptive stream selection.
    // A stale idle RTT estimate alone must never raise this ceiling.
    const budget = observedBytesPerMs * (targetMs / 4);
    maxBytes = Math.min(maxBytes, probe.rampMaxBytes, Math.max(HTTP_CHUNK_BYTES, budget));
  }
  const bytes = Math.min(maxBytes, bytesPerMs * targetMs);
  const unit = payloadUnit(bytes);
  return Math.ceil(bytes / unit) * unit;
}

function resolveUploadPayloadSize({ bestMbps, streams, duration, isRamp, probe }) {
  if (!Number.isFinite(bestMbps) || bestMbps <= 0) return HTTP_CHUNK_BYTES;
  // Serial POSTs spend part of each round trip waiting for the response.
  // Use the first stream's transfer time for sizing alone. Cap the correction
  // in case the idle latency is higher than the RTT during the ramp.
  const observed = bestMbps * 125; // Mbps to bytes/ms
  const estimate = probe.transferMs > 0 ? probe.bytes / probe.transferMs : 0;
  const rate = Math.max(observed, Math.min(estimate, observed * 8));
  return payloadForRate(probe, rate / streams, observed / streams, duration, isRamp);
}

function recordProbe(probe, bytes, elapsedMs, duration) {
  // An earlier idle ping can be slower than a complete POST on this link.
  // When that leaves only the 1 ms floor, a slow server read distinguishes
  // a slow uplink from a fast link with a long response wait.
  const slowFirstRead = probe.bytes === 0 && probe.idleLatencyMs >= elapsedMs &&
    probe.firstReadMs >= PROBE_GROWTH_MS && probe.firstReadMs <= elapsedMs;
  probe.idleLatencyMs = Math.min(probe.idleLatencyMs, elapsedMs);
  const transferMs = Math.max(1, elapsedMs - probe.idleLatencyMs);
  probe.bytes += bytes;
  probe.transferMs += transferMs;
  const observed = bytes / Math.max(1, elapsedMs);
  const size = payloadForRate(probe, bytes / transferMs, observed, duration, true);
  // Only help when the initial tiny POST cannot double. Slower growth
  // later in the ramp can mean we already reached the link's capacity.
  probe.needsGrowth ??= size < 2 * bytes;
  let growth = 0;
  if (probe.needsGrowth) {
    const budget = observed * PROBE_GROWTH_MS;
    const unit = payloadUnit(budget);
    growth = Math.min(2 * bytes, HTTP_CHUNK_BYTES, Math.floor(budget / unit) * unit);
  }
  // Timer noise dominates tiny requests. Grow from 4 KiB through at
  // most 64 KiB before attempting a full 1 MiB ramp request.
  return Math.min(Math.max(size, growth), bytes * (slowFirstRead ? 8 : 16));
}

async function readUploadResponseBytes(res, fallbackBytes, probe) {
  const text = await res.text().catch(() => "");
  if (!text) return fallbackBytes;
  try {
    const payload = JSON.parse(text);
    const bytes = Number(payload?.bytes);
    if (Number.isFinite(bytes) && bytes >= 0) {
      if (probe?.bytes === 0 && payload.bytes === fallbackBytes &&
          Number.isSafeInteger(payload.duration_ms)) {
        probe.firstReadMs = payload.duration_ms;
      }
      return Math.min(bytes, fallbackBytes);
    }
  } catch (err) {
    console.debug("upload response parse failed", err);
  }
  return fallbackBytes;
}

async function runSingleUploadStream(index, options) {
  const {
    probe,
    probing,
    endTimeRef,
    duration,
    signal,
    warmUp,
    metricsState,
    onProgress,
    measureContext,
  } = options;
  let blob = options.warmUpBlob ?? options.blob;
  await sleep(streamDelayForIndex(index));

  let consecutiveErrors = 0;
  while (performance.now() < endTimeRef.value && !signal.aborted) {
    try {
      const requestStart = performance.now();
      const res = await sendUploadRequest(blob, duration, signal);
      if (res.ok) {
        const uploadedBytes = await readUploadResponseBytes(
          res, blob.size, probing && probe.allowSlowStart ? probe : undefined,
        );
        const requestEnd = performance.now();
        metricsState.successfulStreams += 1;
        applyHttpMeasureIntervalTick(
          metricsState,
          warmUp,
          uploadedBytes,
          requestStart,
          requestEnd,
          onProgress,
          measureContext,
        );
        if (probing && uploadedBytes > 0) {
          const next = recordProbe(
            probe, uploadedBytes, requestEnd - requestStart, duration,
          );
          if (next !== blob.size && requestEnd < endTimeRef.value) {
            blob = options.buildPayload(next);
          }
        } else if (blob === options.warmUpBlob && warmUp.settled()) {
          blob = options.blob;
        }
        consecutiveErrors = 0;
        continue;
      }

      await res.text().catch(() => {});
      if (res.status === 413 && blob.size > HTTP_CHUNK_BYTES) {
        // A proxy can accept the initial probe but reject larger batches.
        // Retry at the original size and keep that limit across windows.
        probe.maxBytes = HTTP_CHUNK_BYTES;
        blob = blob.slice(0, HTTP_CHUNK_BYTES);
        continue;
      }
      if (res.status === 503 || res.status === 429) {
        metricsState.sawOverload = true;
        await sleep(retryAfterMs(res, 500));
        break;
      }

      consecutiveErrors += 1;
      if (consecutiveErrors > TEST_CONFIG.MAX_NETWORK_RETRIES) break;
    } catch (error) {
      if (error.name === "AbortError") break;
      if (!isNetworkError(error)) throw error;
      metricsState.sawNetworkError = true;
      consecutiveErrors += 1;
      if (consecutiveErrors > TEST_CONFIG.MAX_NETWORK_RETRIES) {
        throw createCodedError("upload.network");
      }
    }

    // Keep the idle time in the measurement, but never start a retry
    // with a shortened backoff. In-flight POSTs still finish normally.
    const remaining = Math.ceil(endTimeRef.value - performance.now());
    const delay = TEST_CONFIG.NETWORK_RETRY_DELAY_MS;
    await sleep(Math.min(remaining, delay), signal);
    if (remaining <= delay) break;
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
  const probing = isRamp && streams === 1;
  const blob = options.buildPayload(
    probing ? PROBE_BYTES : resolveUploadPayloadSize(options),
  );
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
  const earlyStop = createEarlyStopDetector();
  const endTimeRef = { value: startTime + duration * 1000 };
  const measureContext = {
    earlyStop,
    endTimeRef,
    // In a one-second measurement, waiting for the first ACK to start
    // the warm-up clock can leave no time for a measured POST.
    startWarmUpAtRequest: !isRamp && duration * 1000 <= 2 * TEST_CONFIG.WARMUP_WINDOW_MS,
  };
  // When the response wait alone can cover warm-up, a full body may
  // consume the entire window. Reserve a quarter for starting the
  // measured POST, using the observed ramp rate including response time.
  let warmUpBlob;
  if (measureContext.startWarmUpAtRequest && streams === 1 &&
      options.probe.idleLatencyMs >= TEST_CONFIG.WARMUP_WINDOW_MS) {
    const budget = options.bestMbps * 125 * duration * 1000;
    if (budget > 0 && blob.size >= budget) {
      warmUpBlob = blob.slice(0, Math.ceil(budget * 0.75));
    }
  }
  const streamContext = {
    blob,
    warmUpBlob,
    buildPayload: options.buildPayload,
    probe: options.probe,
    probing,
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
  if (signal.aborted) throw new DOMException("Aborted", "AbortError");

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
  const config = options.config || resolveAdaptiveConfig();
  const probe = {
    idleLatencyMs: config.idleLatencyMs ?? 0,
    // Short measurement windows can lose their only sample if the
    // smaller ramp probe changes the selected measurement body.
    allowSlowStart: config.rampDuration === 1 &&
      config.measureDuration >= TEST_CONFIG.ADAPTIVE_MEASURE_SECONDS,
    maxBytes: TEST_CONFIG.UPLOAD_MAX_PAYLOAD_BYTES,
    // Larger probes can change stream selection on multiplexed links.
    // Keep the original cap unless the browser confirmed HTTP/1.1.
    rampMaxBytes: config.nextHopProtocol === "http/1.1"
      ? HTTP1_RAMP_MAX_BYTES
      : HTTP_CHUNK_BYTES,
    bytes: 0,
    transferMs: 0,
  };
  return runAdaptiveHTTPTest({
    signal,
    config,
    onPhase: options.onPhase,
    onMeasureStart: options.onMeasureStart,
    runWindow: (windowOptions) =>
      runUploadWindow({
        ...windowOptions,
        buildPayload,
        probe,
        onProgress,
        signal,
      }),
  });
}

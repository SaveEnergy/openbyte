/** HTTP download test: chunk retries, streams, warm-up, and measurement. */

import { API_BASE, TEST_CONFIG } from "./state.js";
import {
  runAdaptiveHTTPTest,
  streamDelayForIndex,
} from "./speedtest-adaptive.js";
import {
  sleep,
  retryAfterMs,
  isNetworkError,
  createCodedError,
} from "./utils.js";
import {
  HTTP_CHUNK_BYTES,
  throwIfZeroBytes,
  applyHttpMeasureTick,
  createWarmUpDetector,
  createEarlyStopDetector,
} from "./speedtest-http-shared.js";

const downloadChunkAttempts = [HTTP_CHUNK_BYTES, 256 * 1024, 65536];

async function runDownloadStream(downloadChunk, signal, streamState) {
  for (const [index, chunk] of downloadChunkAttempts.entries()) {
    for (let retry = 0; retry <= TEST_CONFIG.MAX_NETWORK_RETRIES; retry++) {
      if (signal.aborted) return false;
      try {
        if (await downloadChunk(chunk)) return true;
        break;
      } catch (error) {
        if (error.name === "AbortError" || signal.aborted) return false;
        if (error.status === 503 || error.status === 429) {
          streamState.sawOverload = true;
          await sleep(error.retryAfter || 500);
          return false;
        }
        if (isNetworkError(error)) {
          streamState.sawNetworkError = true;
          if (retry < TEST_CONFIG.MAX_NETWORK_RETRIES) {
            await sleep(TEST_CONFIG.NETWORK_RETRY_DELAY_MS, signal);
            continue;
          }
          break;
        }
        console.warn(
          index < downloadChunkAttempts.length - 1
            ? "Download stream failed, retrying smaller chunk"
            : "Download stream failed after retries",
          error,
        );
        break;
      }
    }
  }
  return false;
}

function acquireDownloadReader(body) {
  // BYOB readers reuse one large buffer, coalescing reads and avoiding a
  // fresh allocation per chunk on the multi-Gbit/s hot path.
  try {
    return { reader: body.getReader({ mode: "byob" }), byob: true };
  } catch {
    return { reader: body.getReader(), byob: false };
  }
}

async function runDownloadWindow(options) {
  const {
    duration,
    streams,
    onProgress,
    signal: parentSignal,
    isRamp = false,
  } = options;
  const startTime = performance.now();
  const endTimeRef = { value: startTime + duration * 1000 };
  // The deadline must cover pending body reads as well as response headers.
  // All streams in this window stop together, including on early convergence.
  const controller = new AbortController();
  const { signal } = controller;
  const stop = () => controller.abort();
  const streamState = {
    sawNetworkError: false,
    sawOverload: false,
    successfulStreams: 0,
  };

  const warmUp = createWarmUpDetector(duration * 1000);
  const earlyStop = createEarlyStopDetector();
  const readState = { totalBytes: 0, measureStartTime: 0, allBytes: 0 };
  const measureContext = { endTimeRef, earlyStop };

  const downloadStream = async (chunk) => {
    const res = await fetch(
      `${API_BASE}/download?duration=${duration}&chunk=${chunk}`,
      {
        method: "GET",
        cache: "no-store",
        credentials: "omit",
        signal,
      },
    );

    if (!res.ok || !res.body) {
      await res.text().catch(() => {});
      if (res.status === 503 || res.status === 429) {
        const err = new Error("Server overloaded");
        err.status = res.status;
        err.retryAfter = retryAfterMs(res, 500);
        throw err;
      }
      return false;
    }

    const { reader, byob } = acquireDownloadReader(res.body);
    let buffer = byob
      ? new ArrayBuffer(TEST_CONFIG.DOWNLOAD_READ_BUFFER_BYTES)
      : null;
    try {
      while (!signal.aborted) {
        const { done, value } = byob
          ? await reader.read(new Uint8Array(buffer))
          : await reader.read();
        if (done || signal.aborted) break;
        const now = performance.now();
        if (now >= endTimeRef.value) {
          stop();
          break;
        }
        // A BYOB read transfers the buffer. Reuse the one returned by the reader.
        if (byob) buffer = value.buffer;
        applyHttpMeasureTick(
          readState,
          warmUp,
          value.length,
          now,
          onProgress,
          measureContext,
        );
        if (now >= endTimeRef.value) stop();
      }
    } finally {
      reader.releaseLock();
    }
    return true;
  };

  const timer = setTimeout(stop, duration * 1000);
  if (parentSignal.aborted) stop();
  else parentSignal.addEventListener("abort", stop, { once: true });
  try {
    await Promise.all(
      Array.from({ length: streams }, async (_, i) => {
        await sleep(streamDelayForIndex(i));
        if (await runDownloadStream(downloadStream, signal, streamState)) {
          streamState.successfulStreams += 1;
        }
      }),
    );
  } finally {
    clearTimeout(timer);
    parentSignal.removeEventListener("abort", stop);
  }
  if (parentSignal.aborted) throw new DOMException("Aborted", "AbortError");
  if (signal.aborted && !readState.allBytes && !streamState.sawOverload) {
    streamState.sawNetworkError = true;
  }

  const endNow = Math.min(performance.now(), endTimeRef.value);
  const { totalBytes } = readState;
  const actualMeasureStart =
    readState.measureStartTime > 0 ? readState.measureStartTime : startTime;
  const measureTime = Math.max(
    TEST_CONFIG.MIN_MEASURE_SECONDS,
    (endNow - actualMeasureStart) / 1000,
  );
  const avgSpeed = (totalBytes * 8) / measureTime / 1_000_000;

  throwIfZeroBytes(streamState, isRamp ? readState.allBytes : totalBytes, "download");
  if (isRamp && streamState.sawOverload) {
    throw createCodedError("server.overloaded");
  }

  return Math.max(avgSpeed, 0);
}

export async function runDownloadTest(onProgress, signal, options = {}) {
  return runAdaptiveHTTPTest({
    signal,
    config: options.config,
    onPhase: options.onPhase,
    onMeasureStart: options.onMeasureStart,
    runWindow: (windowOptions) =>
      runDownloadWindow({
        ...windowOptions,
        onProgress,
        signal,
      }),
  });
}

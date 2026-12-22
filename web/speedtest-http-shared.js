/** Shared helpers for HTTP speed tests (download + upload). */

import { TEST_CONFIG } from "./state.js";
import { createCodedError } from "./utils.js";

export const HTTP_CHUNK_BYTES = 1024 * 1024;

// The transfer loop already timestamps every read or acknowledged POST.
// Report resets immediately, even when they fall between display ticks.
export function createProgressReporter(report) {
  let lastPost = 0;
  let lastSeenBytes = 0;
  return (bytes, now) => {
    const reset = bytes < lastSeenBytes;
    lastSeenBytes = bytes;
    if (reset || now - lastPost >= TEST_CONFIG.PROGRESS_TICK_MS) {
      lastPost = now;
      report(bytes);
    }
  };
}

export function throwIfZeroBytes(streamState, totalBytes, direction) {
  if (totalBytes > 0) return;
  if (direction !== "download" && direction !== "upload") return;
  if (streamState.sawNetworkError) {
    throw createCodedError(`${direction}.network`);
  }
  if (streamState.sawOverload) {
    throw createCodedError("server.overloaded");
  }
  if (streamState.successfulStreams === 0) {
    throw createCodedError(`${direction}.noStreams`);
  }
}

/**
 * Shared warmup + measure accounting + progress callback for HTTP upload/download.
 * `metricsState` must have `allBytes`, `totalBytes`, `measureStartTime`.
 */
export function applyHttpMeasureTick(
  metricsState,
  warmUp,
  byteCount,
  now,
  onProgress,
  extra,
) {
  const measuring = warmUp.settled();
  metricsState.allBytes += byteCount;
  if (measuring) {
    metricsState.totalBytes += byteCount;
  } else {
    warmUp.record(byteCount, now);
    if (warmUp.settled()) {
      metricsState.totalBytes = 0;
      metricsState.measureStartTime = now;
    }
  }
  if (extra?.earlyStop && measuring && extra.earlyStop.record(byteCount, now)) {
    extra.endTimeRef.value = Math.min(now, extra.endTimeRef.value);
  }
  const displayBytes = measuring
    ? metricsState.totalBytes
    : metricsState.allBytes;
  onProgress(displayBytes, now);
}

export function measuredIntervalBytes(
  byteCount,
  intervalStart,
  intervalEnd,
  measureStart,
  measureEnd,
) {
  if (byteCount <= 0) return 0;
  const intervalMs = intervalEnd - intervalStart;
  if (intervalMs <= 0) return 0;

  const overlapStart = Math.max(intervalStart, measureStart);
  const overlapEnd = Math.min(intervalEnd, measureEnd);
  if (overlapEnd <= overlapStart) return 0;

  return byteCount * ((overlapEnd - overlapStart) / intervalMs);
}

/**
 * Upload fetch only reports completion, not socket-level upload progress.
 * Attribute each completed request by the part of its lifetime that overlaps
 * the measured window so warm-up and post-deadline bytes do not inflate Mbps.
 */
export function applyHttpMeasureIntervalTick(
  metricsState,
  warmUp,
  byteCount,
  intervalStart,
  intervalEnd,
  onProgress,
  extra,
) {
  const wasMeasuring = warmUp.settled();
  metricsState.allBytes += byteCount;

  if (wasMeasuring) {
    const measureStart =
      metricsState.measureStartTime > 0
        ? metricsState.measureStartTime
        : intervalStart;
    const measureEnd = extra?.endTimeRef?.value ?? intervalEnd;
    const measuredBytes = measuredIntervalBytes(
      byteCount,
      intervalStart,
      intervalEnd,
      measureStart,
      measureEnd,
    );
    metricsState.totalBytes += measuredBytes;

    if (
      extra?.earlyStop &&
      measuredBytes > 0 &&
      extra.earlyStop.record(measuredBytes, intervalEnd)
    ) {
      extra.endTimeRef.value = Math.min(intervalEnd, extra.endTimeRef.value);
    }
  } else {
    // Only a successful POST can start warm-up. Its bytes and those of
    // the POST that settles warm-up stay outside the measured interval.
    const start = extra?.startWarmUpAtRequest ? intervalStart : intervalEnd;
    warmUp.record(byteCount, intervalEnd, start);
    if (warmUp.settled()) {
      metricsState.totalBytes = 0;
      metricsState.measureStartTime = intervalEnd;
    }
  }

  const displayBytes = wasMeasuring
    ? metricsState.totalBytes
    : metricsState.allBytes;
  onProgress(displayBytes, intervalEnd);
}

const EARLY_STOP_WINDOW_MS = 500;
const EARLY_STOP_DELTA_THRESHOLD = 0.05;
const EARLY_STOP_STABLE_WINDOWS = 3;

export function createEarlyStopDetector() {
  let windowBytes = 0;
  let windowStart = 0;
  const recentSpeeds = [];

  return {
    record(bytes, now) {
      if (windowStart === 0) windowStart = now;
      windowBytes += bytes;
      const elapsed = now - windowStart;
      if (elapsed < EARLY_STOP_WINDOW_MS) return false;
      const speed = (windowBytes * 8) / (elapsed / 1000);
      recentSpeeds.push(speed);
      windowBytes = 0;
      windowStart = now;
      if (recentSpeeds.length < EARLY_STOP_STABLE_WINDOWS) return false;
      const recent = recentSpeeds.slice(-EARLY_STOP_STABLE_WINDOWS);
      const avg = recent.reduce((a, b) => a + b, 0) / recent.length;
      if (avg <= 0) return false;
      const maxDelta = Math.max(...recent.map((s) => Math.abs(s - avg) / avg));
      return maxDelta < EARLY_STOP_DELTA_THRESHOLD;
    },
  };
}

export function createWarmUpDetector(durationMs) {
  const windowMs = TEST_CONFIG.WARMUP_WINDOW_MS;
  const stabilityThreshold = TEST_CONFIG.WARMUP_STABILITY_THRESHOLD;
  const requiredStableWindows = TEST_CONFIG.WARMUP_REQUIRED_WINDOWS;
  const maxGraceMs = Math.min(
    durationMs * TEST_CONFIG.WARMUP_MAX_GRACE_RATIO,
    TEST_CONFIG.WARMUP_MAX_GRACE_MS,
  );

  let windowBytes = 0;
  let windowStart = 0;
  let detectorStart;
  const recentSpeeds = [];
  let settled = false;

  return {
    settled() {
      return settled;
    },
    record(bytes, now, start = now) {
      if (settled) return;
      if (detectorStart === undefined) {
        detectorStart = start;
        windowStart = start;
      }
      windowBytes += bytes;
      const windowElapsed = now - windowStart;

      if (windowElapsed >= windowMs) {
        const speed = (windowBytes * 8) / (windowElapsed / 1000);
        recentSpeeds.push(speed);
        windowBytes = 0;
        windowStart = now;

        if (recentSpeeds.length >= requiredStableWindows) {
          const recent = recentSpeeds.slice(-requiredStableWindows);
          const avg = recent.reduce((a, b) => a + b, 0) / recent.length;
          if (avg === 0) {
            settled = true;
            return;
          }
          const maxDev = Math.max(
            ...recent.map((s) => Math.abs(s - avg) / avg),
          );
          if (maxDev < stabilityThreshold) settled = true;
        }

        if (now - detectorStart > maxGraceMs) settled = true;
      }
    },
  };
}

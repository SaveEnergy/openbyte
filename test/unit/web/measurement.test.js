import { expect, jest, spyOn, test } from "bun:test";
import { runDownloadTest } from "../../../web/speedtest-http-download.js";
import { runUploadTest } from "../../../web/speedtest-http-upload.js";
import {
  resolveAdaptiveConfig,
  runAdaptiveHTTPTest,
} from "../../../web/speedtest-adaptive.js";
import {
  applyHttpMeasureIntervalTick,
  applyHttpMeasureTick,
  createEarlyStopDetector,
  createProgressReporter,
  createWarmUpDetector,
  measuredIntervalBytes,
} from "../../../web/speedtest-http-shared.js";

function runAdaptive(runWindow, signal = new AbortController().signal) {
  return runAdaptiveHTTPTest({
    config: { ...resolveAdaptiveConfig(), nextHopProtocol: "h2" },
    runWindow,
    signal,
  });
}

test("a slower ramp window ends the search and reuses the fastest stream count", async () => {
  const windows = [];
  const mbps = await runAdaptive(async ({ streams, duration, isRamp }) => {
    windows.push([streams, duration]);
    return isRamp ? { 1: 7800, 2: 12400, 4: 11800 }[streams] : 12000;
  });
  expect(windows).toEqual([[1, 1], [2, 1], [4, 1], [2, 3]]);
  expect(mbps).toBe(12000);
});

test("an overloaded ramp can recover, but a failed measurement propagates", async () => {
  const windows = [];
  const result = runAdaptive(async ({ streams, isRamp }) => {
    windows.push(streams);
    if (!isRamp) throw new Error("measurement failed");
    if (streams === 2) throw new Error("overloaded");
    return 800;
  });
  await expect(result).rejects.toThrow("measurement failed");
  expect(windows).toEqual([1, 2, 1]);
});

test("cancelling after a valid ramp sample prevents the measurement", async () => {
  const controller = new AbortController();
  const windows = [];
  const result = runAdaptive(async ({ streams }) => {
    windows.push(streams);
    controller.abort();
    return 1500;
  }, controller.signal);
  await expect(result).rejects.toMatchObject({ name: "AbortError" });
  expect(windows).toEqual([1]);
});

test("the download deadline aborts a body stalled after headers", async () => {
  const parent = new AbortController();
  let reading;
  const request = spyOn(globalThis, "fetch").mockImplementation(async (_, { signal }) => {
    const body = new ReadableStream({
      pull(controller) {
        reading = signal;
        signal.addEventListener("abort", () => controller.error(signal.reason));
      },
    });
    return new Response(body);
  });
  try {
    const run = runDownloadTest(() => {}, parent.signal, {
      config: { ...resolveAdaptiveConfig(), nextHopProtocol: "h2", rampDuration: 0.05 },
    });
    await expect(run).rejects.toMatchObject({ code: "download.network" });
    expect(reading.aborted).toBe(true);
    expect(parent.signal.aborted).toBe(false);
    expect(request).toHaveBeenCalledTimes(1);
  } finally {
    request.mockRestore();
  }
});

for (const [direction, run] of [["download", runDownloadTest], ["upload", runUploadTest]]) {
  test(`${direction} retries only while the full backoff fits in the window`, async () => {
    jest.useFakeTimers();
    const start = performance.now();
    const attempts = [];
    const request = spyOn(globalThis, "fetch").mockImplementation(async () => {
      attempts.push(performance.now() - start);
      // Fail at 100 ms, then at 950 ms after one full 250 ms backoff.
      await new Promise((resolve) => setTimeout(resolve, attempts.length === 1 ? 100 : 600));
      throw new TypeError("network failure");
    });
    try {
      const parent = new AbortController();
      const result = run(() => {}, parent.signal, {
        config: { ...resolveAdaptiveConfig(), nextHopProtocol: "h2", rampDuration: 1 },
      }).catch((error) => ({ code: error.code, elapsed: performance.now() - start }));
      // The first stream yields for cancellation, but needs no timer to start.
      expect(attempts).toHaveLength(0);
      await Promise.resolve();
      expect(attempts).toEqual([0]);
      await jest.advanceTimersByTimeAsync(1250);
      expect(await result).toEqual({ code: `${direction}.network`, elapsed: 1000 });
      expect(attempts).toEqual([0, 350]);
      expect(parent.signal.aborted).toBe(false);
      expect(jest.getTimerCount()).toBe(0);
    } finally {
      request.mockRestore();
      jest.useRealTimers();
    }
  });
}

test("the download window excludes warm-up bytes while retaining live progress", () => {
  const state = { totalBytes: 0, allBytes: 0, measureStartTime: 0 };
  const detector = createWarmUpDetector(1000);
  const progress = [];
  for (const now of [1, 501, 601]) {
    applyHttpMeasureTick(state, detector, 100, now, (n, time) => progress.push([n, time]));
  }
  expect(state).toEqual({ allBytes: 300, totalBytes: 100, measureStartTime: 501 });
  expect(progress).toEqual([[100, 1], [200, 501], [100, 601]]);
});

test("worker progress uses completion times and reports byte resets immediately", () => {
  const progress = [];
  const report = createProgressReporter((n) => progress.push(n));
  const state = { totalBytes: 0, allBytes: 0, measureStartTime: 0 };
  const detector = createWarmUpDetector(1000);
  applyHttpMeasureIntervalTick(state, detector, 100, 0, 100, report);
  applyHttpMeasureIntervalTick(state, detector, 100, 100, 150, report);
  report(50, 151);
  report(100, 250);
  report(150, 251);
  expect(progress).toEqual([100, 50, 150]);
});

test("only the part of an upload inside the measurement window counts", () => {
  expect(measuredIntervalBytes(1000, 100, 1100, 300, 900)).toBe(600);
  expect(measuredIntervalBytes(1000, 100, 300, 300, 900)).toBe(0);
  expect(measuredIntervalBytes(1000, 900, 1100, 300, 900)).toBe(0);
  expect(measuredIntervalBytes(1000, 400, 400, 300, 900)).toBe(0);
});

test("short parallel uploads count only the overlap after warm-up settles", () => {
  const state = { totalBytes: 0, allBytes: 0, measureStartTime: 0 };
  const warmUp = createWarmUpDetector(1000);
  const context = { startWarmUpAtRequest: true, endTimeRef: { value: 1000 } };
  const tick = (start, end) =>
    applyHttpMeasureIntervalTick(state, warmUp, 500, start, end, () => {}, context);

  tick(0, 350);
  tick(350, 700);
  expect(state).toEqual({ allBytes: 1000, totalBytes: 0, measureStartTime: 700 });
  tick(600, 1100);
  expect(state.totalBytes).toBe(300);
});

test("early stop requires three stable windows after warm-up", () => {
  const state = { totalBytes: 0, allBytes: 0, measureStartTime: 0 };
  const warmUp = createWarmUpDetector(5000);
  const endTimeRef = { value: 5001 };
  const context = { endTimeRef, earlyStop: createEarlyStopDetector() };
  const tick = (bytes, now) =>
    applyHttpMeasureTick(state, warmUp, bytes, now, () => {}, context);

  for (const start of [1, 2001]) {
    tick(500, start);
    tick(500, start + 500);
    tick(1000, start + 1000);
    expect(endTimeRef.value).toBe(5001);
    tick(1000, start + 1500);
  }
  expect(state.measureStartTime).toBe(1501);
  expect(endTimeRef.value).toBe(3501);
});

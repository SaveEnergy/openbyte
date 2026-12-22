import { expect, spyOn, test } from "bun:test";
import { createUploadPayloadBuilder, runUploadTest } from "../../../web/speedtest-http-upload.js";
import { resolveAdaptiveConfig } from "../../../web/speedtest-adaptive.js";

// A single serialized link with a fixed response delay. Advance the
// clock by the size of the real Blob, including any overshoot past a window.
async function simulateUpload(
  rampMbps, measureMbps, rttMs = 20, idleLatencyMs = rttMs,
  {
    limit = Infinity, protocol = "http/1.1", measureDuration, measureDelays,
    cancelAtPost, firstReadMs,
  } = {},
) {
  const controller = new AbortController();
  let now = 1;
  let measuring = false;
  let firstProgressMs;
  const rampSizes = [];
  const sizes = [];
  const clock = spyOn(performance, "now").mockImplementation(() => now);
  const post = spyOn(globalThis, "fetch").mockImplementation(async (_, { body }) => {
    const rate = measuring ? measureMbps : rampMbps;
    (measuring ? sizes : rampSizes).push(body.size);
    if (measuring && sizes.length === cancelAtPost) {
      controller.abort();
      throw controller.signal.reason;
    }
    if (body.size > limit) {
      now += rttMs;
      return new Response(null, { status: 413 });
    }
    now += rttMs + body.size * 8 / rate / 1000;
    if (measuring) now += measureDelays?.[sizes.length - 1] ?? 0;
    const duration = !measuring && rampSizes.length === 1 ? firstReadMs : undefined;
    return Response.json({ bytes: body.size, duration_ms: duration });
  });
  try {
    const progress = (bytes) => {
      if (bytes > 0) firstProgressMs ??= now - 1;
    };
    const mbps = await runUploadTest(progress, controller.signal, {
      config: {
        ...resolveAdaptiveConfig(), nextHopProtocol: protocol,
        maxStreams: 1, idleLatencyMs,
        ...(measureDuration && { measureDuration, measureDurationOverridden: true }),
      },
      onMeasureStart: () => { measuring = true; },
    });
    return { mbps, sizes, rampSizes, firstProgressMs };
  } finally {
    post.mockRestore();
    clock.mockRestore();
  }
}

test("the first sample arrives within the ramp even at 128 kbps", async () => {
  const { firstProgressMs, rampSizes, mbps, sizes } = await simulateUpload(0.128, 0.128);
  expect(firstProgressMs).toBeLessThan(300);
  expect(rampSizes[0]).toBe(4 * 1024);
  expect(sizes.length).toBeGreaterThan(4);
  expect(mbps).toBeGreaterThan(0.11);
  expect(mbps).toBeLessThanOrEqual(0.128);
});

test("a probe that outlasts the ramp still leads to measurable slow uploads", async () => {
  const { firstProgressMs, mbps, sizes } = await simulateUpload(0.032, 0.032);
  expect(firstProgressMs).toBeGreaterThan(1000);
  expect(sizes.length).toBeGreaterThan(4);
  expect(mbps).toBeGreaterThan(0.028);
  expect(mbps).toBeLessThanOrEqual(0.032);
});

test("a slow one-second upload shrinks only the warm-up POST", async () => {
  const { mbps, sizes } = await simulateUpload(0.032, 0.032, 350, 1400, {
    protocol: "h2",
    measureDuration: 1,
  });
  expect(sizes).toHaveLength(2);
  expect(sizes[0]).toBeLessThan(sizes[1]);
  expect(sizes[1]).toBe(4096);
  // The full-size POST finishes beyond the deadline. The measured part
  // must still include its response wait and exclude the smaller POST.
  const bodyMs = sizes[1] * 8 / 32;
  expect(mbps).toBeCloseTo(0.032 * bodyMs / (bodyMs + 350), 6);
});

test("cancelling after the smaller warm-up POST discards the measurement", async () => {
  const run = simulateUpload(0.032, 0.032, 350, 1400, {
    protocol: "h2",
    measureDuration: 1,
    cancelAtPost: 2,
  });
  await expect(run).rejects.toMatchObject({ name: "AbortError" });
});

test("high latency sizes the body without removing RTT from the result", async () => {
  const { rampSizes, sizes, mbps } = await simulateUpload(1000, 1000, 150);
  expect(rampSizes.slice(0, 3)).toEqual([4096, 65536, 1024 * 1024]);
  expect(Math.max(...rampSizes)).toBe(1024 * 1024);
  expect(sizes[0]).toBeGreaterThan(16 * 1024 * 1024);
  const bodyMs = sizes[0] * 8 / 1_000_000;
  expect(mbps).toBeCloseTo((1000 * bodyMs) / (bodyMs + 150), 5);
});

test("small RTT changes keep fast upload probes growing without an idle estimate", async () => {
  const config = { protocol: "h2" };
  const a = await simulateUpload(1000, 1000, 115.3, 0, config);
  const b = await simulateUpload(1000, 1000, 115.4, 0, config);
  expect(b.rampSizes).toEqual(a.rampSizes);
  expect(b.rampSizes.at(-1)).toBe(1024 * 1024);
  expect(b.sizes[0]).toBe(a.sizes[0]);
  const bodyMs = b.sizes[0] * 8 / 1_000_000;
  expect(b.mbps).toBeCloseTo(1000 * bodyMs / (bodyMs + 115.4), 5);
});

test("a slow upload can shrink the first probe even without an idle estimate", async () => {
  const { rampSizes, mbps } = await simulateUpload(0.128, 0.128, 20, 0);
  expect(rampSizes[1]).toBeLessThan(rampSizes[0]);
  expect(mbps).toBeGreaterThan(0.11);
  expect(mbps).toBeLessThanOrEqual(0.128);
});

test("a short upload keeps a measured sample when a fast start slows down", async () => {
  const { mbps } = await simulateUpload(5, 4, 80, 20, { measureDuration: 1 });
  expect(mbps).toBeGreaterThan(0);
  expect(mbps).toBeLessThanOrEqual(4);
});

test("a one-second upload excludes both warm-up POSTs and clips the slower third", async () => {
  const { mbps, sizes } = await simulateUpload(5, 5, 160, 160, {
    measureDuration: 1,
    measureDelays: [0, 0, 100],
  });
  expect(sizes).toHaveLength(3);
  // Only the third POST overlaps the measured interval. Its extra 100 ms
  // must affect the result even though it finishes after the deadline.
  const bodyMs = sizes[2] * 8 / 5000;
  expect(mbps).toBeCloseTo(5 * bodyMs / (bodyMs + 260), 5);
});

test("a stale high latency estimate cannot keep inflating upload bodies", async () => {
  const { rampSizes, sizes, mbps } = await simulateUpload(1, 1, 20, 1000);
  expect(Math.max(...rampSizes)).toBeLessThanOrEqual(64 * 1024);
  expect(sizes.length).toBeGreaterThan(4);
  expect(mbps).toBeGreaterThan(0.9);
  expect(mbps).toBeLessThanOrEqual(1);
});

test("a slow server read limits probe growth when idle latency exceeds the whole POST", async () => {
  const run = (firstReadMs, measureDuration, idleMs = 700) =>
    simulateUpload(0.128, 0.128, 175, idleMs, { firstReadMs, measureDuration });
  const { rampSizes, sizes, mbps } = await run(256);
  expect(rampSizes).toEqual([4096, 32768]);
  const bodyMs = sizes[0] * 8 / 128;
  expect(mbps).toBeCloseTo(0.128 * bodyMs / (bodyMs + 175), 6);

  // Missing, fast, or impossible read times cannot establish a slow uplink.
  for (const ms of [undefined, 0, 249, 432, "256"]) {
    expect((await run(ms)).rampSizes).toEqual([4096, 65536]);
  }
  expect((await run(250)).rampSizes).toEqual([4096, 32768]);
  expect((await run(256, 5, 430)).rampSizes).toEqual([4096, 65536]);
  expect((await run(256, 1)).rampSizes).toEqual([4096, 65536]);
});

test("a slow ramp sizes the payload but never supplies the reported upload rate", async () => {
  for (const ramp of [5, 10, 20]) {
    const { mbps, sizes } = await simulateUpload(ramp, ramp * 0.8);
    expect(sizes.length).toBeGreaterThan(4);
    expect(sizes[0]).toBeLessThan(2 * 1024 * 1024);
    expect(mbps).toBeGreaterThan(ramp * 0.7);
    expect(mbps).toBeLessThanOrEqual(ramp * 0.81);
  }
});

test("fast HTTP/1.1 uploads grow beyond the probe without a POST per MiB", async () => {
  const { mbps, sizes, rampSizes } = await simulateUpload(25000, 25000, 1);
  const mib = 1024 * 1024;
  expect(rampSizes.slice(0, 3)).toEqual([4096, 65536, mib]);
  expect(Math.max(...rampSizes)).toBe(8 * mib);
  expect(rampSizes.length).toBeLessThan(300);
  expect(mbps).toBeGreaterThan(23000);
  expect(mbps).toBeLessThanOrEqual(25000);
  expect(sizes[0]).toBeGreaterThan(8 * 1024 * 1024);
  expect(Math.max(...sizes)).toBeLessThanOrEqual(64 * 1024 * 1024);
});

test("HTTP/2 keeps small ramp probes before large measurement bodies", async () => {
  const { rampSizes, sizes } = await simulateUpload(25000, 25000, 20, 20, { protocol: "h2" });
  expect(Math.max(...rampSizes)).toBe(1024 * 1024);
  expect(sizes[0]).toBeGreaterThan(8 * 1024 * 1024);
});

test("a short HTTP/1.1 measurement spends less time waiting for acknowledgements", async () => {
  const { sizes, mbps } = await simulateUpload(1000, 1000, 10, 10, { measureDuration: 1 });
  expect(sizes[0]).toBeGreaterThan(1024 * 1024);
  expect(sizes[0]).toBeLessThanOrEqual(8 * 1024 * 1024);
  // The result must still include the 10 ms response wait for each POST.
  const bodyMs = sizes[0] * 8 / 1e6;
  expect(mbps).toBeCloseTo(1000 * bodyMs / (bodyMs + 10), 5);
});

test("a proxy rejecting larger batches caps the rest of that run", async () => {
  const mib = 1024 * 1024;
  const { rampSizes, sizes, mbps } = await simulateUpload(1000, 1000, 5, 5, { limit: mib });
  expect(rampSizes.filter((n) => n > mib)).toHaveLength(1);
  expect(Math.max(...sizes)).toBe(mib);
  expect(mbps).toBeCloseTo(mib * 8 / (5 + mib * 8 / 1e6) / 1000, 5);
});

test("one upload test reuses a bounded random source for exact-size bodies", async () => {
  const mib = 1024 * 1024;
  const build = createUploadPayloadBuilder();
  const random = spyOn(crypto, "getRandomValues");
  try {
    const probe = build(mib);
    expect(build(mib)).toBe(probe);
    const smaller = build(65536);
    expect(smaller.size).toBe(65536);
    expect(random.mock.calls.length).toBe(16);
    const large = build(60 * mib + 65536);
    expect(large.size).toBe(60 * mib + 65536);
    expect(build(64 * mib).size).toBe(64 * mib);
    expect(random.mock.calls.length).toBe(64);
    const prefix = await smaller.arrayBuffer();
    expect(await large.slice(-65536).arrayBuffer()).toEqual(prefix);
    expect(await large.slice(mib, mib + 65536).arrayBuffer()).not.toEqual(prefix);
    expect(await createUploadPayloadBuilder()(65536).arrayBuffer()).not.toEqual(prefix);
  } finally {
    random.mockRestore();
  }
});

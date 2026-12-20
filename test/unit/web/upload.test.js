import { expect, spyOn, test } from "bun:test";
import { runUploadTest } from "../../../web/speedtest-http-upload.js";
import { resolveAdaptiveConfig } from "../../../web/speedtest-adaptive.js";

// A single serialized link with a fixed 20 ms response delay. Advance the
// clock by the size of the real Blob, including any overshoot past a window.
async function simulateUpload(rampMbps, measureMbps) {
  let now = 1;
  let measuring = false;
  const sizes = [];
  const clock = spyOn(performance, "now").mockImplementation(() => now);
  const post = spyOn(globalThis, "fetch").mockImplementation(async (_, { body }) => {
    const rate = measuring ? measureMbps : rampMbps;
    if (measuring) sizes.push(body.size);
    now += 20 + body.size * 8 / rate / 1000;
    return Response.json({ bytes: body.size });
  });
  try {
    const mbps = await runUploadTest(() => {}, new AbortController().signal, {
      config: { ...resolveAdaptiveConfig(), nextHopProtocol: "h2", maxStreams: 1 },
      onMeasureStart: () => { measuring = true; },
    });
    return { mbps, sizes };
  } finally {
    post.mockRestore();
    clock.mockRestore();
  }
}

test("a slow ramp sizes the payload but never supplies the reported upload rate", async () => {
  for (const ramp of [5, 10, 20]) {
    const { mbps, sizes } = await simulateUpload(ramp, ramp * 0.8);
    expect(sizes.length).toBeGreaterThan(4);
    expect(sizes[0]).toBeLessThan(2 * 1024 * 1024);
    expect(mbps).toBeGreaterThan(ramp * 0.7);
    expect(mbps).toBeLessThanOrEqual(ramp * 0.81);
  }
});

test("fast uploads still use large reusable requests within the payload cap", async () => {
  const { mbps, sizes } = await simulateUpload(25000, 25000);
  expect(mbps).toBeGreaterThan(0);
  expect(sizes[0]).toBeGreaterThan(8 * 1024 * 1024);
  expect(Math.max(...sizes)).toBeLessThanOrEqual(64 * 1024 * 1024);
});

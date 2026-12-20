/** One-shot worker data plane for one browser HTTP speed-test direction. */

// Fetch the shared code and both directions in parallel when GO starts the
// first worker. The second worker can reuse the versioned HTTP cache.
import { createProgressReporter } from "./speedtest-http-shared.js";
import { runDownloadTest } from "./speedtest-http-download.js";
import { runUploadTest } from "./speedtest-http-upload.js";

function post(type, payload = {}) {
  globalThis.postMessage({ type, ...payload });
}

function serializeError(error) {
  return {
    name: error?.name || "Error",
    code: error?.code || "worker.failed",
  };
}

async function runSpeedTest({ direction, config }) {
  try {
    if (direction !== "download" && direction !== "upload") {
      throw new Error("Unknown speed test direction");
    }
    const run = direction === "download" ? runDownloadTest : runUploadTest;
    const mbps = await run(
      createProgressReporter((bytes) => post("progress", { bytes })),
      new AbortController().signal,
      {
        config,
        onPhase: (stage, streams, info) =>
          post("phase", { stage, streams, ...info }),
        onMeasureStart: (streams, duration) =>
          post("measureStart", { streams, duration }),
      },
    );
    post("result", { mbps });
  } catch (error) {
    post("error", serializeError(error));
  }
}

globalThis.addEventListener(
  "message",
  (event) => {
    if (event.origin !== "" && event.origin !== globalThis.location.origin) {
      return;
    }
    void runSpeedTest(event.data || {});
  },
  { once: true },
);

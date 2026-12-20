const { defineConfig } = require("@playwright/test");
const path = require("node:path");

// GHA: cap parallelism (typical 2 vCPU); reduces contention vs default. Local: Playwright default (CPU-based).
// Override in any env: PLAYWRIGHT_WORKERS=1 bunx playwright test
function resolvePlaywrightWorkers() {
  const raw = process.env.PLAYWRIGHT_WORKERS;
  if (raw != null && raw !== "") {
    return Number.parseInt(raw, 10);
  }
  if (process.env.GITHUB_ACTIONS) {
    return 2;
  }
  return undefined;
}

const workers = resolvePlaywrightWorkers();

if (
  process.env.PLAYWRIGHT_WORKERS != null &&
  process.env.PLAYWRIGHT_WORKERS !== "" &&
  (!Number.isFinite(workers) || workers < 1)
) {
  throw new Error(
    `invalid PLAYWRIGHT_WORKERS: ${JSON.stringify(process.env.PLAYWRIGHT_WORKERS)}`,
  );
}

module.exports = defineConfig({
  testDir: "test/e2e/ui",
  // Independent browser contexts let workers split the slow transfer tests.
  fullyParallel: true,
  timeout: 90_000,
  expect: {
    timeout: 15_000,
  },
  workers,
  use: {
    baseURL: "http://127.0.0.1:8080",
    trace: "on-first-retry",
    viewport: { width: 1280, height: 720 },
  },
  webServer: {
    // env (not a shell prefix) keeps the command portable across platforms.
    command: "go run ./scripts/build-web && go run -overlay=bin/web/overlay.json ./cmd/openbyte",
    env: {
      BIND_ADDRESS: "127.0.0.1",
      PORT: "8080",
      DATA_DIR: path.join(__dirname, ".playwright", "data"),
    },
    url: "http://127.0.0.1:8080/health",
    timeout: 120_000,
    reuseExistingServer: false,
  },
});

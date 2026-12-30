const { test, expect } = require("@playwright/test");
const pingRoute = /\/api\/v1\/ping(?:\?.*)?$/;

test.describe("openByte UI regressions", () => {
  test("keeps GO disabled until the server probe succeeds", async ({ page }) => {
    const probe = Promise.withResolvers();
    await page.route(pingRoute, async (route) => {
      await probe.promise;
      await route.fulfill({
        status: 503,
        contentType: "application/json",
        body: JSON.stringify({ error: "offline" }),
      });
    });

    await page.goto("/");
    await expect(page.locator("#startBtn")).toBeDisabled();
    const hint = page.locator(".start-btn-hint");
    await expect(hint).toBeVisible();
    await expect(hint).toContainText("Connecting");
    probe.resolve();
    await expect(hint).toContainText("retrying");
    await expect(hint).toBeVisible();
    await expect(page.locator("#startBtn")).toHaveAccessibleDescription(
      "Offline Automatically retrying…",
    );

    await page.evaluate(() => {
      const button = document.getElementById("startBtn");
      button.disabled = false;
      button.click();
    });
    await expect(page.locator("#idleState")).toBeVisible();
    await expect(page.locator("#testingState")).toBeHidden();

    await page.unroute(pingRoute);
    await page.evaluate(async () => {
      const { checkServer } = await import(new URL("network.js", document.scripts[0].src));
      await checkServer();
    });
    await expect(page.locator("#startStatus")).toHaveText("Ready");
    await expect(page.locator("#retryHint")).toBeHidden();
    await expect(page.locator("#startBtn")).toHaveAccessibleDescription("Ready");
    await expect(page.locator("#errorToast")).toBeHidden();
    await expect(page.locator("#startBtn")).toHaveAccessibleName("GO — Start speed test");
  });

  test("does not refresh a completed result's public IP", async ({ page }) => {
    await page.goto("/");
    await page.route(pingRoute, async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/json",
        body: JSON.stringify({ client_ip: "203.0.113.99" }),
      });
    });

    const networkInfo = await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      const { checkServer, updateNetworkDisplay } = await import(new URL("network.js", document.scripts[0].src));
      state.phase = "results";
      state.isRunning = false;
      state.networkInfo.ipv4 = "198.51.100.42";
      state.networkInfo.complete = true;
      updateNetworkDisplay();
      await checkServer();
      return {
        ipv4: state.networkInfo.ipv4,
        rendered: document.getElementById("networkIPv4").textContent,
      };
    });

    expect(networkInfo).toEqual({
      ipv4: "198.51.100.42",
      rendered: "198.51.100.42",
    });
  });

  test("an in-flight readiness probe can disable the next run", async ({
    page,
  }) => {
    let probeStarted = false;
    let releaseProbe;
    const probeGate = new Promise((resolve) => {
      releaseProbe = resolve;
    });
    await page.goto("/");
    await page.route(pingRoute, async (route) => {
      probeStarted = true;
      await probeGate;
      await route.fulfill({
        status: 503,
        contentType: "application/json",
        body: JSON.stringify({ error: "offline" }),
      });
    });

    await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      const { checkServer } = await import(new URL("network.js", document.scripts[0].src));
      state.phase = "idle";
      state.isRunning = false;
      globalThis.__inFlightReadiness = checkServer();
    });
    await expect.poll(() => probeStarted).toBe(true);
    await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      state.phase = "latency";
      state.isRunning = true;
    });
    releaseProbe();
    await page.evaluate(() => globalThis.__inFlightReadiness);

    const readiness = await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      return state.serverOnline;
    });
    expect(readiness).toBe(false);
    await expect(page.locator("#startBtn")).toBeDisabled();
  });

  test("delayed startup probes can finish during the first test", async ({
    page,
    baseURL,
  }) => {
    await page.route(pingRoute, async (route) => {
      const hostname = new URL(route.request().url()).hostname;
      const isCrossProbe = hostname.startsWith("v4.") || hostname.startsWith("v6.");
      if (isCrossProbe) {
        await new Promise((resolve) => setTimeout(resolve, 1000));
      }
      await route.fulfill({
        status: 200,
        headers: { "Access-Control-Allow-Origin": "*" },
        contentType: "application/json",
        body: JSON.stringify({
          client_ip: hostname.startsWith("v6.")
            ? "2001:db8::99"
            : "198.51.100.99",
        }),
      });
    });
    const testURL = new URL(
      "/?maxStreams=1&measureDuration=1&rampDuration=1",
      baseURL,
    );
    testURL.hostname = "openbyte.localhost";
    await page.goto(testURL.href);
    await page.locator("#startBtn").click();
    await expect(page.locator("#testingState")).toBeVisible();
    await expect
      .poll(() =>
        page.evaluate(async () => (await import(new URL("state.js", document.scripts[0].src))).state.networkInfo.ipv6),
      )
      .toBe("2001:db8::99");
    await page.locator("#cancelBtn").click();
  });

  test("unbranded pages never request the brand logo", async ({ page }) => {
    const logoRequests = [];
    page.on("request", (request) => {
      if (request.url().includes("/branding/logo")) {
        logoRequests.push(request.url());
      }
    });

    await page.goto("/");
    await expect(page.locator(".brand-wordmark")).toBeVisible();
    await expect(page.locator(".brand-logo")).toBeHidden();
    expect(await page.locator(".brand-logo").getAttribute("src")).toBeNull();
    expect(logoRequests).toEqual([]);
  });

  test("failed probe hosts are skipped in memory but never persisted", async ({
    page,
    baseURL,
  }) => {
    const crossProbeRequests = [];
    await page.route(pingRoute, async (route) => {
      const url = new URL(route.request().url());
      if (url.hostname.startsWith("v4.") || url.hostname.startsWith("v6.")) {
        crossProbeRequests.push(url.hostname);
        await route.abort("failed");
        return;
      }
      await route.fulfill({
        status: 200,
        headers: { "Access-Control-Allow-Origin": "*" },
        contentType: "application/json",
        body: JSON.stringify({ client_ip: "198.51.100.7" }),
      });
    });

    const testURL = new URL("/", baseURL);
    testURL.hostname = "openbyte.localhost";
    await page.goto(testURL.href);
    await expect(page.locator("#idleNetworkInfo")).toHaveAttribute(
      "aria-busy",
      "false",
    );
    expect(crossProbeRequests.sort()).toEqual([
      "v4.openbyte.localhost",
      "v6.openbyte.localhost",
    ]);

    const persisted = await page.evaluate(() => ({
      local: localStorage.getItem("openbyte-probe-skip"),
      session: sessionStorage.getItem("openbyte-probe-skip"),
    }));
    expect(persisted).toEqual({ local: null, session: null });

    crossProbeRequests.length = 0;
    await page.evaluate(async () => {
      const { detectNetworkInfo } = await import(new URL("network.js", document.scripts[0].src));
      await detectNetworkInfo();
    });
    expect(crossProbeRequests).toEqual([]);
  });

  test("theme choices still apply when storage is unavailable", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      for (const method of ["getItem", "setItem", "removeItem"]) {
        Object.defineProperty(Storage.prototype, method, {
          configurable: true,
          value() {
            throw new DOMException("Storage blocked", "SecurityError");
          },
        });
      }
    });
    await page.goto("/");
    const html = page.locator("html");

    await page.locator(".preferences-trigger").click();
    await page.locator('.theme-option:has(input[value="light"])').click();
    await expect(html).toHaveAttribute("data-theme", "light");
    await page.locator('.theme-option:has(input[value="dark"])').click();
    await expect(html).toHaveAttribute("data-theme", "dark");
    await page.locator('.theme-option:has(input[value="system"])').click();
    await expect(html).not.toHaveAttribute("data-theme", /.+/);
  });

  test("capped-ramp progress stays truthful", async ({ page }) => {
    await page.goto("/");
    const result = await page.evaluate(async () => {
      const { runAdaptiveHTTPTest } = await import(new URL("speedtest-adaptive.js", document.scripts[0].src));
      const phases = [];
      await runAdaptiveHTTPTest({
        signal: new AbortController().signal,
        config: {
          maxStreams: 6,
          rampDuration: 1,
          measureDuration: 1,
          measureDurationOverridden: true,
          gainThreshold: 0.08,
          nextHopProtocol: "http/1.1",
        },
        runWindow: async ({ streams }) => streams * 100,
        onPhase: (stage, streams, info) => {
          if (stage === "saturating") {
            phases.push({ streams, maxWindows: info.maxWindows });
          }
        },
      });
      return phases;
    });

    expect(result).toEqual([
      { streams: 1, maxWindows: 4 },
      { streams: 2, maxWindows: 4 },
      { streams: 4, maxWindows: 4 },
      { streams: 6, maxWindows: 4 },
    ]);
  });

  test("native sharing keeps separate links for the two address choices", async ({
    page, request,
  }) => {
    await page.addInitScript(() => {
      globalThis.linkURLs = [];
      globalThis.clipboardWrites = [];
      Object.defineProperty(navigator, "share", {
        value: async ({ url }) => {
          globalThis.linkURLs.push(url);
          if (globalThis.linkURLs.length === 2) throw new DOMException("Dismissed", "AbortError");
        },
      });
      Object.defineProperty(navigator, "clipboard", {
        value: { writeText: async (url) => globalThis.clipboardWrites.push(url) },
      });
    });
    await page.goto("/");
    await expect(page.locator("#startBtn")).toBeEnabled();
    await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      const { showResults } = await import(new URL("ui.js", document.scripts[0].src));
      state.phase = "results";
      state.networkInfo = { ipv4: "192.0.2.6", ipv6: "2001:db8::6", complete: true };
      state.latencyResult = 19;
      state.downloadLatency = 65;
      showResults();
    });
    await page.getByRole("button", { name: "Share", exact: true }).click();
    const share = page.locator("#shareLink");
    const include = page.locator("#includeIPs");
    await expect(share).toHaveAccessibleName("Share link");
    await expect(include).not.toBeChecked();
    await expect(page.locator("#latencyChangeResult")).toHaveText("+46 ms");
    await expect(page.locator("#shareNotice")).toBeHidden();
    await share.click();
    await expect(share).toBeEnabled();
    await include.check();
    await expect(share).toHaveAccessibleDescription(/public IP addresses/);
    await expect(page.locator("#shareNotice")).toBeVisible();
    await share.click();
    await expect(share).toBeEnabled();
    await include.uncheck();
    await share.click();
    await expect(share).toBeEnabled();
    const links = await page.evaluate(() => globalThis.linkURLs);
    expect(links).toHaveLength(3);
    expect(links[0]).toBe(links[2]);
    expect(links[0]).not.toBe(links[1]);
    expect(await page.evaluate(() => globalThis.clipboardWrites)).toEqual([]);
    const read = async (url) => (await request.get("/api/v1" + new URL(url).pathname)).json();
    expect(await read(links[0])).toMatchObject({ ipv4: "", ipv6: "" });
    expect(await read(links[1])).toMatchObject({ ipv4: "192.0.2.6", ipv6: "2001:db8::6" });

    await include.check();
    await page.locator("#closeShare").click();
    await page.locator("#restartBtn").click();
    await expect(include).not.toBeChecked();
    await page.locator("#cancelBtn").click();
    await page.goto(links[0]);
    await expect(page.locator("#latencyChangeResult")).toHaveText("+46 ms");
    await expect(page.locator(".addresses")).toBeHidden();
  });

  test("copy fallback keeps a failed save inline until retry", async ({ page }) => {
    await page.addInitScript(() => {
      Object.defineProperty(navigator, "share", { value: undefined });
      Object.defineProperty(navigator, "clipboard", {
        value: { writeText: async (url) => { globalThis.copiedURL = url; } },
      });
    });
    await page.route("**/api/v1/results", (route) => route.fulfill({ status: 503 }), { times: 1 });
    await page.goto("/");
    await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      const { showResults } = await import(new URL("ui.js", document.scripts[0].src));
      state.phase = "results";
      showResults();
    });
    await page.locator("#shareBtn").click();
    const copy = page.getByRole("button", { name: "Copy link" });
    await copy.click();
    await expect(page.locator(".card-tools + .inline-error")).toBeVisible();
    await copy.click();
    await expect(page.locator(".inline-error")).toBeHidden();
    await expect(page.locator("#cardPanel #successToast")).toBeVisible();
    await expect(page.locator("#successToast")).toHaveText(/Link copied/);
    expect(await page.evaluate(() => globalThis.copiedURL)).toMatch(/\/results\/[a-zA-Z0-9]{8}$/);
  });

  test("link sharing falls back when gesture-gated APIs reject", async ({
    page,
    baseURL,
  }) => {
    let saveRequests = 0;
    await page.addInitScript(() => {
      globalThis.__shareFallback = { clipboard: 0, share: 0, prompts: [] };
      Object.defineProperty(navigator, "clipboard", {
        configurable: true,
        value: {
          async writeText() {
            globalThis.__shareFallback.clipboard += 1;
            throw new DOMException("Clipboard blocked", "NotAllowedError");
          },
        },
      });
      Object.defineProperty(navigator, "share", {
        configurable: true,
        value: async () => {
          globalThis.__shareFallback.share += 1;
          throw new DOMException("Activation expired", "NotAllowedError");
        },
      });
      globalThis.prompt = (message, value) => {
        globalThis.__shareFallback.prompts.push({ message, value });
        return null;
      };
    });
    await page.route("**/api/v1/results", async (route) => {
      saveRequests += 1;
      await new Promise((resolve) => setTimeout(resolve, 100));
      await route.fulfill({
        status: 201,
        contentType: "application/json",
        body: JSON.stringify({ id: "ABCD1234" }),
      });
    });
    await page.goto("/");
    await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      state.phase = "results";
      state.runGeneration = 1;
      state.downloadResult = 100;
      state.uploadResult = 20;
      document.getElementById("idleState").classList.add("hidden");
      document.getElementById("resultsState").classList.remove("hidden");
      document.getElementById("shareBtn").classList.remove("hidden");
    });

    expect(saveRequests).toBe(0);
    await page.locator("#shareBtn").click();
    await page.locator("#shareLink").click();
    await expect.poll(() => saveRequests).toBe(1);
    await expect
      .poll(() => page.evaluate(() => globalThis.__shareFallback))
      .toEqual({
        clipboard: 1,
        share: 1,
        prompts: [
          {
            message: "Copy this link:",
            value: new URL("/results/ABCD1234", baseURL).href,
          },
        ],
      });
  });

  test("ignores a stale share response from a previous run", async ({ page }) => {
    let saveRequests = 0;
    let releaseFirst;
    const firstGate = new Promise((resolve) => {
      releaseFirst = resolve;
    });
    await page.route("**/api/v1/results", async (route) => {
      const requestNumber = ++saveRequests;
      if (requestNumber === 1) await firstGate;
      await route.fulfill({
        status: 201,
        contentType: "application/json",
        body: JSON.stringify({
          id: requestNumber === 1 ? "OLDID123" : "NEWID123",
        }),
      });
    });
    await page.goto("/");

    await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      const { saveAndEnableShare } = await import(new URL("openbyte.js", document.scripts[0].src));
      state.phase = "results";
      state.runGeneration = 10;
      state.shareSavePromise = null;
      globalThis.__oldShareSave = saveAndEnableShare();
    });
    await expect.poll(() => saveRequests).toBe(1);
    await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      const { saveAndEnableShare } = await import(new URL("openbyte.js", document.scripts[0].src));
      state.runGeneration = 11;
      state.resultId = null;
      state.shareSavePromise = null;
      globalThis.__newShareSave = saveAndEnableShare();
    });
    await expect.poll(() => saveRequests).toBe(2);
    await page.evaluate(() => globalThis.__newShareSave);

    releaseFirst();
    const finalState = await page.evaluate(async () => {
      await globalThis.__oldShareSave;
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      return {
        resultId: state.resultId,
        saving: state.shareSavePromise !== null,
      };
    });
    expect(finalState).toEqual({ resultId: "NEWID123", saving: false });
  });

  test("a delayed aborted run cannot cancel its replacement", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      const originalFetch = globalThis.fetch.bind(globalThis);
      let heldFirstMeasurement = false;
      globalThis.__delayedAbort = { entered: false, released: false };
      globalThis.fetch = (input, init) => {
        const url = typeof input === "string" ? input : input.url;
        const isMeasurementPing =
          url.includes("/api/v1/ping") &&
          init?.method === "GET" &&
          init?.cache !== "no-store";
        if (!heldFirstMeasurement && isMeasurementPing) {
          heldFirstMeasurement = true;
          globalThis.__delayedAbort.entered = true;
          return new Promise((_, reject) => {
            const rejectLater = () => {
              setTimeout(() => {
                globalThis.__delayedAbort.released = true;
                reject(new DOMException("Aborted", "AbortError"));
              }, 700);
            };
            if (init.signal.aborted) rejectLater();
            else {
              init.signal.addEventListener("abort", rejectLater, { once: true });
            }
          });
        }
        return originalFetch(input, init);
      };
    });
    await page.goto("/?maxStreams=1&measureDuration=1&rampDuration=1");
    await page.locator("#startBtn").click();
    await expect
      .poll(() => page.evaluate(() => globalThis.__delayedAbort.entered))
      .toBe(true);

    await page.evaluate(() => {
      document.getElementById("cancelBtn").click();
      document.getElementById("startBtn").click();
    });
    await expect
      .poll(() => page.evaluate(() => globalThis.__delayedAbort.released))
      .toBe(true);
    const restartedRun = await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      return {
        phase: state.phase,
        isRunning: state.isRunning,
        aborted: state.abortController?.signal.aborted,
      };
    });
    expect(restartedRun.phase).not.toBe("idle");
    expect(restartedRun.isRunning).toBe(true);
    expect(restartedRun.aborted).toBe(false);
    await expect(page.locator("#resultsState")).toBeVisible({
      timeout: 60_000,
    });
  });

  test("light-theme labels and controls meet contrast and target sizes", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await page.addInitScript(() => {
      localStorage.setItem("openbyte-history-enabled", "true");
      localStorage.setItem("openbyte-history", JSON.stringify([
        { ts: Date.now(), down: 100, up: 20 }, { ts: Date.now() - 60000, down: 98, up: 10 },
      ]));
    });
    await page.goto("/");
    await page.locator("#historySection summary").click();
    const audit = await page.evaluate(() => {
      const rgb = (value) => value.match(/[\d.]+/g).slice(0, 3).map(Number);
      const luminance = (value) => {
        const channels = rgb(value).map((channel) => {
          const normalized = channel / 255;
          return normalized <= 0.04045
            ? normalized / 12.92
            : ((normalized + 0.055) / 1.055) ** 2.4;
        });
        return (
          0.2126 * channels[0] +
          0.7152 * channels[1] +
          0.0722 * channels[2]
        );
      };
      const contrast = (foreground, background) => {
        const values = [luminance(foreground), luminance(background)].sort(
          (a, b) => b - a,
        );
        return (values[0] + 0.05) / (values[1] + 0.05);
      };

      const compare = document.querySelector("button.history-reading").getBoundingClientRect();
      const remove = document.querySelector(".history-remove").getBoundingClientRect();
      document.documentElement.dataset.theme = "light";
      document.getElementById("idleState").classList.add("hidden");
      document.getElementById("resultsState").classList.remove("hidden");
      const badge = document.getElementById("bufferbloatResult");
      badge.classList.add("bb-good");
      const background = getComputedStyle(document.body).backgroundColor;
      const preferencesRect = document
        .querySelector(".preferences-trigger")
        .getBoundingClientRect();
      const summaryRect = document
        .querySelector(".stats-help summary")
        .getBoundingClientRect();
      return {
        badgeContrast: contrast(getComputedStyle(badge).color, background),
        historyTarget: Math.min(compare.height, remove.width, remove.height),
        separateTargets: compare.right <= remove.left,
        summaryHeight: summaryRect.height,
        preferencesHeight: preferencesRect.height,
        preferencesWidth: preferencesRect.width,
      };
    });

    expect(audit.badgeContrast).toBeGreaterThanOrEqual(4.5);
    expect(audit.historyTarget).toBeGreaterThanOrEqual(44);
    expect(audit.separateTargets).toBe(true);
    expect(audit.summaryHeight).toBeGreaterThanOrEqual(44);
    expect(audit.preferencesHeight).toBeGreaterThanOrEqual(44);
    expect(audit.preferencesWidth).toBeGreaterThanOrEqual(44);
  });

  test("syncs theme-color across light, dark and system modes and keeps live-to-result trace height continuous", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.emulateMedia({ colorScheme: "dark", reducedMotion: "reduce" });
    await page.goto("/");
    await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute("content", "#0e1219");

    await page.emulateMedia({ colorScheme: "light" });
    await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute("content", "#f9fafc");

    await page.locator(".preferences-trigger").click();
    await page.locator('input[name="themeMode"][value="dark"]').check({ force: true });
    await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute("content", "#0e1219");
    await page.locator('input[name="themeMode"][value="light"]').check({ force: true });
    await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute("content", "#f9fafc");
    await page.keyboard.press("Escape");

    // Verify smooth cubic spline paths and zero trace-height jump on completion.
    const traceMetrics = await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      ui.showState("testing");
      ui.setTestPhase("download");
      for (const [p, v] of [[10, 120], [35, 340], [65, 310], [95, 355]]) {
        ui.updateProgress(p);
        ui.updateSpeed(v, "download");
      }
      const liveHeight = document.querySelector(".result-primary .live-trace").getBoundingClientRect().height;
      const livePath = document.querySelector(".result-primary .live-trace .trace-line").getAttribute("d");
      ui.setTestPhase("upload");
      for (const [p, v] of [[10, 45], [50, 90], [95, 88]]) {
        ui.updateProgress(p);
        ui.updateSpeed(v, "upload");
      }
      ui.showResults();
      const resultHeight = document.querySelector(".result-primary .result-trace").getBoundingClientRect().height;
      const resultPath = document.querySelector(".result-primary .result-trace .trace-line").getAttribute("d");
      return { liveHeight, resultHeight, livePath, resultPath };
    });

    expect(traceMetrics.livePath).toContain("C");
    expect(traceMetrics.resultPath).toContain("C");
    expect(Math.abs(traceMetrics.liveHeight - traceMetrics.resultHeight)).toBeLessThanOrEqual(0.5);

    await page.goto("/privacy");
    await expect(page.locator('meta[name="theme-color"]')).toHaveAttribute("content", "#f6f8fb");
  });
});

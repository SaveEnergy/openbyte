const { test, expect } = require("@playwright/test");
const { execFileSync, spawn } = require("node:child_process");
const { createHash, randomBytes } = require("node:crypto");
const { once } = require("node:events");
const { createServer } = require("node:net");
const path = require("node:path");

// A published theme is server-wide. Never switch the server used by other tests.
async function startEditor(info, token) {
  const binary = info.outputPath(process.platform === "win32" ? "openbyte.exe" : "openbyte");
  // Use the same release assets Playwright prepared for the public server.
  execFileSync("go", ["build", "-overlay=bin/web/overlay.json", "-o", binary, "./cmd/openbyte"]);
  const listener = createServer().listen(0, "127.0.0.1");
  await once(listener, "listening");
  const port = String(listener.address().port);
  await new Promise((resolve) => listener.close(resolve));
  const processEnv = {
    ...process.env,
    BIND_ADDRESS: "127.0.0.1", PORT: port,
    DATA_DIR: path.join(info.outputDir, "data"),
    RESULT_RETENTION_DAYS: "90",
    THEME_ADMIN_TOKEN_SHA256: createHash("sha256").update(token).digest("hex"),
  };
  const server = spawn(binary, [], { env: processEnv, stdio: "ignore" });
  return { server, url: "http://127.0.0.1:" + port };
}

test("previews, publishes and resets site themes without affecting other visitors' preferences", async ({
  page, browser, request,
}, info) => {
  const token = randomBytes(32).toString("hex");
  const { server, url } = await startEditor(info, token);
  const visitor = await browser.newPage({ colorScheme: "dark", viewport: { width: 1280, height: 720 } });
  const errors = [];
  for (const p of [page, visitor]) p.on("pageerror", (e) => errors.push(e.message));
  try {
    await expect.poll(async () => {
      try { return (await request.get(url + "/health")).ok(); } catch { return false; }
    }).toBe(true);
    const css = async () => (await request.get(url + "/branding.css")).text();
    const original = await css();
    const studioTransfers = [];
    const scripts = [];
    const loginPreviews = [];
    const siteStyles = [];
    page.on("request", (r) => {
      if (r.resourceType() === "script") scripts.push(r.url());
      if (r.url().endsWith("/site.css")) siteStyles.push(r.url());
      if (r.url().endsWith("/admin/theme/preview")) loginPreviews.push(r.url());
      if (/\/api\/v1\/(upload|download|results|ping)/.test(r.url())) studioTransfers.push(r.url());
    });
    await page.clock.install();
    await page.goto(url + "/admin");
    expect(scripts).toEqual([url + "/admin/editor.js"]);
    expect(siteStyles).toEqual([]);
    await page.fill("#token", "incorrect");
    await page.click("#login button");
    await expect(page.locator("#loginError")).toContainText("Invalid");
    expect(await page.evaluate(() => document.getElementById("preview").contentDocument.head.children.length)).toBe(0);
    // Login and preset selection must work while the color debounce clock is stopped.
    await page.clock.pauseAt(new Date(Date.now() + 60_000));
    await page.fill("#token", token);
    await page.click("#login button");
    await expect(page.locator("#studio")).toBeVisible();
    expect(await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]))).not.toContain(token);
    const preview = page.frameLocator("#preview");
    await expect(preview.locator("html")).toHaveAttribute("data-theme", "dark");
    await expect(preview.locator("#startBtn")).toHaveText("GO");
    await expect(preview.locator("#idleNetworkIPv6")).toHaveText("2001:0db8:3400:1f82:41bc:cc39:8af1:7c56");
    for (const [device, w, h] of [["desktop",1440,900], ["tablet",768,1024], ["phone",390,844]]) {
      await page.click(`[data-device="${device}"]`);
      await expect(page.locator(`[data-device="${device}"]`)).toHaveAttribute("aria-pressed", "true");
      expect(await page.locator("#preview").evaluate(({ contentWindow: frame }) =>
        [frame.innerWidth, frame.innerHeight])).toEqual([w, h]);
    }
    await page.click('[data-step="ping"]');
    await expect(preview.locator("#testingState")).toHaveAttribute("data-phase", "ping");
    await expect(preview.locator("#downloadResult")).toHaveText("—");
    await expect(preview.locator("#liveLatency")).toHaveText("12.4 ms");
    await expect(preview.locator("#progressPercent")).toHaveText("6%");
    await expect(preview.locator("#testType")).toHaveText("Measuring ping");
    await page.click('[data-step="idle"]');
    await expect(page.locator("#published")).toContainText("Classic");
    await expect(page.locator("#reset")).toBeDisabled();
    expect(loginPreviews).toEqual([]);
    expect(await page.evaluate(() => document.getElementById("preview").contentDocument.querySelectorAll('link[rel="stylesheet"]').length)).toBe(1);
    const previews = [];
    page.on("request", (r) => {
      if (r.url().endsWith("/admin/theme/preview")) previews.push(r.postDataJSON().primaryDark);
    });
    await page.fill("#primaryDark", "#ffffff");
    await page.click('[data-theme-id="orbit"]');
    await expect(page.locator("#themes button")).toHaveText(["Classic", "Orbit", "Bloom", "Current"]);
    await expect.poll(() => preview.locator("#startBtn").evaluate((el) =>
      getComputedStyle(el, "::before").backgroundImage)).toContain("orbit.webp");
    await page.clock.fastForward(500);
    await page.fill("#primaryDark", "#111");
    await page.fill("#primaryDark", "#111111");
    await page.clock.resume();
    await expect(page.locator("#status")).toContainText("contrast");
    expect(previews).toEqual(["#95eaff", "#111111"]);
    await expect(page.locator("#save")).toBeDisabled();
    await page.fill("#primaryDark", "#fce29b");
    await page.click('[data-step="download"]');
    await expect(preview.locator(".live-trace")).toHaveCount(2);
    await expect(preview.locator(".result-primary .live-trace path:last-child")).toHaveAttribute("d", /[LC]/);
    await expect(preview.locator(".result-secondary .live-trace path[d]")).toHaveCount(0);
    await expect(preview.locator(".result-primary .result-unit")).toHaveText("Mbps");
    await expect(preview.locator("#liveLatency")).toHaveText("12.4 ms");
    await expect(preview.locator("#testType")).toHaveCSS("color", "rgb(252, 226, 155)");
    await page.click('[data-mode="light"]');
    await expect(preview.locator("#testType")).toHaveCSS("color", "rgb(17, 91, 156)");
    await page.click('[data-step="results"]');
    await expect(preview.locator(".result-trace path:last-child[d]")).toHaveCount(2);
    await expect(preview.locator(".live-trace")).toHaveCount(0);
    await expect(preview.locator("#downloadResult")).toHaveCSS("color", "rgb(12, 26, 52)");
    await expect(preview.locator(".result-primary .result-unit")).toHaveCSS("color", "rgb(69, 86, 119)");
    expect(await css()).toBe(original);
    await page.click("#save");
    await expect(page.locator("#published")).toContainText("Orbit");
    await visitor.goto(url);
    await expect(visitor.locator(".start-btn-text")).toHaveCSS("color", "rgb(252, 226, 155)");
    await visitor.evaluate(() => localStorage.setItem("openbyte-theme", "light"));
    await page.click('[data-theme-id="current"]');
    await page.click("#save");
    await expect(page.locator("#published")).toContainText("Current");
    await expect(visitor.locator(".current-intro")).toBeHidden();
    await visitor.goto(url + "/?maxStreams=1&measureDuration=1");
    await expect(visitor.locator(".current-intro")).toBeVisible();
    await expect(visitor.locator("html")).toHaveAttribute("data-theme", "light");
    await visitor.click("#startBtn");
    await expect(visitor.locator("#testingState #progressMeter")).toBeVisible();
    await expect.poll(() => visitor.locator("#testingState .results-main").evaluate((node) =>
      getComputedStyle(node, "::after").backgroundImage)).toContain("current.webp");
    await expect(visitor.locator("#restartBtn")).toBeFocused();
    for (const id of ["#downloadResult", "#uploadResult", "#restartBtn"]) {
      await expect(visitor.locator(id)).toBeInViewport({ ratio: 1 });
    }
    await page.setViewportSize({ width: 320, height: 800 });
    await page.click('[data-step="results"]');
    await expect(preview.locator("#downloadResult")).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
    page.once("dialog", (dialog) => dialog.accept());
    await page.click("#reset");
    await expect(page.locator("#published")).toContainText("Classic");
    await visitor.goto(url);
    await expect(visitor.locator(".current-intro")).toBeHidden();
    expect(await visitor.evaluate(() =>
      performance.getEntriesByType("resource").filter((r) => r.name.includes("/themes/")).length,
    )).toBe(0);
    await expect(page.locator("#reset")).toBeDisabled();
    expect(await css()).toBe(original);
    await page.click("#lock");
    await expect(page.locator("#login")).toBeVisible();
    await expect(page.locator("#token")).toHaveValue("");
    expect(studioTransfers).toEqual([]);
    expect(errors).toEqual([]);
  } finally {
    server.kill();
    await visitor.close();
  }
});

test("previews logos privately and publishes one logo or separate light and dark versions", async ({
  page, browser, request,
}, info) => {
  const token = randomBytes(32).toString("hex");
  const { server, url } = await startEditor(info, token);
  const visitor = await browser.newPage({ colorScheme: "dark" });
  try {
    await expect.poll(async () => {
      try { return (await request.get(url + "/health")).ok(); } catch { return false; }
    }).toBe(true);
    await page.goto(url + "/admin");
    await page.fill("#token", token);
    await page.click("#login button");
    await expect(page.locator("#studio")).toBeVisible();

    const preview = page.frameLocator("#preview").locator(".brand-logo");
    const upload = async (selector, width) => {
      const png = await page.evaluate((width) => {
        const canvas = document.createElement("canvas");
        canvas.width = width;
        canvas.height = 32;
        canvas.getContext("2d").fillRect(0, 0, width, 32);
        return canvas.toDataURL().split(",")[1];
      }, width);
      await page.setInputFiles(selector, { name: "logo.png", mimeType: "image/png", buffer: Buffer.from(png, "base64") });
      await expect(preview).toHaveJSProperty("naturalWidth", width);
    };
    const publish = async () => {
      await page.click("#save");
      await expect(page.locator("#status")).toHaveText(/^(Published|Gespeichert)\./);
    };
    await page.setInputFiles("#logoLight", { name: "fake.png", mimeType: "image/png", buffer: Buffer.from("<svg/>") });
    await expect(page.locator("#logoError")).toContainText("valid PNG");
    await expect(page.locator("#save")).toBeDisabled();
    await upload("#logoLight", 90);
    await page.click('[data-mode="dark"]');
    await expect(preview).toHaveJSProperty("naturalWidth", 90);
    expect((await request.get(url + "/branding/logo")).status()).toBe(404);
    await publish();
    await visitor.goto(url);
    const logo = visitor.locator(".brand-logo");
    await expect(logo).toHaveJSProperty("naturalWidth", 90);
    await upload("#logoDark", 120);
    await page.click('[data-theme-id="current"]');
    await expect(preview).toHaveJSProperty("naturalWidth", 120);
    await publish();
    await visitor.reload();
    await expect(logo).toHaveJSProperty("naturalWidth", 120);
    await visitor.emulateMedia({ colorScheme: "light" });
    await expect(logo).toHaveJSProperty("naturalWidth", 90);

    await page.evaluate(() => localStorage.setItem("openbyte-language", "de"));
    await page.setViewportSize({ width: 320, height: 800 });
    await page.reload();
    await page.fill("#token", token);
    await page.click("#login button");
    await expect(page.locator("#darkImage")).toHaveJSProperty("naturalWidth", 120);
    await expect(page.locator("#lightLabel")).toHaveText("Hell");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
    await upload("#logoLight", 150);
    await publish();
    await visitor.goto(url + "/privacy");
    await expect(logo).toHaveJSProperty("naturalWidth", 150);
    await visitor.emulateMedia({ colorScheme: "dark" });
    await expect(logo).toHaveJSProperty("naturalWidth", 120);
    await page.click("#sameLogo");
    await publish();
    await visitor.reload();
    await expect(logo).toHaveJSProperty("naturalWidth", 150);
    await page.click("#removeLogo");
    await expect(preview).toBeHidden();
    await publish();
    await visitor.goto(url);
    await expect(visitor.locator(".brand-wordmark")).toBeVisible();
    await expect(visitor.locator(".current-intro")).toBeVisible();
    expect((await request.get(url + "/branding/logo")).status()).toBe(404);
  } finally {
    server.kill();
    await visitor.close();
  }
});

test("optional themes use their own cached artwork, real progress and reduced motion", async ({
  page,
  request,
}, info) => {
  const token = randomBytes(32).toString("hex");
  const { server, url } = await startEditor(info, token);
  try {
    const themeURL = url + "/api/v1/admin/theme";
    const headers = { Authorization: "Bearer " + token };
    await expect
      .poll(async () => {
        try {
          return (await request.get(themeURL, { headers })).ok();
        } catch {
          return false;
        }
      })
      .toBe(true);
    const { presets } = await (await request.get(themeURL, { headers })).json();
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.addInitScript(() => localStorage.setItem("openbyte-language", "de"));
    const cards = new Set();
    async function checkCard(name) {
      await page.locator("#shareBtn").click();
      const card = await page.locator("#cardPreview").evaluate(canvas => {
        const pixels = canvas.getContext("2d").getImageData(0, 493, canvas.width, 1);
        return {
          design: getComputedStyle(canvas).getPropertyValue("--card-design").trim() || "classic",
          divider: pixels.data.join(","),
        };
      });
      expect(card.design).toBe(name);
      expect(cards.has(card.divider)).toBe(false);
      cards.add(card.divider);
    }
    await page.goto(url);
    await page.evaluate(async () => (await import(new URL("ui.js", document.scripts[0].src))).showResults());
    await checkCard("classic");
    for (const data of presets.slice(1)) {
      expect((await request.put(themeURL, { headers, data })).ok()).toBe(true);
      for (const [width, height] of [
        [320, 568],
        [568, 320],
        [390, 844],
      ]) {
        await page.setViewportSize({ width, height });
        await page.goto(url);
        await expect(page.locator("#startBtn")).toBeEnabled();
        if (data.name === "current") {
          const shift = await page.evaluate(async () => {
            const load = (name) => import(new URL(name + ".js", document.scripts[0].src));
            const { state } = await load("state");
            const { updateNetworkDisplay } = await load("network");
            await document.fonts.ready;
            const top = () => document.querySelector("#startBtn").getBoundingClientRect().top;
            const before = top();
            state.networkInfo.ipv6 = "2001:0db8:3400:1f82:41bc:cc39:8af1:7c56";
            updateNetworkDisplay();
            return top() - before;
          });
          expect(shift).toBe(0);
        }
        const artwork = await page.evaluate(() =>
          performance
            .getEntriesByType("resource")
            .filter((entry) => entry.name.includes("/themes/") && entry.name.endsWith(".webp"))
            .map(({ name, transferSize }) => ({ name, transferSize })),
        );
        expect(artwork).toHaveLength(1);
        expect(artwork[0].name).toContain("/themes/" + data.name + ".webp");
        expect(artwork[0].name).toMatch(/\/assets\/[a-f0-9]{24}\/themes\//);
        if (width !== 320) expect(artwork[0].transferSize).toBe(0);
        const live = await page.evaluate(async () => {
          const ui = await import(new URL("ui.js", document.scripts[0].src));
          ui.resetProgress();
          ui.showState("testing");
          ui.setTestPhase("download");
          ui.updateProgress(60);
          ui.updateSpeed(486.2, "download");
          const meter = document.querySelector("#progressMeter");
          return {
            width: document.documentElement.scrollWidth,
            total: meter.value,
            motion: getComputedStyle(meter).transitionDuration,
            mask: getComputedStyle(meter).maskImage,
          };
        });
        expect(live).toMatchObject({ width, total: 37, motion: "0s" });
        if (data.name === "bloom") expect(live.mask).toContain("wave.svg");
        await expect(page.locator("#downloadResult")).toHaveText("486,2");
        await expect(page.locator("#uploadResult")).toHaveText("—");
        await expect(page.locator("#progressPercent")).toHaveText(/37\s*%/);
        await expect(page.locator("#cancelBtn")).toBeInViewport({ ratio: 1 });
        await page.locator("#cancelBtn").click();
        await expect(page.locator("#startBtn")).toBeVisible();
      }
      for (const reducedMotion of ["no-preference", "reduce"]) {
        await page.emulateMedia({ reducedMotion });
        const animations = await page.evaluate(async () => {
          const ui = await import(new URL("ui.js", document.scripts[0].src));
          const results = document.querySelector("#resultsState");
          const names = () => results.getAnimations({ subtree: true }).map((a) => a.animationName);
          ui.showState("testing");
          const during = names();
          ui.showResults();
          return { during, completed: names() };
        });
        expect(animations.during).toEqual([]);
        if (reducedMotion === "reduce") {
          expect(animations.completed).toEqual([]);
        } else {
          const effect = { orbit: "orbitSplit", bloom: "bloomOpen", current: "ribbonSettle" };
          expect(animations.completed).toContain(effect[data.name]);
        }
      }
      await checkCard(data.name);
    }
  } finally {
    server.kill();
  }
});

test("Current shares the chosen card color without a second save or address disclosure", async ({
  page,
  request,
}, info) => {
  const token = randomBytes(32).toString("hex");
  const { server, url } = await startEditor(info, token);
  try {
    const themeURL = url + "/api/v1/admin/theme";
    const headers = { Authorization: "Bearer " + token };
    await expect
      .poll(async () => {
        try {
          return (await request.get(themeURL, { headers })).ok();
        } catch {
          return false;
        }
      })
      .toBe(true);
    const { presets } = await (await request.get(themeURL, { headers })).json();
    const data = presets.find((t) => t.name === "current");
    expect((await request.put(themeURL, { headers, data })).ok()).toBe(true);
    await page.addInitScript(() => {
      globalThis.shared = [];
      Object.defineProperty(navigator, "share", {
        value: async ({ url }) => globalThis.shared.push(url),
      });
    });
    let saves = 0;
    page.on("request", (r) => {
      if (r.method() === "POST" && r.url().endsWith("/api/v1/results")) saves++;
    });
    await page.goto(url);
    await expect(page.locator("#startBtn")).toBeEnabled();
    await page.evaluate(async () => {
      const { state } = await import(new URL("state.js", document.scripts[0].src));
      const { showResults } = await import(new URL("ui.js", document.scripts[0].src));
      Object.assign(state, {
        phase: "results",
        downloadResult: 486.2,
        uploadResult: 86.4,
        latencyResult: 12,
      });
      showResults();
    });
    await page.locator("#shareBtn").click();
    for (const color of ["sunset", "night", "ocean"]) {
      await page.locator(`#cardColors [value="${color}"]`).check();
      await page.locator("#shareLink").click();
      await expect(page.locator("#shareLink")).toBeEnabled();
    }
    await expect.poll(() => page.evaluate(() => globalThis.shared.length)).toBe(3);
    const links = await page.evaluate(() => globalThis.shared);
    expect(saves).toBe(1);
    expect(links).toEqual([links[2] + "#card-sunset", links[2] + "#card-night", links[2]]);
    await page.goto(links[0]);
    await expect(page.locator("#resultView")).toHaveAttribute("data-card", "sunset");
    await expect(page.locator("#downloadResult")).toHaveText("486.2");
    await expect(page.locator("#resultsMain")).toHaveCSS("background-image", /linear-gradient/);
    await expect(page.locator(".addresses")).toBeHidden();
  } finally {
    server.kill();
  }
});

test("server settings apply independently of draft themes and warn before reducing storage", async ({
  page, request,
}, info) => {
  const token = randomBytes(32).toString("hex");
  const { server, url } = await startEditor(info, token);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  try {
    await expect.poll(async () => {
      try { return (await request.get(url + "/health")).ok(); } catch { return false; }
    }).toBe(true);
    await page.goto(url + "/admin");
    await expect(page.locator("#sections")).toBeHidden();
    await page.fill("#token", token);
    await page.click("#login button");
    await page.click('[data-theme-id="current"]');
    await page.click("#settingsTab");
    await expect(page.locator("#serverName")).toBeEnabled();
    await expect(page.locator("#saveSettings")).toBeDisabled();
    const original = await page.inputValue("#serverName");
    await page.fill("#serverName", "Berlin & West");
    await page.fill("#globalRateLimit", "1");
    await expect(page.locator("#settingsStatus")).toContainText("per-IP");
    await expect(page.locator("#saveSettings")).toBeDisabled();
    await page.locator(".settings-grid > div:has(#globalRateLimit) button").click();
    await page.fill("#privacyUrl", "javascript:alert(1)");
    await expect(page.locator("#saveSettings")).toBeDisabled();
    await page.fill("#privacyUrl", "https://example.org/privacy");
    await page.fill("#impressumUrl", "https://example.org/imprint");
    const retention = page.getByLabel("Retention (days)");
    await expect(retention).toHaveValue("90");
    for (const invalid of ["0", "1.5", "106752"]) {
      await retention.fill(invalid);
      await expect(page.locator("#saveSettings")).toBeDisabled();
    }
    await retention.fill("30");
    await page.fill("#maxStoredResults", "42");
    await page.click("#appearanceTab");
    await expect(page.locator('[data-theme-id="current"]')).toHaveAttribute("aria-pressed", "true");
    await page.click("#settingsTab");
    await expect(page.locator("#maxStoredResults")).toHaveValue("42");
    const ping = async () => (await (await request.get(url + "/api/v1/ping?meta=1")).json()).server_name;
    let message;
    page.once("dialog", (dialog) => { message = dialog.message(); return dialog.dismiss(); });
    await page.click("#saveSettings");
    expect(message).toContain("42");
    expect(message).toContain("30 days");
    expect(await ping()).toBe(original);
    page.once("dialog", (dialog) => dialog.accept());
    await page.click("#saveSettings");
    await expect(page.locator("#settingsStatus")).toContainText("saved");
    expect(await ping()).toBe("Berlin & West");
    expect((await request.get(url + "/privacy", { maxRedirects: 0 })).headers().location).toBe("https://example.org/privacy");
    expect(await (await request.get(url + "/branding.css")).text()).toContain("footer-impressum");
    await page.click("#lock");
    await expect(page.locator("#serverName")).toHaveValue("");
    await page.fill("#token", token);
    await page.click("#login button");
    await expect(page.locator("#published")).toContainText("Classic");
    await page.click("#settingsTab");
    await expect(page.locator("#serverName")).toHaveValue("Berlin & West");
    await expect(retention).toHaveValue("30");
    await page.locator(".settings-grid > div:has(#resultRetentionDays) button").click();
    await expect(retention).toHaveValue("90");
    await retention.fill("120");
    await page.click("#saveSettings");
    await expect(page.locator("#settingsStatus")).toContainText("saved");
    await page.setViewportSize({ width: 320, height: 800 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
    const endpoint = url + "/api/v1/admin/settings";
    const headers = { Authorization: "Bearer " + token };
    const { active } = await (await request.get(endpoint, { headers })).json();
    const update = await request.put(endpoint, { headers, data: { ...active, serverName: "Hamburg" } });
    expect(update.ok()).toBe(true);
    await page.fill("#serverName", "Stale edit");
    await page.click("#saveSettings");
    await expect(page.locator("#settingsStatus")).toContainText("changed elsewhere");
    expect(await ping()).toBe("Hamburg");
    await page.click("#reloadSettings");
    await expect(page.locator("#serverName")).toHaveValue("Hamburg");
    page.once("dialog", (dialog) => { message = dialog.message(); return dialog.accept(); });
    await page.click("#resetSettings");
    expect(message).toContain("90 days");
    await expect(retention).toHaveValue("90");
    await expect(page.locator("#serverName")).toHaveValue(original);
    expect(await ping()).toBe(original);
    await page.evaluate(() => localStorage.setItem("openbyte-language", "de"));
    await page.reload();
    await page.fill("#token", token);
    await page.click("#login button");
    await page.getByRole("button", { name: "Servereinstellungen" }).click();
    await expect(page.getByLabel("Servername")).toHaveValue(original);
    await expect(page.getByLabel("Aufbewahrungsdauer (Tage)")).toHaveValue("90");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
    expect(errors).toEqual([]);
  } finally {
    server.kill();
  }
});

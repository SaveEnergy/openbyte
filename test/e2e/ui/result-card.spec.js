const { test, expect } = require("@playwright/test");
const { readFile } = require("node:fs/promises");

async function showResult(page, overrides = {}) {
  return page.evaluate(async (overrides) => {
    const load = (name) => import(new URL(name + ".js", document.scripts[0].src));
    const { state } = await load("state");
    const { showResults } = await load("ui");
    Object.assign(state, {
      phase: "results", downloadResult: 412.4, uploadResult: 97.6,
      latencyResult: 12, jitterResult: 0, downloadLatency: 51, uploadLatency: 29,
      networkInfo: { ipv4: "192.0.2.1", ipv6: "2001:db8::1", complete: true },
      ...overrides,
    });
    showResults();
    return document.getElementById("resultsState").getAnimations({ subtree: true })
      .map((a) => a.animationName);
  }, overrides);
}

test("the PNG matches the preview, honors address consent and never posts a result", async ({ page }) => {
  const posts = [];
  page.on("request", (r) => { if (r.method() === "POST") posts.push(r.url()); });
  await page.setViewportSize({ width: 320, height: 568 });
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  await page.evaluate(() => document.fonts.ready);
  expect(await showResult(page)).toContain("resultReveal");
  const toggle = page.locator("#shareBtn");
  const preview = page.locator("#cardPreview");
  const checkbox = page.locator("#includeIPs");
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  await expect(preview).toHaveAccessibleName(/412\.4 Mbps/);
  await expect(preview).toHaveJSProperty("height", 752);
  const png = () => preview.evaluate((el) => el.toDataURL("image/png").split(",")[1]);
  const ocean = await png();
  await page.locator('#cardColors [value="night"]').check();
  const privateCard = await png();
  expect(privateCard === ocean).toBe(false);
  await expect(preview).not.toHaveAccessibleName(/192\.0\.2|2001:db8/);
  await checkbox.check();
  await expect(preview).toHaveJSProperty("height", 920);
  await expect(preview).toHaveAccessibleName(/192\.0\.2\.1.*2001:db8::1/);
  await expect(page.locator("#downloadCard")).toHaveAccessibleDescription(/public IP addresses/);
  expect((await png()) === privateCard).toBe(false);
  await checkbox.uncheck();
  const download = page.waitForEvent("download");
  await page.locator("#downloadCard").click();
  const file = await download;
  expect(file.suggestedFilename()).toBe("openbyte-night.png");
  const bytes = await readFile(await file.path());
  expect(bytes.readUInt32BE(16)).toBe(1200);
  expect(bytes.readUInt32BE(20)).toBe(752);
  expect(bytes.equals(Buffer.from(privateCard, "base64"))).toBe(true);
  expect(posts).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await checkbox.check();
  await showResult(page);
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  await expect(checkbox).not.toBeChecked();
  await expect(preview).toHaveJSProperty("width", 0);
});

test("opening and closing the card keeps both actions and the viewport in place", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  const toggle = page.locator("#shareBtn");
  const panel = page.locator("#cardPanel");
  const positions = () => page.evaluate(() => [
    scrollY, ...["restartBtn", "shareBtn"].flatMap(id => {
      const { x, y } = document.getElementById(id).getBoundingClientRect();
      return [x, y];
    }),
  ]);
  for (const [width, height] of [[390, 844], [844, 390], [1280, 900]]) {
    await page.setViewportSize({ width, height });
    await page.goto("/");
    await expect(page.locator("#startBtn")).toBeEnabled();
    await showResult(page);
    await page.evaluate(() => document.fonts.ready);
    await toggle.scrollIntoViewIfNeeded();
    const before = await positions();
    await toggle.click();
    await expect(panel).toBeVisible();
    await expect(panel).toHaveAccessibleName("Share result");
    await expect(page.locator("#closeShare")).toBeFocused();
    await expect(page.locator("#cardPanel:modal")).toBeVisible();
    for (const id of ["#shareLink", "#downloadCard", "#cardPreview"]) {
      // WebKit rounds fractional edges at the bottom of the scrolling area.
      await expect(page.locator(id)).toBeInViewport({ ratio: .999 });
    }
    const preview = await page.locator("#cardPreview").boundingBox();
    const tools = await page.locator(".card-tools").boundingBox();
    if (width >= 555) {
      expect(tools.x).toBeGreaterThan(preview.x + preview.width);
    } else {
      expect(tools.y).toBeGreaterThan(preview.y + preview.height);
      const box = await panel.boundingBox();
      expect(box.y + box.height).toBeCloseTo(height, 0);
    }
    expect(await positions()).toEqual(before);
    if (width === 390) await page.mouse.click(4, 4);
    else await page.locator("#closeShare").click();
    await expect(toggle).toBeFocused();
    await expect(panel).toBeHidden();
    expect(await positions()).toEqual(before);
  }
});

test("the sharing sheet adapts across rotation and large German text without losing the selection", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.setViewportSize({ width: 390, height: 774 });
  await page.addInitScript(() => {
    localStorage.setItem("openbyte-language", "de");
    Object.defineProperty(navigator, "share", { value: async () => {} });
    Object.defineProperty(navigator, "canShare", { value: () => true });
  });
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  await page.evaluate(() => { document.documentElement.style.fontSize = "135%"; });
  await showResult(page, {
    serverName: "Hochschwarzwald Breitbandgeschwindigkeitsmessung am Feldberg",
    networkInfo: { ipv4: "192.0.2.1", ipv6: "2001:0db8:1111:2222:3333:4444:5555:6666", complete: true },
    downloadResult: 123456.78,
    uploadResult: .845,
  });
  await page.evaluate(() => document.fonts.ready);
  const toggle = page.locator("#shareBtn");
  const preview = page.locator("#cardPreview");
  const include = page.getByRole("switch", { name: "IP-Adressen teilen" });
  const night = page.locator('#cardColors [value="night"]');
  await toggle.click();
  await include.check();
  await night.check();
  await expect(preview).toHaveAccessibleName(/am Feldberg.*123,46 Gbps.*845,0 kbps.*2001:0db8:1111:2222:3333:4444:5555:6666/);
  await expect(page.locator("#shareImage")).toBeEnabled();
  await night.focus();
  await page.setViewportSize({ width: 568, height: 320 });
  await expect(page.locator(".share-heading #cardColors")).toBeVisible();
  await expect(night).toBeFocused();
  for (const id of ["#shareNotice", "#shareLink", "#shareImage", "#downloadCard"]) {
    await expect(page.locator(id)).toBeInViewport({ ratio: 1 });
  }
  await page.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
  await page.locator("#downloadCard").scrollIntoViewIfNeeded();
  await expect(page.locator("#downloadCard")).toBeInViewport({ ratio: 1 });
  await expect(page.locator("#closeShare")).toBeInViewport({ ratio: 1 });
  await page.setViewportSize({ width: 320, height: 568 });
  await expect(page.locator(".share-tools #cardColors")).toBeVisible();
  await expect(night).toBeChecked();
  await expect(include).toBeChecked();
  expect(await page.locator(".share-body").evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true);
  const action = await page.locator("#downloadCard").boundingBox();
  expect(action.y + action.height).toBeLessThan((await preview.boundingBox()).y);
  await page.keyboard.press("Escape");
  await expect(toggle).toBeFocused();
  await toggle.click();
  await expect(include).not.toBeChecked();
  await expect(preview).not.toHaveAccessibleName(/192\.0\.2|2001:0db8/);
});

test("enlarged text keeps the primary measurements visible and respects reduced motion", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 568 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  for (const size of [125, 200]) {
    await page.evaluate(size => { document.documentElement.style.fontSize = size + "%"; }, size);
    expect(await showResult(page)).toEqual([]);
    await expect(page.locator(size === 125 ? "#restartBtn" : "#resultsState h2")).toBeFocused();
    for (const id of ["#downloadResult", "#uploadResult"]) {
      await expect(page.locator(id)).toBeInViewport({ ratio: 1 });
    }
  }
});

test("closing the share panel revokes consent and ignores a pending link", async ({ page }) => {
  await page.addInitScript(() => {
    window.sent = [];
    Object.defineProperty(navigator, "share", { value: async ({ url }) => window.sent.push(url) });
  });
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  const saves = [];
  await page.route("**/api/v1/results", async route => {
    saves.push(route.request().postDataJSON());
    if (saves.length === 1) await pending;
    await route.fulfill({ status: 201, json: { id: saves.length === 1 ? "WITH1234" : "SAFE1234" } });
  });
  await page.goto("/");
  await showResult(page);
  const toggle = page.locator("#shareBtn");
  const link = page.locator("#shareLink");
  const ips = page.locator("#includeIPs");
  await toggle.click();
  await ips.check();
  await expect(link).toHaveAccessibleDescription(/public IP addresses/);
  await link.click();
  await expect.poll(() => saves.length).toBe(1);
  await page.keyboard.press("Escape");
  await expect(toggle).toBeFocused();
  await expect(page.locator("#cardPanel")).toBeHidden();
  await expect(ips).not.toBeChecked();
  await toggle.click();
  await expect(page.locator("#cardPreview")).not.toHaveAccessibleName(/192\.0\.2/);
  release();
  await expect(link).toBeEnabled();
  expect(await page.evaluate(() => window.sent)).toEqual([]);
  await link.click();
  await expect.poll(() => page.evaluate(() => window.sent)).toEqual([expect.stringMatching(/SAFE1234$/)]);
  expect(saves[0].ipv4).toBe("192.0.2.1");
  expect(saves[1]).not.toHaveProperty("ipv4");
});

test("compares only completed tests on this device and removes changes on opt-out", async ({ page }) => {
  await page.addInitScript(() => {
    localStorage.setItem("openbyte-history-enabled", "true");
    localStorage.setItem("openbyte-history", JSON.stringify([
      { ts: Date.now() - 60000, down: 100, up: 20, latency: 23, loaded: 41, jitter: 1, grade: "A" },
    ]));
  });
  await page.goto("/?maxStreams=1&measureDuration=1&rampDuration=1");
  await page.locator("#startBtn").click();
  await expect(page.locator("#testingState #comparisonPicker")).toBeVisible();
  await expect(page.locator("#testingState .comparison")).toHaveCount(0);
  await expect(page.locator("#resultsState #comparisonPicker")).toBeVisible({ timeout: 60000 });
  const expected = await page.evaluate(async () => {
    const { speedDelta } = await import(new URL("presentation.js", document.scripts[0].src));
    const [current, previous] = JSON.parse(localStorage.getItem("openbyte-history"));
    return speedDelta(current.down, previous.down);
  });
  await expect(page.locator(".result-primary .comparison")).toHaveText(expected);
  await expect(page.locator(".result-secondary .comparison")).toBeVisible();
  await expect(page.locator(".results-extra .comparison").first()).toBeVisible();
  await page.locator(".preferences-trigger").click();
  await page.locator("#historyPreference").click();
  await expect(page.locator("#historyConsequence")).toContainText("This result stays on screen.");
  await page.getByRole("button", { name: "Delete 2 tests" }).click();
  await expect(page.locator("#resultsState")).toBeVisible();
  await expect(page.locator("#downloadResult")).not.toBeEmpty();
  await expect(page.locator(".comparison")).toHaveCount(0);
  await expect(page.locator("#historySection")).toBeHidden();
});

test("measured zero jitter and missing jitter remain distinct in a shared result", async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "share", { value: async ({ url }) => { window.saved = url; } });
  });
  for (const [jitter, expected] of [[0, "0.0 ms"], [null, "—"]]) {
    await page.goto("/");
    await expect(page.locator("#startBtn")).toBeEnabled();
    await showResult(page, { jitterResult: jitter });
    await expect(page.locator("#jitterResult")).toHaveText(expected);
    await page.locator("#shareBtn").click();
    await page.locator('#cardColors [value="sunset"]').check();
    await page.locator("#shareLink").click();
    await expect.poll(() => page.evaluate(() => window.saved)).toBeTruthy();
    await page.goto(await page.evaluate(() => window.saved));
    await expect(page.locator("#jitterResult")).toHaveText(expected);
    await expect(page.locator("#resultsMain")).toHaveCSS("background-image", /linear-gradient/);
    await expect(page.getByText("Shared at")).toBeVisible();
    await expect(page.locator(".comparison")).toHaveCount(0);
  }
});

test("native image sharing sends only the current preview without saving a link", async ({ page }) => {
  const posts = [];
  page.on("request", r => { if (r.method() === "POST") posts.push(r.url()); });
  await page.addInitScript(() => {
    window.images = [];
    Object.defineProperty(navigator, "canShare", {
      value: ({ files }) => files.length === 1 && files[0].type === "image/png",
    });
    Object.defineProperty(navigator, "share", {
      value: async ({ files, url }) => {
        const [file] = files;
        const actual = new Uint8Array(await file.arrayBuffer());
        const expected = atob(document.querySelector("#cardPreview").toDataURL().split(",")[1]);
        window.images.push({
          matches: actual.length === expected.length && actual.every((v, i) => v === expected.charCodeAt(i)),
          filename: file.name, count: files.length, link: Boolean(url),
        });
        throw new DOMException("Cancelled", "AbortError");
      },
    });
  });
  await page.setViewportSize({ width: 320, height: 568 });
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  await showResult(page);
  await page.locator("#shareBtn").click();
  const button = page.locator("#shareImage");
  await button.click();
  await expect.poll(() => page.evaluate(() => window.images.length)).toBe(1);
  await page.locator("#includeIPs").check();
  await expect(button).toHaveAccessibleDescription(/public IP addresses/);
  await page.locator('#cardColors [value="sunset"]').check();
  await page.locator("#includeIPs").uncheck();
  await expect(page.locator("#cardPreview")).not.toHaveAccessibleName(/192\.0\.2/);
  await button.click();
  await expect.poll(() => page.evaluate(() => window.images)).toEqual([
    { matches: true, filename: "openbyte-ocean.png", count: 1, link: false },
    { matches: true, filename: "openbyte-sunset.png", count: 1, link: false },
  ]);
  await expect(page.locator("#errorToast")).toBeHidden();
  await expect(page.locator("#downloadCard")).toBeEnabled();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  expect(posts).toEqual([]);
  await page.locator("#closeShare").click();
  expect(await page.evaluate(async () => {
    const { state } = await import(new URL("state.js", document.scripts[0].src));
    return state.shareImageFile;
  })).toBeNull();
});

test("latency columns stay aligned with asymmetric changes and missing measurements", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  await page.evaluate(() => {
    localStorage.setItem("openbyte-history-enabled", "true");
    localStorage.setItem("openbyte-history", JSON.stringify([
      { ts: Date.now() - 60000, down: 412.4, up: 97.6, latency: 18, loaded: 51 },
    ]));
  });
  await showResult(page);
  await expect(page.locator("#latencyResult + .comparison")).toHaveText("-6 ms");
  await expect(page.locator("#loadedLatencyResult + .comparison")).toHaveCount(0);
  for (const width of [320, 390, 740, 1280]) {
    await page.setViewportSize({ width, height: 720 });
    const [idle, loaded, jitter, grade] = await page.locator(".latency-grid .extra-value")
      .evaluateAll(nodes => nodes.map(n => n.getBoundingClientRect().toJSON()));
    expect(idle.y).toBeCloseTo(loaded.y, 0);
    expect(jitter.y).toBeCloseTo(grade.y, 0);
    expect(idle.x).toBeCloseTo(jitter.x, 0);
    expect(loaded.x).toBeCloseTo(grade.x, 0);
    expect(idle.right).toBeLessThan(loaded.left);
    const change = await page.locator("#latencyResult + .comparison").boundingBox();
    expect(change.y + change.height).toBeLessThan(jitter.y);
    if (width < 992) {
      expect(idle.x).toBeCloseTo((await page.locator("#downloadResult").boundingBox()).x, 0);
      expect(loaded.x).toBeCloseTo((await page.locator("#uploadResult").boundingBox()).x, 0);
    }
  }
  await page.evaluate(async () => {
    const load = (name) => import(new URL(name + ".js", document.scripts[0].src));
    const { state } = await load("state");
    state.downloadLatency = state.uploadLatency = 0;
    (await load("ui")).showResults();
  });
  await expect(page.locator("#loadedLatencyResult")).toHaveText("-");
  await expect(page.locator("#latencyChangeResult")).toHaveText("—");
  await expect(page.locator("#resultsAdvisory")).toBeHidden();
});

test("link-only share sheets leave Save PNG available", async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "canShare", { value: data => !data.files });
    Object.defineProperty(navigator, "share", { value: async () => {} });
  });
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  await showResult(page);
  await page.locator("#shareBtn").click();
  await page.locator("#cardPreview").evaluate(canvas => new Promise(resolve => canvas.toBlob(() => resolve())));
  await expect(page.locator("#shareImage")).toBeHidden();
  await expect(page.locator("#downloadCard")).toBeEnabled();
  await expect(page.locator("#shareLink")).toHaveAccessibleName("Share link");
});

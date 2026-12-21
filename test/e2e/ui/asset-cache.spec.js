const { createHash } = require("node:crypto");
const { test, expect } = require("@playwright/test");

async function resourceTimings() {
  await document.fonts.ready;
  return performance.getEntriesByType("resource")
    .filter((entry) => new URL(entry.name).origin === location.origin)
    .map((entry) => ({
      path: new URL(entry.name).pathname,
      bytes: entry.transferSize,
      initiator: entry.initiatorType,
    }));
}

test("results and privacy each load one independently cached script", async ({ page }) => {
  for (const [path, file] of [["/results/00000000", "results.js"], ["/privacy", "privacy.js"]]) {
    const script = page.waitForResponse((response) => response.url().endsWith("/" + file));
    await page.goto(path);
    const response = await script;
    const revision = createHash("sha256").update(await response.body()).digest("hex").slice(0, 24);
    expect(new URL(response.url()).pathname).toBe(`/assets/${revision}/${file}`);
    expect(response.headers()["cache-control"]).toContain("immutable");
    const scripts = await page.evaluate(() => performance.getEntriesByType("resource")
      .filter((entry) => entry.name.endsWith(".js"))
      .map((entry) => entry.name));
    expect(scripts).toEqual([response.url()]);
    if (file === "results.js") {
      const resources = await page.evaluate(resourceTimings);
      expect(resources.filter((entry) => entry.path.endsWith("/site.css"))).toHaveLength(1);
      expect(resources.filter((entry) => entry.path === "/branding.css")).toHaveLength(1);
      expect(resources.filter((entry) => entry.path === "/api/v1" + path)).toHaveLength(1);
    }
  }
});

test("repeat visits reuse the embedded UI but still fetch branding and readiness", async ({ page }) => {
  const bootstrap = [];
  page.on("request", (request) => {
    if (request.url().endsWith("/api/v1/ping?meta=1")) bootstrap.push(request);
  });
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  expect(bootstrap).toHaveLength(1);
  const entry = await page.locator('head script[type="module"][src$="/openbyte.js"]').getAttribute("src");
  expect(entry).toMatch(/^\/assets\/[a-f0-9]{24}\/openbyte\.js$/);
  const cold = await page.evaluate(resourceTimings);
  expect(cold.some(({ path }) => path.includes("/themes/"))).toBe(false);
  const scripts = cold.map(({ path }) => path).filter((path) => path.endsWith(".js"));
  expect(scripts.sort()).toEqual([
    entry, entry.replace("openbyte.js", "state.js"),
  ]);
  const styles = {
    "site.css": "link",
    "fonts/dm-sans-latin.woff2": "link",
    "fonts/jetbrains-mono-latin.woff2": "css",
  };
  for (const [file, initiator] of Object.entries(styles)) {
    const matches = cold.filter(({ path }) => path.endsWith("/" + file));
    expect(matches, file).toHaveLength(1);
    expect(matches[0].path).toMatch(/^\/assets\/[a-f0-9]{24}\//);
    expect(matches[0].initiator, file).toBe(initiator);
    expect(matches[0].bytes, file).toBeGreaterThan(0);
  }
  await page.goto("/?maxStreams=1");
  await expect(page.locator("#startBtn")).toBeEnabled();
  expect(bootstrap).toHaveLength(2);
  const warm = await page.evaluate(resourceTimings);
  expect(warm.some(({ path }) => path.includes("/themes/"))).toBe(false);
  for (const file of ["openbyte.js", "state.js", ...Object.keys(styles)]) {
    const matches = warm.filter((item) => item.path.endsWith("/" + file));
    expect(matches.length, file).toBeGreaterThan(0);
    for (const resource of matches) expect(resource.bytes, file).toBe(0);
  }
  for (const path of ["/branding.css", "/api/v1/ping"]) {
    expect(warm.find((item) => item.path === path)?.bytes, path).toBeGreaterThan(0);
  }
});

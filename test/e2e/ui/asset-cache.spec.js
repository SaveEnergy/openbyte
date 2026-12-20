const { test, expect } = require("@playwright/test");

test("repeat visits reuse the embedded UI but still fetch branding and readiness", async ({ page }) => {
  const bootstrap = [];
  page.on("request", (request) => {
    if (request.url().endsWith("/api/v1/ping?meta=1")) bootstrap.push(request);
  });
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  expect(bootstrap).toHaveLength(1);
  const entry = await page.locator('script[src$="/openbyte.js"]').getAttribute("src");
  expect(entry).toMatch(/^\/assets\/[a-f0-9]{24}\/openbyte\.js$/);
  const resources = await page.evaluate(() => performance.getEntriesByType("resource")
    .map((resource) => new URL(resource.name).pathname));
  expect(resources.filter((path) => path.endsWith(".js")).sort()).toEqual([
    entry, entry.replace("openbyte.js", "state.js"),
  ]);
  const styles = ["site.css", "fonts/dm-sans-latin.woff2", "fonts/jetbrains-mono-latin.woff2"];
  for (const file of styles) {
    const href = await page.locator(`link[href$="/${file}"]`).getAttribute("href");
    expect(href).toMatch(/^\/assets\/[a-f0-9]{24}\//);
    expect(resources.filter((path) => path.endsWith("/" + file))).toEqual([href]);
  }
  await page.goto("/?maxStreams=1");
  await expect(page.locator("#startBtn")).toBeEnabled();
  expect(bootstrap).toHaveLength(2);
  const timings = await page.evaluate(() =>
    performance.getEntriesByType("resource")
      .filter((entry) => new URL(entry.name).origin === location.origin)
      .map((entry) => ({ path: new URL(entry.name).pathname, bytes: entry.transferSize })),
  );
  for (const file of ["openbyte.js", "state.js", ...styles, "themes/nebelwald.webp"]) {
    const matches = timings.filter((item) => item.path.endsWith("/" + file));
    expect(matches.length, file).toBeGreaterThan(0);
    for (const resource of matches) expect(resource.bytes, file).toBe(0);
  }
  for (const path of ["/branding.css", "/api/v1/ping"]) {
    expect(timings.find((item) => item.path === path)?.bytes, path).toBeGreaterThan(0);
  }
});

const { test, expect } = require("@playwright/test");

test("repeat visits reuse the embedded UI but still fetch branding and readiness", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  const entry = await page.locator('script[src$="/openbyte.js"]').getAttribute("src");
  expect(entry).toMatch(/^\/assets\/[a-f0-9]{24}\/openbyte\.js$/);
  await page.goto("/?maxStreams=1");
  await expect(page.locator("#startBtn")).toBeEnabled();
  const timings = await page.evaluate(() =>
    performance.getEntriesByType("resource")
      .filter((entry) => new URL(entry.name).origin === location.origin)
      .map((entry) => ({ path: new URL(entry.name).pathname, bytes: entry.transferSize })),
  );
  for (const file of ["openbyte.js", "state.js", "base.css", "fonts/dm-sans-latin.woff2"]) {
    const resource = timings.find((item) => item.path.endsWith("/" + file));
    expect(resource?.bytes, file).toBe(0);
  }
  for (const path of ["/branding.css", "/api/v1/ping"]) {
    expect(timings.find((item) => item.path === path)?.bytes, path).toBeGreaterThan(0);
  }
});

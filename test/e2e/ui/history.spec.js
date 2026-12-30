const { test, expect } = require("@playwright/test");

async function seedHistory(page) {
  await page.goto("/");
  await page.evaluate(() => {
    localStorage.setItem("openbyte-history-enabled", "true");
    localStorage.setItem("openbyte-history", JSON.stringify(Array.from({ length: 10 }, (_, i) => ({
      ts: Date.now() - 60000 * (i + 1),
      down: i ? 400.04 - i : 500.01, up: 94.04, latency: 19.04, loaded: 65, jitter: 0.01, grade: "C",
    }))));
  });
  await page.reload();
  await expect(page.locator("#startBtn")).toBeEnabled();
}

async function finish(page) {
  await page.evaluate(async () => {
    const load = (name) => import(new URL(name + ".js", document.scripts[0].src));
    const { state } = await load("state");
    const { showResults } = await load("ui");
    Object.assign(state, {
      phase: "results", downloadResult: 500.04, uploadResult: 94.01,
      latencyResult: 19.01, jitterResult: 0, downloadLatency: 65, uploadLatency: 45,
      networkInfo: { ipv4: "192.0.2.1", ipv6: "2001:db8::1", complete: true },
    });
    showResults();
  });
}

test("deltas follow the precision of the displayed measurements", async ({ page }) => {
  await page.goto("/");
  const changes = await page.evaluate(async () => {
    const { speedDelta, latencyDelta } = await import(new URL("presentation.js", document.scripts[0].src));
    return [
      speedDelta(500.04, 500.01), speedDelta(500.05, 500.04),
      speedDelta(1004, 1000), speedDelta(1020, 1030), speedDelta(.7501, .7502),
      latencyDelta(.04, 0), latencyDelta(.05, .04),
    ];
  });
  expect(changes).toEqual(["", "+0.1 Mbps", "", "−0.01 Gbps", "−0.1 kbps", "", "+0.1 ms"]);
});

test("GO stays centered in place as the last saved test changes or disappears", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 720 });
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  await page.evaluate(() => document.fonts.ready);
  const go = page.locator("#startBtn");
  const original = await go.boundingBox();
  expect(original.x + original.width / 2).toBeCloseTo(195, 1);
  await expect(page.locator("#idleHistory")).toBeHidden();
  await page.locator(".preferences-trigger").click();
  await page.locator("#historyPreference").check();
  await page.keyboard.press("Escape");
  await expect(page.locator("#idleHistory")).toBeHidden();
  await page.evaluate(() => {
    localStorage.setItem("openbyte-history", JSON.stringify([
      { ts: Date.now(), down: 1210, up: 0.8 },
      { ts: Date.now() - 60000, down: 29, up: 11 },
    ]));
  });
  await page.reload();
  await expect(page.locator("#idleHistory")).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
  expect(await go.boundingBox()).toEqual(original);
  await expect(page.locator(".last-speeds dd")).toHaveText(["1.21 Gbps", "800.0 kbps"]);
  await page.getByText("All tests", { exact: true }).click();
  await page.locator(".history-remove").first().click();
  await expect(page.locator("#historyDeleteDialog:modal")).toBeVisible();
  await expect(page.locator("#cancelDeleteItem")).toBeFocused();
  await page.locator("#cancelDeleteItem").click();
  await expect(page.locator("#historyDeleteDialog")).not.toBeVisible();
  await expect(page.locator(".history-remove").first()).toBeFocused();
  await expect(page.locator(".last-speeds dd")).toHaveText(["1.21 Gbps", "800.0 kbps"]);
  await page.locator(".history-remove").first().click();
  await page.locator("#confirmDeleteItem").click();
  await expect(page.locator(".last-speeds dd")).toHaveText(["29.0 Mbps", "11.0 Mbps"]);
  await page.locator(".history-remove").click();
  await page.locator("#confirmDeleteItem").click();
  await expect(page.locator("#idleHistory")).toBeHidden();
  await expect(page.locator("#lastTestTime")).toBeEmpty();
});

test("history plots ten tests, compares with a chosen run and deletes only that run", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 568 });
  await seedHistory(page);
  const rows = page.locator(".history-item");
  await expect(page.locator("#historyList")).toBeHidden();
  await page.locator("#historySection summary").click();
  await expect(rows).toHaveCount(10);
  await expect(page.locator(".history-trend svg")).toHaveCount(2);
  await expect(page.locator(".history-trend circle")).toHaveCount(20);
  await expect(rows.first()).toContainText("Latest");
  await rows.last().locator(".history-reading").click();
  await expect(page.locator("#historySummary")).toContainText("Download +109.0 Mbps");
  await expect(page.locator(".history-reading[aria-pressed=true]")).toHaveCount(1);
  await expect(page.locator(".history-trend .trend-compared")).toHaveCount(2);
  await expect(rows.last().locator(".history-remove")).toHaveAccessibleName(/Delete test/);
  await rows.last().locator(".history-remove").click();
  await expect(page.locator("#historyDeleteDialog:modal")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.locator("#historyDeleteDialog")).not.toBeVisible();
  await expect(rows).toHaveCount(10);
  await rows.last().locator(".history-remove").click();
  await page.locator("#confirmDeleteItem").click();
  await expect(rows).toHaveCount(9);
  await expect(page.locator("#historySummary")).toBeEmpty();
  await expect(page.locator(".history-trend circle")).toHaveCount(18);
  expect(await page.evaluate(() => JSON.parse(localStorage.getItem("openbyte-history")).length)).toBe(9);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await page.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
  await page.reload();
  await expect(rows).toHaveCount(9);
});

test.describe("local history dates", () => {
  test.use({ timezoneId: "Europe/Berlin" });

  test("groups across local midnight and distinguishes tests within a minute", async ({ page }) => {
    await page.addInitScript(() => {
      localStorage.setItem("openbyte-history-enabled", "true");
      const times = ["23:15:42", "23:15:08", "22:58:00"];
      localStorage.setItem("openbyte-history", JSON.stringify(times.map((time, i) => ({
        ts: Date.parse("2026-01-01T" + time + "Z"), down: 450 - i, up: 95,
      }))));
    });
    await page.goto("/");
    const history = page.locator("#historyList");
    const open = page.locator("#historySection summary");
    await expect(page.locator("#lastTestTime")).toHaveAttribute("datetime", "2026-01-01T23:15:42.000Z");
    await expect(page.locator("#lastTestTime")).toContainText("12:15 AM");
    await open.click();
    await expect(history.getByRole("heading")).toHaveText(["January 2, 2026", "January 1, 2026"]);
    await expect(history.getByRole("list", { name: "January 2, 2026" }).locator("time"))
      .toHaveText(["12:15:42 AM", "12:15:08 AM"]);
    await expect(history.locator("time").first()).toHaveAttribute("datetime", "2026-01-01T23:15:42.000Z");
    await page.locator(".preferences-trigger").click();
    await page.locator("#languageSelect").selectOption("de");
    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    await expect(page.locator("#lastTestHeading")).toHaveText("Letzter Test");
    await expect(page.locator("#lastTestTime")).toContainText("00:15");
    await expect(page.locator("#lastDownload")).toHaveText("450,0");
    await expect(open).toHaveText("Alle Tests");
    await open.click();
    await expect(history.getByRole("heading")).toHaveText(["2. Januar 2026", "1. Januar 2026"]);
    await expect(history.locator("time")).toHaveText(["00:15:42", "00:15:08", "23:58:00"]);
    const older = history.getByRole("list", { name: "1. Januar 2026" });
    await older.locator(".history-reading").press("Enter");
    await expect(older.locator(".history-reading")).toBeFocused();
    await older.locator(".history-remove").click();
    await expect(page.locator("#historyDeleteTitle")).toHaveText("Gespeicherten Test löschen?");
    await expect(page.locator("#cancelDeleteItem")).toHaveText("Test behalten");
    await expect(page.locator("#confirmDeleteItem")).toHaveText("Test löschen");
    await page.locator("#confirmDeleteItem").click();
    await expect(history.getByRole("heading")).toHaveText(["2. Januar 2026"]);
    await expect(history.locator(".history-remove").last()).toBeFocused();
  });
});

test("history uses an accessible checkmark without tinting or shifting the selected row", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.emulateMedia({ colorScheme: "dark" });
  await seedHistory(page);
  await page.evaluate(() => {
    const entries = JSON.parse(localStorage.getItem("openbyte-history"));
    entries[1].down = 9.1;
    localStorage.setItem("openbyte-history", JSON.stringify(entries));
  });
  await finish(page);
  await expect(page.locator("#resultsAdvisory")).toBeVisible();
  await expect(page.locator("#resultsAdvisory")).toHaveCSS("border-inline-start-width", "0px");
  await page.locator("#historySection summary").click();
  const rows = page.locator("button.history-reading");
  await rows.nth(1).press("Enter");
  const chosen = page.locator(".history-reading[aria-pressed=true]");
  await expect(chosen).toBeFocused();
  await expect(chosen).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
  await expect(chosen).toHaveCSS("box-shadow", "none");
  const positions = await rows.locator(".up").evaluateAll(nodes =>
    nodes.map(node => node.getBoundingClientRect().left));
  expect(new Set(positions).size).toBe(1);
  for (const forcedColors of ["none", "active"]) {
    await page.emulateMedia({ forcedColors });
    await expect(chosen).toHaveCSS("border-inline-start-width", "0px");
    expect(await chosen.locator(".history-when").evaluate(node =>
      getComputedStyle(node, "::after").content)).toContain("✓");
  }
});

test("the comparison updates in place and the chosen baseline survives a language change", async ({ page }) => {
  await seedHistory(page);
  await finish(page);
  await expect(page.locator(".comparison")).toHaveCount(0);
  await expect(page.locator("#historyList")).toBeVisible();
  await expect(page.locator("#historySummary")).toContainText("No visible change");
  await page.locator(".history-reading").last().click();
  const selectedTime = await page.locator(".history-reading").last().locator("time").getAttribute("title");
  await expect(page.locator("#comparisonStatus")).toHaveText("Compared with " + selectedTime);
  await expect(page.locator("#comparisonPicker + .results-main")).toBeVisible();
  await expect(page.locator(".result-primary .comparison")).toHaveText("+109.0 Mbps");
  await expect(page.locator(".results-extra .comparison")).toHaveCount(0);
  await page.locator(".preferences-trigger").click();
  await page.locator("#languageSelect").selectOption("de");
  await expect(page.locator("html")).toHaveAttribute("lang", "de");
  await expect(page.locator(".result-primary .comparison")).toHaveText("+109,0 Mbps");
  expect(await page.evaluate(() => JSON.parse(localStorage.getItem("openbyte-history"))[0].down)).toBe(500.01);
});

test("the time picker and the history list stay in sync across window sizes", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 780 });
  await seedHistory(page);
  await finish(page);
  const select = page.locator("#comparisonSelect");
  const older = page.locator("#compareOlder");
  const newer = page.locator("#compareNewer");
  const history = page.locator("#historySection");
  const chosen = page.locator(".history-reading[aria-pressed=true]");
  await expect(select).toHaveAccessibleName("Compared with");
  await expect(select.locator("option")).toHaveCount(10);
  await expect(newer).toBeDisabled();
  await expect(older).toBeInViewport({ ratio: 1 });
  await older.click();
  await expect(page.locator(".result-primary .comparison")).toHaveText("+101.0 Mbps");
  await expect(newer).toBeEnabled();
  await select.selectOption({ index: 9 });
  await expect(older).toBeDisabled();
  await expect(page.locator(".result-primary .comparison")).toHaveText("+109.0 Mbps");
  await expect(history).not.toHaveAttribute("open");
  expect(await page.evaluate(() => scrollY)).toBe(0);

  await page.setViewportSize({ width: 1080, height: 760 });
  await expect(history).toHaveAttribute("open");
  const main = await page.locator(".results-main").boundingBox();
  const latency = await page.locator(".results-extra").boundingBox();
  const actions = await page.locator("#resultsState .results-actions").boundingBox();
  const list = await history.boundingBox();
  expect(latency.y).toBeGreaterThanOrEqual(main.y + main.height);
  expect(actions.x).toBeGreaterThan(latency.x + latency.width);
  expect(actions.x + actions.width).toBeCloseTo(main.x + main.width, 0);
  expect(list.x).toBeCloseTo(actions.x, 0);
  expect(list.y).toBeGreaterThanOrEqual(actions.y + actions.height);
  await expect(chosen.locator("time")).toHaveAttribute("title", await select.locator("option:checked").innerText());
  await newer.click();
  await expect(page.locator(".result-primary .comparison")).toHaveText("+108.0 Mbps");
  await page.locator("button.history-reading").nth(2).click();
  await expect(select).toHaveJSProperty("selectedIndex", 2);
  await page.locator("#shareBtn").click();
  await expect(page.locator("#cardPanel:modal")).toBeVisible();
  await chosen.focus();
  await expect(page.locator("#closeShare")).toBeFocused();
  await page.locator("#closeShare").click();
  await expect(chosen).toBeVisible();
  await page.locator(".history-item:has([aria-pressed=true]) .history-remove").click();
  await page.locator("#confirmDeleteItem").click();
  await expect(select.locator("option")).toHaveCount(9);
  await expect(select).toHaveJSProperty("selectedIndex", 0);
  await page.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
  await expect(history).not.toHaveAttribute("open");
  await expect(select).toBeFocused();
  await expect(older).toBeInViewport();
});

test("storage events update other tabs and opt-out removes history, graphs and deltas", async ({ page, context }) => {
  await seedHistory(page);
  await finish(page);
  await expect(page.locator("#historyList")).toBeVisible();
  await page.locator(".history-reading").last().click();
  const other = await context.newPage();
  await other.goto("/");
  await other.locator("#historySection summary").click();
  await other.locator(".history-remove").nth(2).click();
  await other.locator("#confirmDeleteItem").click();
  await expect(page.locator(".history-item")).toHaveCount(9);
  await expect(page.locator(".result-primary .comparison")).toHaveText("+109.0 Mbps");
  await other.locator(".preferences-trigger").click();
  await other.locator('[name=themeMode][value=dark]').check({ force: true });
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await expect(page.locator('[name=themeMode][value=dark]')).toBeChecked();
  await other.locator("#historyPreference").click();
  await expect(page.locator(".history-item")).toHaveCount(9);
  await other.getByRole("button", { name: "Delete 9 tests" }).click();
  await expect(other.locator("#idleHistory")).toBeHidden();
  await expect(page.locator("#lastTestTime")).toBeEmpty();
  await expect(page.locator("#historyPreference")).not.toBeChecked();
  await expect(page.locator("#historySection")).toBeHidden();
  await expect(page.locator("#comparisonPicker")).toBeHidden();
  await expect(page.locator("#comparisonSelect option")).toHaveCount(0);
  await expect(page.locator(".comparison, .history-item, .history-trend")).toHaveCount(0);
  await expect(page.locator("#historySummary")).toBeEmpty();

  await page.locator("#shareBtn").click();
  await page.locator("#includeIPs").check();
  await other.locator("#languageSelect").selectOption("de");
  await expect(page.locator("html")).toHaveAttribute("lang", "de");
  await expect(page.locator("#downloadResult")).toHaveText("500,0");
  await expect(page.locator("#jitterResult")).toHaveText("0,0 ms");
  await expect(page.locator("#includeIPs")).not.toBeChecked();
  await expect(page.locator("#networkIPv4")).toHaveText("192.0.2.1");
  await expect(page.locator("#networkIPv6")).toHaveText("2001:db8::1");
  expect(await page.evaluate(() => [localStorage.getItem("openbyte-history"), sessionStorage.length])).toEqual([null, 0]);
  await page.reload();
  await expect(page.locator("#idleState")).toBeVisible();
});

test("a language switch during measurement waits for the test to finish", async ({ page }) => {
  await page.goto("/?maxStreams=1&measureDuration=1&rampDuration=1");
  await page.locator("#startBtn").click();
  await page.locator(".preferences-trigger").click();
  await page.locator("#languageSelect").selectOption("de");
  await expect(page.locator("#languageNotice")).toBeVisible();
  await expect(page.locator("#testingState")).toBeVisible();
  await expect(page.locator("html")).toHaveAttribute("lang", "de", { timeout: 60000 });
  await expect(page.locator("#resultsState")).toBeVisible();
  await expect(page.locator("#downloadResult")).not.toHaveText("0,0");
  expect(await page.evaluate(() => localStorage.getItem("openbyte-history"))).toBeNull();
});

test("a newly completed run cancels a pending history deletion even at the ten-test limit", async ({ page }) => {
  await seedHistory(page);
  await page.locator(".preferences-trigger").click();
  await page.getByRole("switch").click();
  await expect(page.locator("#deleteHistory")).toHaveText("Delete 10 tests");
  await page.evaluate(async () => {
    const load = name => import(new URL(name + ".js", document.scripts[0].src));
    const { state } = await load("state");
    const { recordRunInHistory } = await load("history");
    Object.assign(state, { completedAt: Date.now(), downloadResult: 777, uploadResult: 123 });
    recordRunInHistory();
  });
  await expect(page.locator("#historyNotice")).toContainText("The saved tests changed");
  await expect(page.locator("#deleteHistory")).toBeHidden();
  await expect(page.getByRole("switch")).toBeChecked();
  const saved = await page.evaluate(() => JSON.parse(localStorage.getItem("openbyte-history")));
  expect(saved).toHaveLength(10);
  expect(saved[0].down).toBe(777);
});

test("blocked session storage keeps the completed test readable on a language change", async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, "sessionStorage", {
      get() { throw new DOMException("Unavailable", "SecurityError"); },
    });
  });
  await page.goto("/");
  await expect(page.locator("#startBtn")).toBeEnabled();
  await page.locator("#addressToggle").click();
  await expect(page.locator("#idleNetworkIPv4")).toHaveText("Hidden");
  await finish(page);
  await page.locator(".preferences-trigger").click();
  await page.locator("#languageSelect").selectOption("de");
  await expect(page.locator("#languageNotice")).toBeVisible();
  await expect(page.locator("#downloadResult")).toHaveText("500.0");
  expect(await page.evaluate(() => localStorage.getItem("openbyte-history"))).toBeNull();
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("lang", "de");
});

test("enlarged German readings and comparisons use the available width on narrow phones", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 740 });
  await page.addInitScript(() => localStorage.setItem("openbyte-language", "de"));
  await seedHistory(page);
  await page.evaluate(async () => {
    document.documentElement.style.fontSize = "200%";
    await document.fonts.ready;
    localStorage.setItem("openbyte-history", JSON.stringify([
      { ts: Date.now() - 60000, down: 450, up: 110, latency: 12, loaded: 15, grade: "A+" },
    ]));
  });
  await finish(page);
  await expect(page.locator("#latencyChangeResult ~ .comparison")).toHaveText("+43 ms");
  const cards = page.locator("#resultsState .results-main .result-card");
  await expect(cards).toHaveCount(2);
  for (const card of await cards.all()) {
    const reading = await card.locator(".reading").boundingBox();
    expect(reading.width).toBeCloseTo((await card.boundingBox()).width, 0);
    const value = await card.locator(".result-value").boundingBox();
    const unit = await card.locator(".result-unit").boundingBox();
    expect(unit.y).toBeLessThan(value.y + value.height);
  }
  const lines = await page.getByText("Änderung", { exact: true }).filter({ visible: true }).evaluate(label => {
    const range = document.createRange();
    range.selectNodeContents(label);
    return range.getClientRects().length;
  });
  expect(lines).toBe(1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
});

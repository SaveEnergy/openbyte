const { test, expect } = require("@playwright/test");

test.describe("preferences dialog", () => {
  test("groups language, appearance, and result storage on every page", async ({
    page,
  }) => {
    for (const path of ["/", "/privacy", "/results/00000000"]) {
      await page.goto(path);

      const menu = page.locator("#preferencesMenu");
      await expect(menu).not.toHaveAttribute("open", "");
      await page.locator(".preferences-trigger").click();
      await expect(page.getByRole("dialog", { name: "Preferences" })).toBeVisible();
      await expect(page.locator("#languageSelect")).toBeVisible();
      await expect(page.locator('input[name="themeMode"]')).toHaveCount(3);
      await expect(page.locator(".theme-option-icon")).toHaveCount(3);
      await expect(page.getByRole("radio", { name: "System" })).toBeVisible();
      await expect(page.getByRole("radio", { name: "Light" })).toBeVisible();
      await expect(page.getByRole("radio", { name: "Dark" })).toBeVisible();
      await expect(page.getByRole("switch")).toBeVisible();
    }
  });

  test("supports keyboard dismissal and closes on outside interaction", async ({
    page,
  }) => {
    await page.goto("/");

    const menu = page.locator("#preferencesMenu");
    const trigger = page.locator(".preferences-trigger");
    await trigger.focus();
    await page.keyboard.press("Enter");
    await expect(menu).toHaveAttribute("open", "");

    await expect(page.locator(".preferences-close")).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.getByRole("radio", { name: "System" })).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.locator("#languageSelect")).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(menu).not.toHaveAttribute("open", "");
    await expect(trigger).toBeFocused();

    await trigger.click();
    await expect(menu).toHaveAttribute("open", "");
    await page.mouse.click(10, 10);
    await expect(menu).not.toHaveAttribute("open", "");

    await trigger.click();
    await page.getByRole("switch").focus();
    await page.keyboard.press("Tab");
    await expect(menu).toHaveAttribute("open", "");
    await page.getByRole("button", { name: "Close preferences" }).click();
    await expect(menu).not.toHaveAttribute("open", "");
    await expect(trigger).toBeFocused();
  });

  test("keeps theme tiles clickable when pointer input does not move focus", async ({
    page,
  }) => {
    await page.goto("/");
    await page.locator(".preferences-trigger").click();

    const menu = page.locator("#preferencesMenu");
    const light = page.getByRole("radio", { name: "Light" });
    const lightTile = page.locator('.theme-option:has(input[value="light"])');
    await lightTile.evaluate((tile) => {
      tile.addEventListener(
        "pointerdown",
        () => {
          if (document.activeElement instanceof HTMLElement) {
            document.activeElement.blur();
          }
        },
        { once: true },
      );
    });

    const bounds = await lightTile.boundingBox();
    expect(bounds).not.toBeNull();
    await page.mouse.move(
      bounds.x + bounds.width / 2,
      bounds.y + bounds.height / 2,
    );
    await page.mouse.down();
    await page.waitForTimeout(25);
    await expect(menu).toHaveAttribute("open", "");
    await page.mouse.up();
    await expect(light).toBeChecked();
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  });

  test("keeps native keyboard behavior for theme tiles and history switch", async ({
    page,
  }) => {
    await page.goto("/");
    await page.locator(".preferences-trigger").click();

    const system = page.getByRole("radio", { name: "System" });
    const light = page.getByRole("radio", { name: "Light" });
    const history = page.getByRole("switch");
    await expect(system).toBeChecked();

    await system.focus();
    await page.keyboard.press("ArrowRight");
    await expect(light).toBeChecked();
    expect(
      await page.evaluate(() => localStorage.getItem("openbyte-theme")),
    ).toBe("light");

    await page.keyboard.press("Tab");
    await expect(page.locator("#languageSelect")).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(history).toBeFocused();
    await page.keyboard.press("Space");
    await expect(history).toBeChecked();
  });

  test("never creates result storage before explicit opt-in", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      localStorage.setItem(
        "openbyte-history",
        JSON.stringify([{ ts: Date.now(), down: 10, up: 5 }]),
      );
    });
    await page.goto("/privacy");

    expect(
      await page.evaluate(() => ({
        enabled: localStorage.getItem("openbyte-history-enabled"),
        entries: localStorage.getItem("openbyte-history"),
      })),
    ).toEqual({ enabled: null, entries: null });

    await page.locator(".preferences-trigger").click();
    const history = page.getByRole("switch");
    await expect(history).not.toBeChecked();
    await history.check();
    expect(
      await page.evaluate(() => ({
        enabled: localStorage.getItem("openbyte-history-enabled"),
        entries: localStorage.getItem("openbyte-history"),
      })),
    ).toEqual({ enabled: "true", entries: null });

    await history.uncheck();
    expect(
      await page.evaluate(() => ({
        enabled: localStorage.getItem("openbyte-history-enabled"),
        entries: localStorage.getItem("openbyte-history"),
      })),
    ).toEqual({ enabled: null, entries: null });
  });

  test("previews the effective palette and keeps explicit choices fixed", async ({ page }) => {
    await page.emulateMedia({ colorScheme: "dark" });
    await page.goto("/");
    await page.locator(".preferences-trigger").click();
    const effective = page.locator("#effectiveTheme");
    await expect(effective).toHaveText("System · Dark");
    await expect(page.locator(".theme-option-icon .preview-light")).toHaveCount(2);
    await expect(page.locator(".theme-option-icon .preview-dark")).toHaveCount(2);
    await page.emulateMedia({ colorScheme: "light" });
    await expect(effective).toHaveText("System · Light");
    await page.getByRole("radio", { name: "Light" }).check();
    await page.emulateMedia({ colorScheme: "dark" });
    await expect(effective).toHaveText("Light");
    await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
    await page.getByRole("radio", { name: "System" }).check();
    await expect(effective).toHaveText("System · Dark");
  });

  test("adapts the open panel to available space and keeps Close in reach", async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem("openbyte-language", "de"));
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width: 375, height: 620 });
    await page.goto("/");
    await page.locator(".preferences-trigger").click();
    const panel = page.getByRole("dialog", { name: "Einstellungen" });
    const close = panel.getByRole("button", { name: "Einstellungen schließen" });
    const phone = await panel.boundingBox();
    expect(phone.y + phone.height).toBeCloseTo(620);
    expect(phone.width).toBe(375);
    await page.setViewportSize({ width: 1080, height: 720 });
    const group = await panel.locator("fieldset").boundingBox();
    const language = await panel.locator("#languageSelect").boundingBox();
    expect(group.x + group.width).toBeLessThan(language.x);
    await page.setViewportSize({ width: 568, height: 320 });
    const side = await panel.boundingBox();
    expect(side.x).toBeGreaterThan(0);
    expect(side.x + side.width).toBeCloseTo(568);
    await expect(panel.getByRole("switch")).toBeInViewport({ ratio: 1 });
    const body = panel.locator(".preferences-body");
    expect(await body.evaluate(el => el.scrollHeight - el.clientHeight)).toBe(0);
    await page.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
    expect((await panel.boundingBox()).width).toBe(568);
    await page.setViewportSize({ width: 320, height: 568 });
    const buttons = await panel.getByRole("radio").all();
    const first = await buttons[0].boundingBox();
    const last = await buttons[2].boundingBox();
    expect(first.y + first.height).toBeLessThan(last.y);
    const original = await close.boundingBox();
    await body.evaluate(el => { el.scrollTop = el.scrollHeight; });
    expect(await body.evaluate(el => el.scrollTop)).toBeGreaterThan(0);
    expect(await close.boundingBox()).toEqual(original);
    await expect(close).toBeInViewport({ ratio: 1 });
    await expect(panel.getByRole("switch")).toBeInViewport({ ratio: 1 });
    expect(await body.evaluate(el => el.scrollWidth - el.clientWidth)).toBe(0);
  });

  test("Keep, Escape, Close and the backdrop preserve saved history", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 568 });
    await page.addInitScript(() => {
      localStorage.setItem("openbyte-language", "de");
      localStorage.setItem("openbyte-history-enabled", "true");
      localStorage.setItem("openbyte-history", JSON.stringify(Array.from({ length: 6 },
        (_, i) => ({ ts: Date.now() - i * 1000, down: 100 + i, up: 20 }))));
    });
    await page.goto("/privacy");
    await page.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
    await page.locator(".preferences-trigger").click();
    const control = page.getByRole("switch");
    const keep = page.getByRole("button", { name: "Tests behalten" });
    const remove = page.getByRole("button", { name: "6 Tests löschen" });
    const saved = () => page.evaluate(() => localStorage.getItem("openbyte-history"));
    const before = await saved();
    for (const action of ["keep", "escape", "close", "backdrop"]) {
      await control.click();
      await expect(keep).toBeFocused();
      await expect(remove).toBeInViewport({ ratio: 1 });
      await expect(page.locator("#historyConsequence")).toHaveText("Das löscht 6 Tests aus diesem Browser.");
      if (action === "keep") await keep.click();
      if (action === "escape") await page.keyboard.press("Escape");
      if (action === "close" || action === "backdrop") {
        if (action === "close") await page.locator(".preferences-close").click();
        else await page.mouse.click(10, 10);
        await expect(page.locator(".preferences-trigger")).toBeFocused();
        await page.locator(".preferences-trigger").click();
      } else {
        await expect(control).toBeFocused();
      }
      await expect(control).toBeChecked();
      expect(await saved()).toBe(before);
    }
    await control.click();
    await remove.click();
    await expect(control).not.toBeChecked();
    expect(await saved()).toBeNull();
  });

  test("a replacement test in another tab invalidates the deletion review", async ({ page, context }) => {
    await page.goto("/");
    await page.evaluate(() => {
      localStorage.setItem("openbyte-history-enabled", "true");
      localStorage.setItem("openbyte-history", JSON.stringify([{ ts: 1, down: 100, up: 10 }]));
    });
    const other = await context.newPage();
    await other.goto("/results/00000000");
    await other.locator(".preferences-trigger").click();
    await other.getByRole("switch").click();
    await expect(other.locator("#deleteHistory")).toHaveText("Delete 1 test");
    const replacement = JSON.stringify([{ ts: 2, down: 200, up: 50 }]);
    await page.evaluate(raw => localStorage.setItem("openbyte-history", raw), replacement);
    await expect(other.locator("#historyNotice")).toContainText("The saved tests changed");
    await expect(other.locator("#deleteHistory")).toBeHidden();
    await expect(other.getByRole("switch")).toBeChecked();
    expect(await other.evaluate(() => localStorage.getItem("openbyte-history"))).toBe(replacement);
  });

  test("removes the legacy automatic probe cache during upgrade", async ({
    page,
  }) => {
    await page.addInitScript(() => {
      localStorage.setItem("openbyte-probe-skip", '{"v4.example":4102444800000}');
    });
    await page.goto("/");

    expect(
      await page.evaluate(() => localStorage.getItem("openbyte-probe-skip")),
    ).toBeNull();
  });
});

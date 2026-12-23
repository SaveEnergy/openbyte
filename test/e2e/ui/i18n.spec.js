const { test, expect } = require("@playwright/test");

const resultPayload = {
  download_mbps: 123.45,
  upload_mbps: 67.89,
  latency_ms: 12.3,
  jitter_ms: 1.2,
  loaded_latency_ms: 18.4,
  bufferbloat_grade: "A",
  ipv4: "192.0.2.1",
  ipv6: "2001:db8::1",
  server_name: "playwright-server",
};

async function createResult(request, payload = resultPayload) {
  const response = await request.post("/api/v1/results", { data: payload });
  expect(response.ok()).toBeTruthy();
  return response.json();
}

test.describe("English and German localization", () => {
  test("catalogs have matching keys, placeholders, and HTML references", async ({
    page,
  }) => {
    await page.goto("/");
    const audit = await page.evaluate(async () => {
      const [{ en }, { de }] = await Promise.all([
        import(new URL("locale-en.js", document.scripts[0].src)),
        import(new URL("locale-de.js", document.scripts[0].src)),
      ]);
      const placeholders = (value) =>
        [...value.matchAll(/\{([a-zA-Z][a-zA-Z0-9]*)\}/g)]
          .map((match) => match[1])
          .sort();
      const enKeys = Object.keys(en).sort();
      const deKeys = Object.keys(de).sort();
      const semanticErrorKeys = [
        "worker.unsupported",
        "worker.failed",
        "worker.unreadable",
        "download.network",
        "upload.network",
        "server.overloaded",
        "download.noStreams",
        "upload.noStreams",
      ];
      const placeholderMismatches = enKeys.filter(
        (key) =>
          JSON.stringify(placeholders(en[key])) !==
          JSON.stringify(placeholders(de[key])),
      );
      const htmlKeys = new Set();
      const missingBundleKeys = [];
      const unexpectedBundleKeys = [];
      // Include dynamic keys that the HTML scan cannot see.
      const pageKeys = {
        "/index.html": ["test.startShort", "announcement.complete", ...semanticErrorKeys],
        "/results.html": ["meta.shared.title", "error.resultServer", "error.resultTimeout"],
        "/privacy.html": ["privacy.scope.body"],
      };
      for (const path of Object.keys(pageKeys)) {
        const html = await (await fetch(path)).text();
        const document = new DOMParser().parseFromString(html, "text/html");
        const src = document.querySelector("script[type=module]").getAttribute("src");
        const bundle = await (await fetch(src)).text();
        // A call site can still mention a key missing from the catalog.
        const hasTranslation = (key) => bundle.includes(`${JSON.stringify(key)}:`);
        for (const [owner, keys] of Object.entries(pageKeys)) {
          for (const key of keys) {
            const present = hasTranslation(key);
            if (owner === path && !present) missingBundleKeys.push([path, key]);
            if (owner !== path && present) unexpectedBundleKeys.push([path, key]);
          }
        }
        for (const element of document.querySelectorAll("*")) {
          for (const attribute of element.attributes) {
            if (attribute.name.startsWith("data-i18n")) {
              htmlKeys.add(attribute.value);
              if (!hasTranslation(attribute.value)) {
                missingBundleKeys.push([path, attribute.value]);
              }
            }
          }
        }
      }
      return {
        sameKeys: JSON.stringify(enKeys) === JSON.stringify(deKeys),
        blankEnglish: enKeys.filter((key) => !en[key].trim()),
        blankGerman: deKeys.filter((key) => !de[key].trim()),
        placeholderMismatches,
        missingBundleKeys,
        unexpectedBundleKeys,
        missingHTMLKeys: [...htmlKeys].filter((key) => !(key in en)),
        missingSemanticErrorKeys: semanticErrorKeys.filter(
          (key) => !(key in en),
        ),
      };
    });

    expect(audit).toEqual({
      sameKeys: true,
      blankEnglish: [],
      blankGerman: [],
      placeholderMismatches: [],
      missingBundleKeys: [],
      unexpectedBundleKeys: [],
      missingHTMLKeys: [],
      missingSemanticErrorKeys: [],
    });
  });

  test("stored choice wins, reloads on change, and Auto restores browser locale", async ({
    browser,
  }) => {
    const context = await browser.newContext({
      locale: "de-DE",
      viewport: { width: 320, height: 800 },
    });
    const page = await context.newPage();
    await page.goto("/");
    await page.evaluate(() => {
      localStorage.setItem("openbyte-language", "en");
    });

    await page.goto("/?lang=de&maxStreams=2&measureDuration=1");
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
    await expect(page.locator("#languageSelect")).toHaveValue("en");

    await page.locator(".preferences-trigger").click();
    await Promise.all([
      page.waitForEvent("domcontentloaded"),
      page.locator("#languageSelect").selectOption("de"),
    ]);
    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    await expect(page.locator("#languageSelect")).toHaveValue("de");
    expect(
      await page.evaluate(
        () => performance.getEntriesByType("navigation")[0]?.type,
      ),
    ).toBe("reload");
    expect(new URL(page.url()).searchParams.get("maxStreams")).toBe("2");
    expect(new URL(page.url()).searchParams.get("measureDuration")).toBe("1");
    expect(
      await page.evaluate(() => localStorage.getItem("openbyte-language")),
    ).toBe("de");

    await page.evaluate(() => {
      const url = new URL(globalThis.location.href);
      url.searchParams.set("lang", "en");
      history.replaceState(history.state, "", url);
    });
    await page.locator(".preferences-trigger").click();
    await Promise.all([
      page.waitForEvent("domcontentloaded"),
      page.locator("#languageSelect").selectOption("auto"),
    ]);
    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    await expect(page.locator("#languageSelect")).toHaveValue("auto");
    await expect(page.locator('#languageSelect option[value="auto"]')).toHaveText(
      "System · DE",
    );
    await page.locator(".preferences-trigger").click();
    const labelFit = await page.locator("#languageSelect").evaluate((select) => {
      const styles = getComputedStyle(select);
      const canvas = document.createElement("canvas");
      const context = canvas.getContext("2d");
      context.font = styles.font;
      return {
        available:
          select.clientWidth -
          Number.parseFloat(styles.paddingLeft) -
          Number.parseFloat(styles.paddingRight),
        required: context.measureText(select.selectedOptions[0].textContent).width,
      };
    });
    expect(labelFit.available).toBeGreaterThanOrEqual(labelFit.required);
    expect(
      await page.evaluate(() => localStorage.getItem("openbyte-language")),
    ).toBeNull();
    await context.close();
  });

  test("System names the browser locale behind a stored override", async ({
    page,
  }) => {
    await page.goto("/");
    await page.evaluate(() => {
      localStorage.setItem("openbyte-language", "de");
    });
    await page.reload();
    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    await expect(page.locator("#languageSelect")).toHaveValue("de");
    await expect(page.locator('#languageSelect option[value="auto"]')).toHaveText(
      "System · EN",
    );
    await page.locator(".preferences-trigger").click();
    await Promise.all([
      page.waitForEvent("domcontentloaded"),
      page.locator("#languageSelect").selectOption("auto"),
    ]);
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
    await expect(page.locator("#languageSelect")).toHaveValue("auto");
  });
});

test.describe("German UI", () => {
  test.use({ locale: "de-DE", timezoneId: "Europe/Berlin" });

  test("auto-detects German and localizes static, accessible, and formatted content", async ({
    page,
  }) => {
    await page.goto("/");

    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    await expect(page.locator("#languageSelect")).toHaveValue("auto");
    await expect(page.locator("#startBtn .start-btn-text")).toHaveText("GO");
    await expect(page.locator("#startBtn")).toHaveAttribute(
      "aria-label",
      /GO.*Speedtest starten/,
    );
    await expect(
      page.getByRole("heading", { name: "Öffentliche IP-Adressen" }),
    ).toBeVisible();
    await expect(page.locator(".stats-help summary")).toHaveText(
      "Was bedeuten die Werte?",
    );
    await page.locator(".preferences-trigger").click();
    await expect(page.locator(".preferences-title")).toHaveText("Einstellungen");
    await expect(page.getByText("Darstellung", { exact: true })).toBeVisible();
    await expect(page.getByText("Dunkel", { exact: true })).toBeVisible();
    await expect(page.locator('meta[name="description"]')).toHaveAttribute(
      "content",
      /Open-source internet speed test/,
    );

    const formatted = await page.evaluate(async () => {
      const {
        formatJitter,
        formatLatency,
        formatLatencyChange,
        formatLoadedLatencyAdvisory,
        formatSpeed,
      } = await import(new URL("presentation.js", document.scripts[0].src));
      return {
        kbps: formatSpeed(0.03056),
        mbps: formatSpeed(123.45),
        gbps: formatSpeed(1234.56),
        latency: formatLatency(12.34),
        jitter: [0, null, 0.53].map(formatJitter),
        changes: [8.6, 10.1, 0, null].map((loaded) => formatLatencyChange(10.1, loaded)),
        decrease: formatLoadedLatencyAdvisory({ idleLatency: 10.1, loadedLatency: 8.6 }),
        advisory: formatLoadedLatencyAdvisory({
          idleLatency: 10,
          loadedLatency: 82,
        }),
      };
    });
    expect(formatted.kbps).toEqual({ value: "30,6", unit: "kbps" });
    expect(formatted.mbps).toEqual({ value: "123,5", unit: "Mbps" });
    expect(formatted.gbps).toEqual({ value: "1,23", unit: "Gbps" });
    expect(formatted.latency).toBe("12,3 ms");
    expect(formatted.jitter).toEqual(["0,0 ms", "—", "0,5 ms"]);
    expect(formatted.changes).toEqual(["-1,5 ms", "0 ms", "—", "—"]);
    expect(formatted.decrease).toBe("");
    expect(formatted.advisory).toBe(
      "Unter Last können Anrufe und Spiele ins Stocken geraten.",
    );
  });

  test("localizes a shared result without propagating locale links", async ({
    page,
    request,
  }) => {
    const payload = await createResult(request);
    await page.goto(`/results/${payload.id}`);

    await expect(page.locator("html")).toHaveAttribute("lang", "de");
    await expect(page.locator("#resultView")).toBeVisible();
    await expect(page.locator("#downloadResult")).toHaveText("123,5");
    await expect(page.locator("#uploadResult")).toHaveText("67,9");
    await expect(page.locator("#latencyResult")).toHaveText("12,3 ms");
    await expect(page.locator("#latencyChangeResult")).toHaveText("+6,1 ms");
    await expect(
      page.getByText("Öffentliche IP-Adressen beim Test"),
    ).toBeVisible();
    await expect(page.getByText("Geteilt am")).toBeVisible();
    await expect(page.locator("#sharedAt")).toContainText(/\d{1,2}\.\d{1,2}\.\d{4}/);
    expect(
      await page.locator('a[href^="/"]').evaluateAll((links) =>
        links.some((link) => new URL(link.href).searchParams.has("lang")),
      ),
    ).toBe(false);
  });

  test("uses worker error codes directly as catalog keys", async ({
    page,
  }) => {
    await page.route("**/speedtest-worker.js", async (route) => {
      await route.fulfill({
        status: 200,
        contentType: "application/javascript",
        body: `globalThis.addEventListener("message", () => {
          globalThis.postMessage({
            type: "error",
            name: "Error",
            code: "download.network"
          });
        }, { once: true });`,
      });
    });
    await page.goto("/?maxStreams=1&measureDuration=1&rampDuration=1");
    await page.locator("#startBtn").click();

    await expect(page.locator("#errorToast")).toBeVisible({ timeout: 20_000 });
    await expect(page.locator("#errorMessage")).toHaveText(
      "Netzwerkfehler während des Downloads. Bitte erneut versuchen.",
    );
  });

  test("German controls and toast stay inside a 320px viewport", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 720 });
    await page.goto("/");
    await page.evaluate(async () => {
      const { showError } = await import(new URL("ui.js", document.scripts[0].src));
      showError("server.overloaded");
    });
    // Importing shared preferences through ui.js must preserve the page catalog.
    await expect(page.locator(".start-btn-text")).toHaveText("GO");
    await expect(page.locator("#errorToast")).toBeVisible();
    await page.locator(".preferences-trigger").click();

    const audit = await page.evaluate(() => {
      const bounds = (element) => {
        const rect = element.getBoundingClientRect();
        return {
          left: rect.left,
          right: rect.right,
          height: rect.height,
        };
      };
      return {
        viewportWidth: innerWidth,
        scrollWidth: document.documentElement.scrollWidth,
        trigger: bounds(document.querySelector(".preferences-trigger")),
        panel: bounds(document.querySelector(".preferences-panel")),
        language: bounds(document.getElementById("languageSelect")),
        theme: bounds(document.querySelector(".theme-option span")),
        history: bounds(document.querySelector(".history-preference")),
        toast: bounds(document.getElementById("errorToast")),
      };
    });

    expect(audit.scrollWidth).toBeLessThanOrEqual(audit.viewportWidth);
    for (const control of [
      audit.trigger,
      audit.panel,
      audit.language,
      audit.theme,
      audit.history,
      audit.toast,
    ]) {
      expect(control.left).toBeGreaterThanOrEqual(0);
      expect(control.right).toBeLessThanOrEqual(audit.viewportWidth);
    }
    expect(audit.trigger.height).toBeGreaterThanOrEqual(44);
    expect(audit.language.height).toBeGreaterThanOrEqual(44);
    expect(audit.theme.height).toBeGreaterThanOrEqual(44);
    expect(audit.history.height).toBeGreaterThanOrEqual(44);
  });
});

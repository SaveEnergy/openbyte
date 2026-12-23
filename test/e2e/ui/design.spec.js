const { test, expect } = require("@playwright/test");

function channelLuminance(channel) {
  const value = channel / 255;
  return value <= 0.04045
    ? value / 12.92
    : ((value + 0.055) / 1.055) ** 2.4;
}

function luminance(hex) {
  const channels = hex
    .replace("#", "")
    .match(/.{2}/g)
    .map((value) => Number.parseInt(value, 16));
  return (
    0.2126 * channelLuminance(channels[0]) +
    0.7152 * channelLuminance(channels[1]) +
    0.0722 * channelLuminance(channels[2])
  );
}

function contrast(first, second) {
  const values = [luminance(first), luminance(second)].sort((a, b) => b - a);
  return (values[0] + 0.05) / (values[1] + 0.05);
}

async function showSyntheticResult(page) {
  await page.evaluate(async () => {
    const { state } = await import(new URL("state.js", document.scripts[0].src));
    const { showResults } = await import(new URL("ui.js", document.scripts[0].src));
    Object.assign(state, {
      phase: "results",
      downloadResult: 320,
      uploadResult: 48,
      latencyResult: 10,
      jitterResult: 1.5,
      downloadLatency: 82,
      uploadLatency: 74,
    });
    showResults();
  });
}

test.describe("brand and localized layout", () => {
  test.beforeEach(async ({ page }) => {
    await page.addInitScript(() => {
      localStorage.setItem("openbyte-theme", "light");
      localStorage.setItem("openbyte-language", "de");
    });
  });

  test("Classic keeps mint branding while using accessible light-theme text", async ({
    page,
  }) => {
    await page.goto("/");
    await expect(page.locator(".current-intro")).toBeHidden();
    const styles = await page.evaluate(() => {
      const root = getComputedStyle(document.documentElement);
      const read = (selector) => getComputedStyle(document.querySelector(selector));
      return {
        brand: root.getPropertyValue("--brand-primary").trim(),
        accent: root.getPropertyValue("--accent-primary").trim(),
        background: root.getPropertyValue("--bg-secondary").trim(),
        controlBorder: root.getPropertyValue("--control-border").trim(),
        buttonFont: read("#startBtn").fontFamily,
        hintFont: read(".start-btn-hint").fontFamily,
        selectFont: read("#languageSelect").fontFamily,
        displayFont: read(".start-btn-text").fontFamily,
        displayWeight: read(".start-btn-text").fontWeight,
        logoWeight: read(".logo").fontWeight,
        logoAccent: read(".logo-accent").boxShadow,
        dialStart: read(".dial-start").stopColor,
        dialEnd: read(".dial-end").stopColor,
        restart: read("#restartBtn").backgroundColor,
        share: read("#shareBtn").backgroundColor,
        fontSynthesis: root.fontSynthesis,
        dark: (() => {
          document.documentElement.dataset.theme = "dark";
          const darkRoot = getComputedStyle(document.documentElement);
          return {
            background: darkRoot.getPropertyValue("--bg-secondary").trim(),
            controlBorder: darkRoot
              .getPropertyValue("--control-border")
              .trim(),
          };
        })(),
      };
    });

    expect(styles.brand).toBe("#00d4aa");
    expect(styles.accent).toBe("#00796b");
    expect(contrast(styles.controlBorder, styles.background)).toBeGreaterThanOrEqual(
      3,
    );
    expect(
      contrast(styles.dark.controlBorder, styles.dark.background),
    ).toBeGreaterThanOrEqual(3);
    expect(styles.buttonFont).toContain("DM Sans");
    expect(styles.hintFont).toContain("DM Sans");
    expect(styles.selectFont).toContain("DM Sans");
    expect(styles.displayFont).toContain("DM Sans");
    expect(styles.displayWeight).toBe("600");
    expect(styles.logoWeight).toBe("600");
    expect(styles.logoAccent).toBe("none");
    expect(styles.dialStart).toBe("rgb(0, 121, 107)");
    expect(styles.dialEnd).toBe("rgb(81, 83, 181)");
    expect(styles.restart).toBe("rgb(0, 212, 170)");
    expect(styles.share).toBe("rgb(233, 237, 243)");
    expect(contrast(styles.accent, styles.background)).toBeGreaterThanOrEqual(3);
    expect(styles.fontSynthesis).toBe("none");
  });

  test("press feedback respects reduced motion", async ({ page }) => {
    await page.goto("/");
    const trigger = page.locator(".preferences-trigger");
    for (const reducedMotion of ["no-preference", "reduce"]) {
      await page.emulateMedia({ reducedMotion });
      await trigger.hover();
      await page.mouse.down();
      await expect(trigger).toHaveCSS("opacity", "0.76");
      await expect(trigger).toHaveCSS("scale", reducedMotion === "reduce" ? "none" : "0.97");
      await page.mouse.move(2, 2);
      await page.mouse.up();
      await expect(trigger).toHaveCSS("opacity", "1");
    }
  });

  test("keeps the preferences trigger and panel inside narrow headers", async ({
    page,
  }) => {
    await page.goto("/");
    await page.locator(".preferences-trigger").click();
    for (const width of [320, 390, 430, 600]) {
      await page.setViewportSize({ width, height: 800 });
      const layout = await page.evaluate(() => {
        const rect = (selector) => {
          const bounds = document.querySelector(selector).getBoundingClientRect();
          return { left: bounds.left, right: bounds.right, height: bounds.height };
        };
        return {
          scrollWidth: document.documentElement.scrollWidth,
          viewportWidth: innerWidth,
          wordmark: rect(".brand-wordmark"),
          trigger: rect(".preferences-trigger"),
          panel: rect(".preferences-panel"),
          select: rect("#languageSelect"),
          theme: rect(".theme-option span"),
          history: rect(".history-preference"),
          server: rect("#serverName"),
          dot: rect(".server-dot"),
        };
      });
      expect(layout.scrollWidth).toBeLessThanOrEqual(layout.viewportWidth);
      expect(layout.wordmark.right).toBeLessThanOrEqual(layout.trigger.left);
      expect(await page.locator(".brand-wordmark").evaluate(
        (node) => node.scrollWidth <= node.clientWidth,
      )).toBe(true);
      for (const control of [
        layout.trigger,
        layout.panel,
        layout.select,
        layout.theme,
        layout.history,
      ]) {
        expect(control.left).toBeGreaterThanOrEqual(0);
        expect(control.right).toBeLessThanOrEqual(layout.viewportWidth);
      }
      expect(layout.trigger.height).toBeGreaterThanOrEqual(44);
      expect(layout.select.height).toBeGreaterThanOrEqual(44);
      expect(layout.theme.height).toBeGreaterThanOrEqual(44);
      expect(layout.history.height).toBeGreaterThanOrEqual(44);
      expect(layout.dot.height).toBeGreaterThan(0);
      expect(layout.dot.right).toBeLessThan(layout.server.left);
      expect(layout.server.right).toBeLessThanOrEqual(layout.trigger.left);
    }
  });

  test("wraps server names and IPv6 groups at large text sizes on a narrow phone", async ({ page }) => {
    const ipv6 = "2001:db8:deca:acdc:1122:33ff:fe44:5566";
    await page.setViewportSize({ width: 320, height: 568 });
    await page.route("**/api/v1/ping?meta=1", (route) =>
      route.fulfill({ json: { client_ip: ipv6, server_name: "Freiburg im Breisgau" } }),
    );
    await page.goto("/");
    await expect(page.locator("#startBtn")).toBeEnabled();
    await page.evaluate(async () => {
      document.documentElement.style.fontSize = "200%";
      await document.fonts.ready;
    });

    const address = page.locator("#idleNetworkIPv6");
    await expect(address).toHaveText(ipv6, { useInnerText: true });
    for (const el of [page.locator("#serverName"), address]) {
      const { lines, overflow } = await el.evaluate((node) => ({
        lines: node.clientHeight / parseFloat(getComputedStyle(node).lineHeight),
        overflow: node.scrollWidth - node.clientWidth,
      }));
      expect(lines).toBeGreaterThan(1);
      expect(overflow).toBeLessThanOrEqual(0);
    }
    const label = await page.locator(".public-ip-label", { hasText: "IPv6" }).boundingBox();
    expect((await address.boundingBox()).y).toBeGreaterThanOrEqual(label.y + label.height);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);

    const skip = page.locator(".skip-link");
    const bounds = await skip.boundingBox();
    expect(bounds.y + bounds.height).toBeLessThanOrEqual(0);
    await skip.focus();
    await expect(skip).toBeInViewport({ ratio: 1 });
  });

  test("Classic keeps live readings inside the ring and Cancel easy to reach", async ({ page }) => {
    await page.goto("/");
    await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      ui.showState("testing");
      ui.updateSpeed(123450, "download");
      await document.fonts.ready;
    });
    for (const width of [320, 1280]) {
      await page.setViewportSize({ width, height: 720 });
      const ring = await page.locator(".instrument-ring").boundingBox();
      const digits = await page.locator("#speedNumber").boundingBox();
      // Leave space on both sides of the longest live reading.
      expect(digits.width).toBeLessThan(0.73 * ring.width);
      const cancel = await page.locator("#cancelBtn").boundingBox();
      expect(cancel.height).toBeGreaterThanOrEqual(44);
      await expect(page.locator("#cancelBtn")).toBeInViewport({ ratio: 1 });
    }
  });

  test("puts German result numbers before the loaded-latency advisory", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 320, height: 800 });
    await page.goto("/");
    await showSyntheticResult(page);

    const layout = await page.evaluate(() => {
      const bounds = (selector) =>
        document.querySelector(selector).getBoundingClientRect();
      const cards = [...document.querySelectorAll(".result-card")].map((card) =>
        card.getBoundingClientRect(),
      );
      return {
        scrollWidth: document.documentElement.scrollWidth,
        firstCardTop: cards[0].top,
        secondCardTop: cards[1].top,
        cardsBottom: Math.max(cards[0].bottom, cards[1].bottom),
        metricsTop: bounds(".results-extra").top,
        metricsBottom: bounds(".results-extra").bottom,
        advisoryTop: bounds("#resultsAdvisory").top,
        extraLabelTransform: getComputedStyle(
          document.querySelector(".extra-label"),
        ).textTransform,
      };
    });

    expect(layout.scrollWidth).toBeLessThanOrEqual(320);
    expect(Math.abs(layout.firstCardTop - layout.secondCardTop)).toBeLessThan(2);
    expect(layout.metricsTop).toBeGreaterThanOrEqual(layout.cardsBottom);
    expect(layout.advisoryTop).toBeGreaterThanOrEqual(layout.metricsBottom);
    expect(layout.extraLabelTransform).toBe("none");
    await expect(page.locator("#resultsAdvisory")).toHaveText(
      "Unter Last können Anrufe und Spiele ins Stocken geraten.",
    );
  });

  test("result focus keeps the readings and actions visible on a short phone", async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 568 });
    await page.goto("/");
    await showSyntheticResult(page);
    await expect(page.locator("#restartBtn")).toBeFocused();
    await expect(page.locator("#latencyChangeResult")).toHaveText("+72 ms");
    await expect(page.locator("#shareNotice")).toBeHidden();
    await expect(page.locator("#includeIPs")).not.toBeChecked();
    for (const id of ["#downloadResult", "#uploadResult", "#restartBtn", "#shareBtn"]) {
      await expect(page.locator(id)).toBeInViewport({ ratio: 1 });
    }
  });

  test("keeps the slider knobs and action arrows distinct on mobile", async ({ page }) => {
    await page.addInitScript(() => Object.defineProperty(navigator, "share", { value: async () => {} }));
    await page.setViewportSize({ width: 393, height: 694 });
    await page.goto("/");
    await showSyntheticResult(page);

    // Sample the 24-unit SVGs directly so antialiasing and device scale don't
    // change the checks for connected strokes and clear space.
    const icons = await page.evaluate(() => {
      const ink = (selector, x, y) =>
        [...document.querySelectorAll(selector + " > *")].some((shape) =>
          shape.isPointInStroke(new DOMPoint(x, y)),
        );
      const track = document.querySelector(".preferences-icon path");
      const knobs = document.querySelectorAll(".preferences-icon circle");
      return {
        knobs: Array.from(knobs, (knob) => {
          const { x, y, width, height } = knob.getBBox();
          return [x, x + width].every((edge) =>
            track.isPointInStroke(new DOMPoint(edge, y + height / 2)),
          );
        }),
        retryDiagonal: ink("#restartBtn svg", 5, 7),
        retryGap: !ink("#restartBtn svg", 5, 11),
        shareGap: [8, 16].every((x) => !ink("#shareBtn svg:first-child", x, 8.5)),
        shareStem: ink("#shareBtn svg:first-child", 12, 8.5),
      };
    });
    expect(icons).toEqual({
      knobs: [true, true],
      retryDiagonal: true,
      retryGap: true,
      shareGap: true,
      shareStem: true,
    });
  });

  test("anchors the dial and keeps actions in view in portrait and landscape", async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto("/");
    await expect(page.locator("#startBtn")).toBeEnabled();
    await expect(page.locator("#startBtn")).toHaveText("GO");
    await expect(page.locator(".start-dial circle")).toHaveCount(1);
    await page.evaluate(() => document.fonts.ready);
    for (const [width, height] of [[320, 568], [568, 320], [844, 390], [1280, 800]]) {
      await page.setViewportSize({ width, height });
      await page.evaluate(async () => {
        const ui = await import(new URL("ui.js", document.scripts[0].src));
        ui.showState("idle");
      });
      await expect(page.locator("#startBtn")).toBeFocused();
      const start = await page.locator("#startBtn").boundingBox();
      const label = await page.locator(".start-btn-text").boundingBox();
      const addresses = await page.locator(".public-ip").boundingBox();
      expect(label.y + label.height / 2).toBeCloseTo(start.y + start.height / 2, 0);
      await page.evaluate(async () => {
        const ui = await import(new URL("ui.js", document.scripts[0].src));
        ui.showState("testing");
        ui.updateTestType("test.phase.upload", "uploading", "↑");
        ui.setPhaseStepValue("download", "486,2 Mbps");
        ui.updateSpeed(86.4, "upload");
      });
      await expect(page.locator("#cancelBtn")).toBeFocused();
      await expect(page.locator("#cancelBtn")).toBeInViewport({ ratio: 1 });
      const ring = await page.locator(".instrument-ring").boundingBox();
      expect(Math.abs(start.x - ring.x)).toBeLessThan(1);
      expect(Math.abs(start.y - ring.y)).toBeLessThan(1);
      expect(start.width).toBeCloseTo(ring.width, 0);
      for (const id of ["#speedSparkline", "#phaseSteps"]) {
        const row = await page.locator(id).boundingBox();
        expect(row.x).toBeCloseTo(addresses.x, 0);
        expect(row.width).toBeCloseTo(addresses.width, 0);
      }

      await showSyntheticResult(page);
      await expect(page.locator("#restartBtn")).toBeFocused();
      await expect(page.locator("#includeIPs")).toBeHidden();
      for (const id of ["#restartBtn", "#shareBtn"]) {
        await expect(page.locator(id)).toBeInViewport({ ratio: 1 });
      }
      expect(await page.evaluate(() => scrollY)).toBe(0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    }
  });

  test("opt-in result graphs give matching speeds the same height", async ({ page }) => {
    await page.goto("/?traces=1");
    await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      ui.showState("testing");
      ui.updateTestType("test.phase.download", "downloading", "↓");
      ui.updateSpeed(40, "download");
      ui.updateSpeed(320, "download");
      ui.updateTestType("test.phase.upload", "uploading", "↑");
      ui.updateSpeed(40, "upload");
      ui.updateSpeed(48, "upload");
    });
    await showSyntheticResult(page);
    const lines = page.locator(".result-trace path:last-child");
    await expect(lines).toHaveCount(2);
    const [download, upload] = await lines.evaluateAll((paths) =>
      paths.map((path) => ({
        start: path.getPointAtLength(0).y,
        end: path.getPointAtLength(path.getTotalLength()).y,
      })),
    );
    expect(download.start).toBe(upload.start);
    expect(download.end).toBeLessThan(upload.end);

    await page.setViewportSize({ width: 320, height: 568 });
    await page.evaluate(() => { document.documentElement.style.fontSize = "150%"; });
    for (const card of await page.locator(".result-card:has(.result-trace)").all()) {
      const reading = await card.locator(".reading").boundingBox();
      const trace = await card.locator(".result-trace").boundingBox();
      expect(trace.width).toBeGreaterThan(0);
      expect(trace.x).toBeGreaterThanOrEqual(reading.x + reading.width);
    }
  });

  test("reserves 404 for missing shared results", async ({ page }) => {
    await page.route("**/api/v1/results/*", async (route) => {
      await route.fulfill({
        status: 500,
        contentType: "application/json",
        body: JSON.stringify({ error: "internal error" }),
      });
    });
    await page.goto("/results/ABCDEF12");
    await expect(page.locator("h1")).toHaveCount(1);
    await expect(page.locator("h1")).toHaveText("Testergebnis");
    await expect(page.locator("#errorCode")).toBeHidden();

    await page.unrouteAll({ behavior: "wait" });
    await page.goto("/results/00000000");
    await expect(page.locator("#errorCode")).toBeVisible();
    await expect(page.locator("#errorCode")).toHaveText("404");
  });

  test("Test again rechecks a stale offline state without losing the result", async ({ page }) => {
    await page.goto("/");
    await expect(page.locator("#startBtn")).toBeEnabled();
    await showSyntheticResult(page);
    await page.evaluate(async () => {
      const { renderNetworkState } = await import(new URL("network.js", document.scripts[0].src));
      renderNetworkState("offline");
    });
    await page.route("**/api/v1/ping", (route) => route.fulfill({ status: 503 }), { times: 1 });
    await page.locator("#restartBtn").click();
    await expect(page.locator("#errorToast")).toBeVisible();
    await expect(page.locator("#downloadResult")).toHaveText("320,0");
    await page.locator("#restartBtn").click();
    await expect(page.locator("#cancelBtn")).toBeFocused();
    await page.locator("#cancelBtn").click();
    await expect(page.locator("#startBtn")).toBeEnabled();
  });

  test("scopes live progress and glow properties off #testingState and clears on phase transitions", async ({
    page,
  }) => {
    await page.goto("/");
    const result = await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      const testingState = document.getElementById("testingState");
      const progressRing = document.getElementById("progressRing");
      const progressMeter = document.getElementById("progressMeter");
      const progressArt = testingState.querySelector(".theme-progress");
      const dlStep = document.getElementById("phaseStepDownload");
      const ulStep = document.getElementById("phaseStepUpload");

      ui.showState("testing");
      ui.setActivePhaseStep("download");
      ui.updateTestType("test.phase.download", "downloading", "↓");
      const pendingText = document.getElementById("speedNumber").textContent;
      ui.updateProgress(3);
      const meterAt3 = progressMeter.value;
      ui.updateProgress(62.5);
      ui.updateSpeed(250, "download");

      const duringDownload = {
        rootPhase: testingState.style.getPropertyValue("--phase-progress"),
        rootGlow: testingState.style.getPropertyValue("--instrument-glow-size"),
        rootOpacity: testingState.style.getPropertyValue("--instrument-opacity"),
        ringGlow: progressRing.style.getPropertyValue("--instrument-glow-size"),
        ringAnimation: getComputedStyle(progressRing).animationName,
        artPhase: progressArt.style.getPropertyValue("--phase-progress"),
        dlStepPhase: dlStep.style.getPropertyValue("--phase-progress"),
        pendingText,
        meterAt3,
        meterAt62: progressMeter.value,
      };

      ui.setActivePhaseStep("upload");
      ui.updateProgress(25);
      const duringUpload = {
        dlStepCleared: dlStep.style.getPropertyValue("--phase-progress"),
        ulStepPhase: ulStep.style.getPropertyValue("--phase-progress"),
        artPhase: progressArt.style.getPropertyValue("--phase-progress"),
        meterAt25: progressMeter.value,
      };

      ui.updateProgress(100);
      const meterAt100 = progressMeter.value;
      ui.resetProgress();
      const afterReset = {
        ringGlow: progressRing.style.getPropertyValue("--instrument-glow-size"),
        ulStepCleared: ulStep.style.getPropertyValue("--phase-progress"),
        artCleared: progressArt.style.getPropertyValue("--phase-progress"),
        meterAt100,
        meterAfterReset: progressMeter.value,
      };

      return { duringDownload, duringUpload, afterReset };
    });

    expect(result.duringDownload).toEqual({
      rootPhase: "",
      rootGlow: "",
      rootOpacity: "",
      ringGlow: "45px",
      ringAnimation: "none",
      artPhase: "0.625",
      dlStepPhase: "0.625",
      pendingText: "—",
      meterAt3: 10,
      meterAt62: 35,
    });
    expect(result.duringUpload).toEqual({
      dlStepCleared: "",
      ulStepPhase: "0.250",
      artPhase: "0.250",
      meterAt25: 65,
    });
    expect(result.afterReset).toEqual({
      ringGlow: "",
      ulStepCleared: "",
      artCleared: "",
      meterAt100: 100,
      meterAfterReset: 0,
    });
  });
});

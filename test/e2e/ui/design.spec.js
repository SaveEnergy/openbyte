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
    await expect(page.locator(".preferences-trigger")).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
    for (const [direction, color] of [["primary", "rgb(0, 121, 107)"], ["secondary", "rgb(81, 83, 181)"]]) {
      const card = page.locator(".result-" + direction);
      await expect(card.locator(".result-icon")).toHaveCSS("color", color);
      await expect(card.locator(".result-label")).toHaveCSS("color", "rgb(81, 94, 112)");
    }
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

  test("Classic keeps long live readings within their columns and Cancel in reach", async ({ page }) => {
    await page.goto("/");
    await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      ui.showState("testing");
      ui.setTestPhase("download");
      ui.updateSpeed(123450, "download");
      await document.fonts.ready;
    });
    for (const width of [320, 1280]) {
      await page.setViewportSize({ width, height: 720 });
      const card = await page.locator("#testingState .result-primary").boundingBox();
      const digits = await page.locator("#downloadResult").boundingBox();
      expect(digits.width).toBeLessThanOrEqual(card.width);
      await expect(page.locator(".result-primary .result-unit")).toHaveText("Gbps");
      const cancel = await page.locator("#cancelBtn").boundingBox();
      expect(cancel.height).toBeGreaterThanOrEqual(44);
      await expect(page.locator("#cancelBtn")).toBeInViewport({ ratio: 1 });
    }
  });

  test("speed units stay anchored across the kbps, Mbps and Gbps thresholds", async ({ page }) => {
    await page.goto("/");
    await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      ui.showState("testing");
      ui.setTestPhase("download");
      await document.fonts.ready;
    });
    await expect(page.locator(".live-trace")).toHaveCount(2);
    for (const [width, height, size] of [[375, 580, 100], [320, 568, 200], [390, 774, 135], [390, 774, 200], [740, 360, 135], [1080, 680, 100]]) {
      await page.setViewportSize({ width, height });
      const readings = await page.evaluate(async size => {
        document.documentElement.style.fontSize = size + "%";
        const ui = await import(new URL("ui.js", document.scripts[0].src));
        const number = document.getElementById("downloadResult");
        const unit = number.nextElementSibling;
        const rect = node => node.getBoundingClientRect();
        return [0.8, 1, 997.8, 999.97, 1010, 123450].map(speed => {
          ui.updateSpeed(speed, "download");
          const text = document.createRange();
          text.selectNodeContents(number);
          const digits = text.getBoundingClientRect();
          const { x, y } = rect(unit);
          return {
            unit: unit.textContent, x, y,
            fits: digits.right <= rect(number.closest(".result-card")).right + 1,
            separate: digits.right <= x || rect(number).bottom <= y,
            cancel: rect(document.getElementById("cancelBtn")).bottom + scrollY,
          };
        });
      }, size);
      expect(readings.map(r => r.unit)).toEqual(["kbps", "Mbps", "Mbps", "Mbps", "Gbps", "Gbps"]);
      for (const reading of readings) {
        expect(reading).toMatchObject({
          x: readings[0].x, y: readings[0].y, fits: true, separate: true, cancel: readings[0].cancel,
        });
        expect(reading.cancel).toBeLessThanOrEqual(height);
      }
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

  test("anchors both speeds through completion in portrait and landscape", async ({ page }) => {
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
      expect(label.y + label.height / 2).toBeCloseTo(start.y + start.height / 2, 0);
      await page.evaluate(async () => {
        const ui = await import(new URL("ui.js", document.scripts[0].src));
        ui.showState("testing");
        ui.setTestPhase("upload");
        ui.updateSpeed(320, "download");
        ui.updateSpeed(48, "upload");
      });
      await expect(page.locator("#cancelBtn")).toBeFocused();
      await expect(page.locator("#cancelBtn")).toBeInViewport({ ratio: 1 });
      const positions = () => page.locator(".results-main .result-value").evaluateAll(nodes =>
        nodes.map(n => [n.getBoundingClientRect().x, n.getBoundingClientRect().y]));
      const live = await positions();
      expect(live).toHaveLength(2);
      if (height <= 430) await expect(page.locator("#speedSparkline")).toBeHidden();
      await showSyntheticResult(page);
      expect(await positions()).toEqual(live);
      await expect(page.locator("#restartBtn")).toBeFocused();
      await expect(page.locator("#includeIPs")).toBeHidden();
      for (const id of ["#restartBtn", "#shareBtn"]) {
        await expect(page.locator(id)).toBeInViewport({ ratio: 1 });
      }
      expect(await page.evaluate(() => scrollY)).toBe(0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    }
  });

  test("large text keeps Cancel in reach and an active comparison anchored", async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto("/");
    await page.evaluate(async () => {
      document.documentElement.style.fontSize = "200%";
      localStorage.setItem("openbyte-history-enabled", "true");
      localStorage.setItem("openbyte-history", JSON.stringify([
        { ts: Date.now() - 60000, down: 300, up: 42, latency: 21 },
        { ts: Date.now() - 90000, down: 290, up: 38, latency: 20 },
      ]));
      await document.fonts.ready;
    });
    for (const [width, height] of [[320, 568], [568, 320], [740, 360]]) {
      await page.setViewportSize({ width, height });
      const result = await page.evaluate(async () => {
        const { state } = await import(new URL("state.js", document.scripts[0].src));
        const ui = await import(new URL("ui.js", document.scripts[0].src));
        Object.assign(state, { phase: "latency", isRunning: true, completedAt: null, compareAt: null });
        ui.resetProgress();
        ui.setTestPhase("ping");
        ui.showState("testing");
        const box = id => document.getElementById(id).getBoundingClientRect();
        const positions = () => ["downloadResult", "uploadResult"].map(id => box(id).y + scrollY);
        const clean = !document.querySelector("#testingState .comparison");
        document.getElementById("compareOlder").click();
        const bottoms = [box("cancelBtn").bottom + scrollY];
        for (const [phase, speed] of [["download", 320], ["upload", 48]]) {
          ui.setTestPhase(phase);
          ui.updateProgress(75);
          ui.updateSpeed(speed, phase);
          bottoms.push(box("cancelBtn").bottom + scrollY);
        }
        const before = positions();
        Object.assign(state, { phase: "results", isRunning: false, downloadResult: 320,
          uploadResult: 48, latencyResult: 10, jitterResult: 1.5 });
        ui.showResults();
        return { before, after: positions(), clean, bottom: Math.max(...bottoms) };
      });
      expect(result.clean).toBe(true);
      expect(result.bottom).toBeLessThanOrEqual(height);
      expect(result.after).toEqual(result.before);
      await expect(page.locator(".result-primary .comparison")).toHaveText("+30,0 Mbps");
    }
  });

  test("traces=0 keeps a single live graph and omits completed graphs", async ({ page }) => {
    await page.goto("/?traces=0");
    await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      ui.showState("testing");
      for (const phase of ["download", "upload"]) {
        ui.setTestPhase(phase);
        ui.updateSpeed(40, phase);
        ui.updateSpeed(80, phase);
        ui.updateProgress(100);
      }
    });
    await expect(page.locator("#speedSparkline")).toBeVisible();
    await expect(page.locator(".live-trace")).toHaveCount(0);
    await showSyntheticResult(page);
    await expect(page.locator(".result-trace")).toHaveCount(0);
  });

  test("default graphs share a speed scale through the handoff and completion", async ({ page }) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto("/");
    await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      ui.showState("testing");
      ui.setTestPhase("download");
      ui.updateSpeed(40, "download");
      ui.updateSpeed(320, "download");
      ui.updateProgress(100);
      ui.setTestPhase("upload");
      ui.updateSpeed(40, "upload");
      ui.updateSpeed(48, "upload");
      ui.updateProgress(50);
    });
    await expect(page.locator("#speedSparkline")).toBeHidden();
    await expect(page.locator('.live-trace[aria-hidden="true"]')).toHaveCount(2);
    const live = page.locator(".live-trace path:last-child");
    const geometry = () => live.evaluateAll(lines => lines.map(line => {
      const first = line.getPointAtLength(0);
      const last = line.getPointAtLength(line.getTotalLength());
      return { from: first.y, to: last.y, x: last.x };
    }));
    const [down, up] = await geometry();
    expect(down.from).toBe(up.from);
    expect(down.to).toBeLessThan(up.to);
    expect(up.x).toBeCloseTo(down.x / 2);
    await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      ui.updateSpeed(640, "upload");
      ui.updateProgress(100);
    });
    const [rescaled, faster] = await geometry();
    expect(rescaled.from).toBe(faster.from);
    expect(rescaled.to).toBeGreaterThan(down.to);
    expect(faster.to).toBeLessThan(rescaled.to);
    await page.setViewportSize({ width: 375, height: 400 });
    await expect(page.locator(".live-trace").first()).toBeHidden();
    await expect(page.locator("#cancelBtn")).toBeInViewport({ ratio: 1 });
    await page.setViewportSize({ width: 568, height: 320 });
    await expect(page.locator(".live-trace").first()).toBeVisible();
    await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      ui.updateSpeed(48, "upload");
      ui.updateProgress(100);
    });
    const uploadY = () => page.locator("#uploadResult").evaluate(el => el.getBoundingClientRect().y + scrollY);
    const before = await uploadY();
    await showSyntheticResult(page);
    expect(await uploadY()).toBeCloseTo(before, 0);
    await expect(live).toHaveCount(0);
    const lines = page.locator(".result-trace path:last-child");
    await expect(lines).toHaveCount(2);
    await expect(page.getByRole("img", { name: /Download-Verlauf.*40,0 Mbps.*320,0 Mbps/ })).toBeVisible();
    await expect(page.getByRole("img", { name: /Upload-Verlauf.*40,0 Mbps.*640,0 Mbps/ })).toBeVisible();
    const [download, upload] = await lines.evaluateAll((paths) =>
      paths.map((path) => ({
        start: path.getPointAtLength(0).y,
        end: path.getPointAtLength(path.getTotalLength()).y,
      })),
    );
    expect(download.start).toBe(upload.start);
    expect(download.end).toBeLessThan(upload.end);

    await page.setViewportSize({ width: 390, height: 774 });
    const digitSize = size => page.locator("#downloadResult").evaluate((el, scale) => {
      document.documentElement.style.fontSize = scale + "%";
      return parseFloat(getComputedStyle(el).fontSize);
    }, size);
    const normal = await digitSize(100);
    expect(await digitSize(135)).toBeGreaterThanOrEqual(normal);
    expect(await digitSize(200)).toBeGreaterThanOrEqual(normal);

    await page.setViewportSize({ width: 320, height: 568 });
    await page.evaluate(() => { document.documentElement.style.fontSize = "150%"; });
    for (const card of await page.locator(".result-card:has(.result-trace)").all()) {
      const reading = await card.locator(".reading").boundingBox();
      const trace = await card.locator(".result-trace").boundingBox();
      expect(trace.width).toBeGreaterThan(0);
      expect(trace.x).toBeGreaterThanOrEqual(reading.x + reading.width);
    }
    await page.evaluate(() => { document.documentElement.style.fontSize = "200%"; });
    for (const card of await page.locator(".result-card:has(.result-trace)").all()) {
      const reading = await card.locator(".reading").boundingBox();
      const trace = await card.locator(".result-trace").boundingBox();
      expect(trace.y + trace.height).toBeLessThanOrEqual(reading.y);
      expect(reading.width).toBeCloseTo((await card.boundingBox()).width, 0);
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

  test("progress fits between phase and percent or moves below them without covering Cancel", async ({ page }) => {
    await page.goto("/");
    await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      ui.showState("testing");
      ui.setTestPhase("download");
      ui.updateProgress(60);
      await document.fonts.ready;
    });
    for (const [width, height, size, inline] of [
      [390, 774, 100, true], [320, 568, 100, false],
      [802, 390, 200, true], [568, 320, 200, false],
    ]) {
      await page.setViewportSize({ width, height });
      await page.evaluate(size => { document.documentElement.style.fontSize = size + "%"; }, size);
      const [phase, meter, percent, cancel] = await page.evaluate(() =>
        ["testType", "progressMeter", "progressPercent", "cancelBtn"].map(id =>
          document.getElementById(id).getBoundingClientRect().toJSON()),
      );
      expect(meter.width).toBeGreaterThan(0);
      if (inline) {
        expect(phase.right).toBeLessThan(meter.left);
        expect(meter.right).toBeLessThan(percent.left);
        expect(meter.top).toBeGreaterThanOrEqual(phase.top);
        expect(meter.bottom).toBeLessThanOrEqual(phase.bottom);
      } else {
        expect(meter.top).toBeGreaterThan(Math.max(phase.bottom, percent.bottom));
      }
      expect(meter.bottom <= cancel.top || meter.right <= cancel.left).toBe(true);
      await expect(page.locator("#cancelBtn")).toBeInViewport({ ratio: 1 });
    }
  });

  test("one progress line spans every phase and reset clears both readings", async ({ page }) => {
    await page.goto("/");
    const values = await page.evaluate(async () => {
      const ui = await import(new URL("ui.js", document.scripts[0].src));
      const read = id => document.getElementById(id).textContent;
      const snapshot = () => [document.getElementById("progressMeter").value,
        read("progressPercent"), read("downloadResult"), read("uploadResult")];
      ui.showState("testing");
      ui.resetProgress();
      ui.setTestPhase("ping");
      ui.updateProgress(50);
      const ping = snapshot();
      ui.setTestPhase("download");
      ui.updateProgress(60);
      ui.updateSpeed(250, "download");
      const down = snapshot();
      ui.setTestPhase("upload");
      const up = snapshot();
      ui.updateProgress(99);
      ui.updateSpeed(100, "upload");
      const finishing = snapshot();
      ui.updateProgress(100);
      const complete = snapshot();
      ui.resetProgress();
      return [ping, down, up, finishing, complete, snapshot()];
    });
    expect(values).toEqual([
      [5, "5\u00a0%", "—", "—"], [37, "37\u00a0%", "250,0", "—"],
      [55, "55\u00a0%", "250,0", "—"], [99.55, "99\u00a0%", "250,0", "100,0"],
      [100, "100\u00a0%", "250,0", "100,0"], [0, "0\u00a0%", "—", "—"],
    ]);
  });
});

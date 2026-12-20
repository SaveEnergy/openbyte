#!/usr/bin/env node
import { chromium } from "@playwright/test";
import { comparisonOrder, summarize, validateSample } from "./ui_samples.mjs";

const mode = process.argv[2] || process.env.MODE || "ui";
const runs = positiveInt(process.env.RUNS, 5);
const baseURL = process.env.URL || "http://localhost:8080/";
const maxStreams = positiveInt(process.env.MAX_STREAMS, 8);
const rampDuration = positiveInt(process.env.RAMP_DURATION, 1);
const measureDuration = positiveInt(process.env.MEASURE_DURATION, 3);
const directionDuration = positiveInt(process.env.DURATION, 3);
const ignoreHTTPSErrors = process.env.IGNORE_HTTPS_ERRORS === "1";

function positiveInt(raw, fallback) {
  const value = Number.parseInt(raw || "", 10);
  return Number.isFinite(value) && value > 0 ? value : fallback;
}

function parseList(raw, fallback) {
  return (raw || fallback)
    .split(",")
    .map((part) => positiveInt(part.trim(), 0))
    .filter((value) => value > 0);
}

function uiURL(target) {
  const url = new URL(target);
  url.searchParams.set("maxStreams", String(maxStreams));
  url.searchParams.set("rampDuration", String(rampDuration));
  url.searchParams.set("measureDuration", String(measureDuration));
  return url.toString();
}

const uiTimeout = 150_000;

async function transferProtocol(page, direction) {
  const response = await page.waitForResponse(
    (res) => res.ok() && new URL(res.url()).pathname === `/api/v1/${direction}`,
    { timeout: uiTimeout },
  );
  const version = await response.httpVersion();
  return version === "HTTP/2.0" ? "h2" : version.toLowerCase();
}

async function completeTest(page) {
  const results = page.locator("#resultsState");
  const error = page.locator("#errorToast");
  await page.locator("#startBtn").click();
  await results.or(error).filter({ visible: true }).first().waitFor({ timeout: uiTimeout });
  if (!(await results.isVisible())) throw new Error(await error.innerText());
}

async function runUI(page, expectedProtocol) {
  // Check real worker responses, since a proxy can route ping separately.
  const [protocol, uploadProtocol] = await Promise.all([
    transferProtocol(page, "download"),
    transferProtocol(page, "upload"),
    completeTest(page),
  ]);
  if (protocol !== uploadProtocol) {
    throw new Error(`Mixed protocols: download ${protocol}, upload ${uploadProtocol}`);
  }

  // Read the same numeric values as Share. Display text is localized and rounded.
  const sample = await page.evaluate(async () => {
    const { state } = await import(new URL("state.js", document.scripts[0].src));
    const display = (selector) => document.querySelector(selector).textContent.trim();
    return {
      downloadMbps: state.downloadResult,
      uploadMbps: state.uploadResult,
      raw: {
        download: display("#downloadResult") + " " + display(".result-primary .result-unit"),
        upload: display("#uploadResult") + " " + display(".result-secondary .result-unit"),
      },
    };
  });
  return validateSample({ protocol, ...sample }, expectedProtocol);
}

// Sum process CPU seconds across the same browser processes at both ends.
// One fully occupied core is 100%, including software compositing.
async function cpuSnapshot(session) {
  const { processInfo } = await session.send("SystemInfo.getProcessInfo");
  return { time: performance.now(), cpu: new Map(processInfo.map((p) => [p.id, p.cpuTime])) };
}

function cpuPercent(start, end) {
  let seconds = 0;
  for (const [id, time] of end.cpu) {
    if (start.cpu.has(id)) seconds += time - start.cpu.get(id);
  }
  return (100_000 * seconds) / (end.time - start.time);
}

async function measureBrowserCPU(page, session) {
  await page.locator("#startBtn:enabled").waitFor();
  // Let the entry animation finish before sampling the steady idle scene.
  await page.waitForTimeout(600);
  const idle = await cpuSnapshot(session);
  await page.waitForTimeout(1800);
  const active = await cpuSnapshot(session);
  const result = await runUI(page);
  const done = await cpuSnapshot(session);
  return {
    ...result,
    idleCpuPct: cpuPercent(idle, active),
    testCpuPct: cpuPercent(active, done),
  };
}

// A fresh context isolates each cold/warm pair. Count the navigation and
// same-origin resources up to GO readiness or a rendered shared result.
async function compareVisits(browser) {
  const latency = positiveInt(process.env.LATENCY_MS, 45);
  const downloadKbps = positiveInt(process.env.DOWNLOAD_KBPS, 16000);
  const shared = new URL(baseURL).pathname.startsWith("/results/");
  for (let run = 1; run <= runs; run++) {
    const ctx = await browser.newContext({ ignoreHTTPSErrors });
    try {
      const page = await ctx.newPage();
      // Artwork can finish after the page is usable. Capture the change
      // in the document so navigation and Playwright polling add no delay.
      await page.addInitScript((shared) => {
        const selector = shared ? "#resultView:not(.hidden) #downloadResult" : "#startBtn:enabled";
        const observer = new MutationObserver(() => {
          const element = document.querySelector(selector);
          if (element && (!shared || element.textContent !== "-")) {
            performance.mark("page-ready");
            observer.disconnect();
          }
        });
        observer.observe(document, { subtree: true, attributeFilter: [shared ? "class" : "disabled"] });
      }, shared);
      const session = await ctx.newCDPSession(page);
      await session.send("Network.enable");
      await session.send("Network.emulateNetworkConditions", {
        offline: false, latency, downloadThroughput: downloadKbps * 125, uploadThroughput: 1_000_000,
      });
      for (const visit of ["cold", "warm"]) {
        const url = new URL(baseURL);
        if (visit === "warm") url.searchParams.set("second", "1");
        await page.goto(url.href);
        await page.waitForFunction(() =>
          performance.getEntriesByName("page-ready").length > 0 &&
          performance.getEntriesByName("first-contentful-paint").length > 0,
        );
        const metrics = await page.evaluate((shared) => {
          const [nav] = performance.getEntriesByType("navigation");
          const readyMs = performance.getEntriesByName("page-ready")[0].startTime;
          const resources = performance.getEntriesByType("resource")
            .filter((entry) => new URL(entry.name).origin === location.origin);
          const early = resources.filter((entry) => entry.responseEnd <= readyMs);
          const bytes = (entries) =>
            entries.reduce((sum, entry) => sum + entry.transferSize, nav.transferSize);
          return {
            readyMs,
            ...(shared && {
              resultRequests: resources.filter((entry) =>
                new URL(entry.name).pathname.startsWith("/api/v1/results/"),
              ).length,
            }),
            fcpMs: performance.getEntriesByName("first-contentful-paint")[0].startTime,
            loadMs: nav.loadEventEnd,
            transferBytes: bytes(early),
            cached: early.filter((entry) => entry.transferSize === 0).length,
            totalBytes: bytes(resources),
            networkResources: resources.filter((entry) => entry.transferSize > 0).length,
          };
        }, shared);
        console.log(JSON.stringify({ mode, run, visit, latency, downloadKbps, ...metrics }));
      }
    } finally {
      await ctx.close();
    }
  }
}

// Run the production upload module in the throttled page target. Chromium
// applies this CDP bandwidth limit to the page, not a separate worker target.
async function measureUploadStart(page) {
  const uploadKbps = process.env.UPLOAD_KBPS === "0" ? 0 : positiveInt(process.env.UPLOAD_KBPS, 1000);
  const latency = uploadKbps ? positiveInt(process.env.LATENCY_MS, 20) : 0;
  const url = new URL(baseURL);
  url.searchParams.set("maxStreams", positiveInt(process.env.MAX_STREAMS, 1));
  await page.goto(url.href);
  if (uploadKbps) {
    const session = await page.context().newCDPSession(page);
    await session.send("Network.enable");
    await session.send("Network.emulateNetworkConditions", {
      offline: false, latency, downloadThroughput: 2_000_000, uploadThroughput: uploadKbps * 125,
    });
  }
  for (let run = 1; run <= runs; run++) {
    const sample = await page.evaluate(async (idleLatencyMs) => {
      const base = document.scripts[0].src;
      const { runUploadTest } = await import(new URL("speedtest-http-upload.js", base));
      const { resolveAdaptiveConfig } = await import(new URL("speedtest-adaptive.js", base));
      const config = {
        ...resolveAdaptiveConfig(), idleLatencyMs,
        nextHopProtocol: performance.getEntriesByType("navigation")[0].nextHopProtocol,
      };
      // Count completed POSTs without intercepting fetch on the timed path.
      // A fast ramp can fill Chromium's default resource buffer in one second.
      performance.clearResourceTimings();
      performance.setResourceTimingBufferSize(20000);
      let firstProgressMs, firstBytes, rampMs, streams;
      const start = performance.now();
      const uploadMbps = await runUploadTest((bytes) => {
        if (firstProgressMs == null && bytes > 0) {
          firstProgressMs = performance.now() - start;
          firstBytes = bytes;
        }
      }, new AbortController().signal, {
        config,
        onMeasureStart: (selected) => {
          rampMs = performance.now() - start;
          streams = selected;
        },
      });
      if (!firstBytes || !Number.isFinite(uploadMbps) || uploadMbps <= 0) {
        throw new Error("No usable upload measurement");
      }
      const totalMs = performance.now() - start;
      const posts = performance.getEntriesByName(location.origin + "/api/v1/upload", "resource");
      const rampPosts = posts.filter((entry) => entry.startTime < start + rampMs).length;
      return { firstProgressMs, firstBytes, rampMs, streams, totalMs, uploadMbps, rampPosts, totalPosts: posts.length };
    }, latency);
    console.log(JSON.stringify({ mode, run, uploadKbps, latency, ...sample }));
  }
}

async function runUploadBlobProbe(page, blobMB, streams) {
  return page.evaluate(
    async ({ blobMB, streams, duration }) => {
      const size = blobMB * 1024 * 1024;
      const { createUploadPayloadBuilder } = await import(new URL("speedtest-http-upload.js", document.scripts[0].src));
      const build = createUploadPayloadBuilder();
      // Start from the source a fast link builds during its first ramp.
      build(1024 * 1024);
      const prepareStart = performance.now();
      const blob = build(size);
      const prepareMs = performance.now() - prepareStart;
      const endAt = performance.now() + duration * 1000;
      let total = 0;
      const worker = async () => {
        while (performance.now() < endAt) {
          const res = await fetch("/api/v1/upload", {
            method: "POST",
            body: blob,
            headers: { "Content-Type": "application/octet-stream" },
          });
          await res.text();
          if (!res.ok) throw new Error(`upload status ${res.status}`);
          total += size;
        }
      };
      const started = performance.now();
      await Promise.all(Array.from({ length: streams }, () => worker()));
      const seconds = (performance.now() - started) / 1000;
      return { blobMB, streams, prepareMs, gbps: (total * 8) / seconds / 1e9 };
    },
    { blobMB, streams, duration: directionDuration },
  );
}

async function runStreamingUploadProbe(page, streams) {
  return page.evaluate(
    async ({ streams, duration }) => {
      const supportsRequestStreams = (() => {
        try {
          new Request("/", {
            method: "POST",
            body: new ReadableStream(),
            duplex: "half",
          });
          return true;
        } catch {
          return false;
        }
      })();
      if (!supportsRequestStreams) return { supported: false, reason: "unsupported" };

      const chunk = new Uint8Array(65536);
      crypto.getRandomValues(chunk);
      let total = 0;
      const worker = async () => {
        const started = performance.now();
        const body = new ReadableStream({
          pull(controller) {
            if (performance.now() - started >= duration * 1000) {
              controller.close();
              return;
            }
            controller.enqueue(chunk);
            total += chunk.byteLength;
          },
        });
        const res = await fetch("/api/v1/upload", {
          method: "POST",
          body,
          duplex: "half",
          headers: { "Content-Type": "application/octet-stream" },
        });
        await res.text();
        if (!res.ok) throw new Error(`upload status ${res.status}`);
      };
      const started = performance.now();
      try {
        await Promise.all(Array.from({ length: streams }, () => worker()));
      } catch (err) {
        return {
          supported: true,
          ok: false,
          reason: String(err?.message || err),
        };
      }
      const seconds = (performance.now() - started) / 1000;
      return {
        supported: true,
        ok: true,
        streams,
        gbps: (total * 8) / seconds / 1e9,
      };
    },
    { streams, duration: directionDuration },
  );
}

async function runDownloadShardProbe(context, shards) {
  const pages = await Promise.all(
    Array.from({ length: shards }, async () => {
      const page = await context.newPage();
      await page.goto(baseURL);
      return page;
    }),
  );
  try {
    const results = await Promise.all(
      pages.map((page) =>
        page.evaluate(async (duration) => {
          const res = await fetch(
            `/api/v1/download?duration=${duration}&chunk=1048576`,
          );
          const reader = res.body.getReader({ mode: "byob" });
          let buffer = new ArrayBuffer(1024 * 1024);
          let total = 0;
          const started = performance.now();
          while (true) {
            const { done, value } = await reader.read(new Uint8Array(buffer));
            if (done) break;
            buffer = value.buffer;
            total += value.byteLength;
          }
          const seconds = (performance.now() - started) / 1000;
          return (total * 8) / seconds / 1e9;
        }, directionDuration),
      ),
    );
    return { shards, gbps: results.reduce((sum, value) => sum + value, 0), parts: results };
  } finally {
    await Promise.all(pages.map((page) => page.close()));
  }
}

async function runUploadShardProbe(context, shards) {
  const pages = await Promise.all(
    Array.from({ length: shards }, async () => {
      const page = await context.newPage();
      await page.goto(baseURL);
      return page;
    }),
  );
  try {
    const results = await Promise.all(
      pages.map((page) => runUploadBlobProbe(page, 8, 1)),
    );
    return {
      shards,
      gbps: results.reduce((sum, result) => sum + result.gbps, 0),
      parts: results.map((result) => result.gbps),
    };
  } finally {
    await Promise.all(pages.map((page) => page.close()));
  }
}

async function compareTLS(context) {
  const targets = { "http/1.1": process.env.H1_URL, h2: process.env.H2_URL };
  for (const target of Object.values(targets)) {
    if (!target || new URL(target).protocol !== "https:") {
      throw new Error("Set both H1_URL and H2_URL to HTTPS endpoints");
    }
  }
  const page = await context.newPage();
  const samples = { "http/1.1": [], h2: [] };
  for (const { run, protocol } of comparisonOrder(runs)) {
    await page.goto(uiURL(targets[protocol]));
    const sample = await runUI(page, protocol);
    samples[protocol].push(sample);
    console.log(JSON.stringify({ mode, run, ...sample }));
  }
  for (const metric of ["downloadMbps", "uploadMbps"]) {
    const h1 = summarize(samples["http/1.1"], metric);
    const h2 = summarize(samples.h2, metric);
    const changePct = 100 * (h2.median / h1.median - 1);
    console.log(JSON.stringify({ summary: { metric, h1, h2, changePct } }));
  }
}

const browser = await chromium.launch();
const context = await browser.newContext({ ignoreHTTPSErrors });
try {
  if (mode === "compare-tls") {
    console.log(JSON.stringify({
      mode, chromium: browser.version(), runs, maxStreams, rampDuration, measureDuration,
    }));
    await compareTLS(context);
  } else if (mode === "page-load") {
    await compareVisits(browser);
  } else if (mode === "upload-start") {
    await measureUploadStart(await context.newPage());
  } else if (mode === "ui" || mode === "ui-cpu") {
    const page = await context.newPage();
    const session = mode === "ui-cpu" ? await browser.newBrowserCDPSession() : null;
    const rows = [];
    for (let i = 0; i < runs; i++) {
      await page.goto(uiURL(baseURL));
      const result = session ? await measureBrowserCPU(page, session) : await runUI(page);
      const row = { mode, run: i + 1, ...result };
      rows.push(row);
      console.log(JSON.stringify(row));
    }
    const metrics = [["download_mbps", "downloadMbps"], ["upload_mbps", "uploadMbps"]];
    if (session) {
      metrics.push(["idle_cpu_pct", "idleCpuPct"], ["test_cpu_pct", "testCpuPct"]);
      await session.detach();
    }
    for (const [label, metric] of metrics) {
      console.log(JSON.stringify({ summary: { label, ...summarize(rows, metric) } }));
    }
    await page.close();
  } else if (mode === "upload-blobs") {
    const page = await context.newPage();
    await page.goto(baseURL);
    const sizes = parseList(process.env.BLOB_MB, "8,32,64");
    for (const blobMB of sizes) {
      const result = await runUploadBlobProbe(page, blobMB, maxStreams);
      console.log(JSON.stringify({ mode, ...result }));
    }
    await page.close();
  } else if (mode === "upload-stream") {
    const page = await context.newPage();
    await page.goto(baseURL);
    console.log(JSON.stringify({ mode, ...(await runStreamingUploadProbe(page, maxStreams)) }));
    await page.close();
  } else if (mode === "download-shards") {
    const shardsList = parseList(process.env.SHARDS, "1,2,4");
    for (const shards of shardsList) {
      console.log(JSON.stringify({ mode, ...(await runDownloadShardProbe(context, shards)) }));
    }
  } else if (mode === "upload-shards") {
    const shardsList = parseList(process.env.SHARDS, "1,2,4");
    for (const shards of shardsList) {
      console.log(JSON.stringify({ mode, ...(await runUploadShardProbe(context, shards)) }));
    }
  } else {
    throw new Error(`unknown mode: ${mode}`);
  }
} finally {
  await context.close();
  await browser.close();
}

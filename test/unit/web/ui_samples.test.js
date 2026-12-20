import { expect, test } from "bun:test";
import {
  comparisonOrder,
  summarize,
  validateSample,
} from "../../../scripts/perf/ui_samples.mjs";

test("each pair contains both protocols and reverses the previous order", () => {
  expect([...comparisonOrder(2)]).toEqual([
    { run: 1, protocol: "http/1.1" },
    { run: 1, protocol: "h2" },
    { run: 2, protocol: "h2" },
    { run: 2, protocol: "http/1.1" },
  ]);
});

test("benchmark medians use full precision and both middle samples", () => {
  const rows = [1010.01, 4, 17.45, 600.25].map((downloadMbps) => ({ downloadMbps }));
  expect(summarize(rows.slice(0, 3), "downloadMbps").median).toBe(17.45);
  expect(summarize(rows, "downloadMbps")).toEqual({
    runs: 4, median: 308.85, min: 4, max: 1010.01,
  });
  expect(() => summarize([], "downloadMbps")).toThrow("No measurements");
});

test("a fallback protocol or invalid transfer must not enter a comparison", () => {
  const sample = { protocol: "http/1.1", downloadMbps: 100, uploadMbps: 200 };
  expect(validateSample(sample, "http/1.1")).toEqual(sample);
  expect(() => validateSample(sample, "h2")).toThrow("Expected h2");
  for (const uploadMbps of [0, -1, NaN, Infinity, undefined]) {
    expect(() => validateSample({ ...sample, uploadMbps })).toThrow("uploadMbps");
  }
});

import { expect, test } from "bun:test";

if (typeof globalThis.document === "undefined") {
  globalThis.document = {
    documentElement: { lang: "en" },
    readyState: "complete",
    querySelector: () => null,
    querySelectorAll: () => [],
  };
}
const { buildSmoothPath, sampleValue } = await import(
  "../../../web/presentation.js"
);

function evalCubic(p0, c1, c2, p1, t) {
  const u = 1 - t;
  return (
    u * u * u * p0 +
    3 * u * u * t * c1 +
    3 * u * t * t * c2 +
    t * t * t * p1
  );
}

function parseCubics(d) {
  const tokens = d.match(/[MLC]|-?\d+(?:\.\d+)?/g) ?? [];
  const segments = [];
  let i = 0;
  let x = 0;
  let y = 0;
  while (i < tokens.length) {
    const cmd = tokens[i++];
    if (cmd === "M") {
      x = Number(tokens[i++]);
      y = Number(tokens[i++]);
    } else if (cmd === "L") {
      const nx = Number(tokens[i++]);
      const ny = Number(tokens[i++]);
      segments.push({ cmd, p0: [x, y], p1: [nx, ny] });
      x = nx;
      y = ny;
    } else if (cmd === "C") {
      const c1x = Number(tokens[i++]);
      const c1y = Number(tokens[i++]);
      const c2x = Number(tokens[i++]);
      const c2y = Number(tokens[i++]);
      const nx = Number(tokens[i++]);
      const ny = Number(tokens[i++]);
      segments.push({
        cmd,
        p0: [x, y],
        c1: [c1x, c1y],
        c2: [c2x, c2y],
        p1: [nx, ny],
      });
      x = nx;
      y = ny;
    }
  }
  return segments;
}

test("sampleValue handles bare numbers and progress-anchored objects", () => {
  expect(sampleValue(42.5)).toBe(42.5);
  expect(sampleValue({ value: 180.2, p: 35 })).toBe(180.2);
});

test("buildSmoothPath handles empty, single, and two-point series", () => {
  expect(buildSmoothPath([])).toBe("");
  expect(buildSmoothPath([{ x: 10, y: 20 }])).toBe("M10.00 20.00");
  expect(buildSmoothPath([{ x: 0, y: 50 }, { x: 240, y: 10 }])).toBe(
    "M0.00 50.00L240.00 10.00",
  );
});

test("buildSmoothPath emits monotone C1 cubic segments without overshoot", () => {
  // Sharp ramp, flat plateau, spike, and steep drop — classic overshoot stress case.
  const points = [
    { x: 0, y: 54 },
    { x: 30, y: 54 },
    { x: 60, y: 6 },
    { x: 95, y: 6 },
    { x: 140, y: 6 },
    { x: 180, y: 48 },
    { x: 210, y: 12 },
    { x: 240, y: 54 },
  ];
  const d = buildSmoothPath(points);
  const segments = parseCubics(d);
  expect(segments.length).toBe(points.length - 1);
  expect(segments.every((s) => s.cmd === "C")).toBe(true);

  const minY = Math.min(...points.map((p) => p.y));
  const maxY = Math.max(...points.map((p) => p.y));

  for (const seg of segments) {
    const segMin = Math.min(seg.p0[1], seg.p1[1]);
    const segMax = Math.max(seg.p0[1], seg.p1[1]);
    let prevX = seg.p0[0];
    for (let step = 1; step <= 20; step++) {
      const t = step / 20;
      const sx = evalCubic(seg.p0[0], seg.c1[0], seg.c2[0], seg.p1[0], t);
      const sy = evalCubic(seg.p0[1], seg.c1[1], seg.c2[1], seg.p1[1], t);
      expect(sx).toBeGreaterThanOrEqual(prevX - 1e-6);
      prevX = sx;
      expect(sy).toBeGreaterThanOrEqual(Math.max(minY, segMin) - 0.05);
      expect(sy).toBeLessThanOrEqual(Math.min(maxY, segMax) + 0.05);
    }
  }
});

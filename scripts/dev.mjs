// Run the real HTTP server directly, without a proxy on the transfer path.
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdirSync } from "node:fs";
import { watch } from "chokidar";

const env = {
  ...process.env,
  PORT: process.env.PORT || "8081",
  BIND_ADDRESS: process.env.BIND_ADDRESS || "127.0.0.1",
  DATA_DIR: process.env.DEV_DATA_DIR || "./data-dev",
  WEB_ROOT: "./web",
};
const binary = "./bin/openbyte-dev";
const watcher = watch(["cmd", "internal", "web", "go.mod", "go.sum"], {
  ignoreInitial: true,
  followSymlinks: false,
  atomic: true,
});
let server;
let build;
let timer;
let rebuilding = false;
let pending = false;

function shutdown() {
  clearTimeout(timer);
  void watcher.close();
  build?.kill();
  server?.kill();
}

async function rebuild() {
  if (watcher.closed) return;
  if (rebuilding) {
    pending = true;
    return;
  }
  rebuilding = true;
  try {
    const start = performance.now();
    build = spawn("go", ["build", "-o", binary, "./cmd/openbyte"], {
      stdio: "inherit",
    });
    const [code] = await once(build, "exit");
    build = undefined;
    if (watcher.closed || pending) return;
    if (code !== 0) {
      console.error("Build failed. Watching for the next save.");
      return;
    }
    // Only interrupt the previous server once a new binary is ready.
    if (server) {
      const previous = server;
      server = undefined;
      previous.kill();
      await once(previous, "exit");
    }
    if (watcher.closed) return;
    const child = spawn(binary, { env, stdio: "inherit" });
    server = child;
    child.on("exit", (status) => {
      if (server !== child || watcher.closed) return;
      process.exitCode = status ?? 1;
      shutdown();
    });
    const elapsed = Math.round(performance.now() - start);
    console.log(`Build and restart took ${elapsed} ms. Refresh for web edits.`);
  } finally {
    rebuilding = false;
    if (pending && !watcher.closed) {
      pending = false;
      schedule();
    }
  }
}

function schedule() {
  clearTimeout(timer);
  timer = setTimeout(rebuild, 100);
}

mkdirSync("bin", { recursive: true });
process.on("SIGINT", shutdown);
process.on("SIGTERM", shutdown);
process.on("exit", shutdown);
watcher.on("all", (event, name) => {
  const goSource = name.endsWith(".go") && !name.endsWith("_test.go");
  // WEB_ROOT handles content edits. Rebuild the embed allowlist on path changes.
  const webPath = name.startsWith("web/") && (event === "add" || event === "unlink");
  const embeddedTheme = name.startsWith("web/admin/") ||
    (name.startsWith("web/themes/") && name.endsWith(".css"));
  if (goSource || webPath || embeddedTheme || name === "go.mod" || name === "go.sum") schedule();
});
watcher.once("ready", rebuild);

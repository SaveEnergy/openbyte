# Performance harnesses

Run the curated microbenchmarks:

```bash
make perf-bench
BENCH_COUNT=5 BENCH_TIME=2s make perf-bench
```

The package list is [`bench_packages.txt`](bench_packages.txt). Compare saved
outputs with `benchstat` manually when an experiment has an explicit baseline.

To compare upload buffers with and without the network stack, run

```bash
go test ./cmd/openbyte ./internal/api -run '^$' -bench 'LoopbackUpload|UploadHandler' -cpu=1,4 -benchmem -count=5
```

## End-to-end browser measurements

Run `make setup` first. For a direct TLS comparison, leave loopback ports
8445 (HTTP/1.1) and 8444 (HTTP/2) free. The local harness uses Bash and curl,
builds the server once, and starts both instances with temporary databases
and ephemeral certificates. Both instances use Go's defaults for transfer
limits. The script stops them and removes their data on exit.

```bash
# Short smoke test
RUNS=1 MAX_STREAMS=1 MEASURE_DURATION=1 make perf-compare

# Five pairs by default. Keep the JSON Lines for analysis.
mkdir -p tmp
make perf-compare > tmp/tls.jsonl
```

For comparisons over a real link, run the browser on a separate machine
and supply two HTTPS endpoints with the desired protocol policies.

```bash
H1_URL=https://h1.example.org/ H2_URL=https://h2.example.org/ \
  RUNS=6 scripts/perf/browser_throughput.mjs compare-tls
```

Each round runs both endpoints serially, alternating the starting protocol.
The harness checks the first successful download and upload responses against
the expected protocol. It reads unrounded Mbps from the completed UI state and
rejects invalid or zero rates. The displayed values appear under `raw`.
Each summary reports the median and range in Mbps and
`changePct = 100 × (h2 median / h1 median − 1)`. Positive means higher
throughput over HTTP/2. Keep the same `MAX_STREAMS` (default 8),
`RAMP_DURATION` (1 second) and `MEASURE_DURATION` (3 seconds) across runs.
Use even run counts for equal numbers of first positions.

### Single endpoint and experimental modes

To measure browser CPU use, run the embedded server and use

```bash
URL=http://127.0.0.1:8080/ MODE=ui-cpu RUNS=6 MAX_STREAMS=1 MEASURE_DURATION=1 scripts/perf/browser_throughput.mjs
```

After GO becomes available, Chromium waits 600 ms for the entry animation.
`idleCpuPct` measures the next 1.8 seconds and `testCpuPct` covers the
complete speed test. Both sum CPU time for Chromium processes present
at both ends of each interval. One fully occupied core is 100%.
These values exclude the server and GPU hardware time. Headless software
rendering can cost much more CPU than hardware-accelerated rendering.
Keep the browser, viewport, motion preference and theme fixed across runs.

Run the page-load comparison against `make build` with `WEB_ROOT` unset
to measure the bundled release UI. Each run uses a fresh Chromium context
and two navigations. A DOM observer records `readyMs` when GO is enabled.
`transferBytes` counts the navigation and same-origin resources completed
by then. `cached` counts those resources with zero transfer size.
`fcpMs` records first contentful
paint. The separate `loadMs` event can include background artwork that
finishes after GO. `totalBytes` includes the navigation and all same-origin
resources observed at collection time. `networkResources` counts those
resources with positive transfer size, excluding the navigation.
The default profile uses 45 ms latency, 16 Mbps download and 8 Mbps upload.
The upload blob probe uses the production payload builder and reports
`prepareMs` separately from transfer speed after building a 1 MiB source.

For the shared page, set `URL` to an existing `/results/{id}` link.
`readyMs` then measures when the page reveals the populated result and
`resultRequests` counts same-origin API requests for the result. Expect one
on each visit, including a repeat visit. The harness does not create data.

```bash
# Start the embedded server in a separate terminal with make run.
MODE=page-load RUNS=5 LATENCY_MS=45 scripts/perf/browser_throughput.mjs
MODE=page-load RUNS=5 LATENCY_MS=100 DOWNLOAD_KBPS=4000 scripts/perf/browser_throughput.mjs
```

To measure upload startup, run the production upload module in a throttled
Chromium page. Each run reports the first positive progress callback, bytes
acknowledged, ramp time, selected streams, total time and measured Mbps.
`rampPosts` and `totalPosts` count upload requests in Chromium resource
timings. Use `UPLOAD_KBPS=0` for an unthrottled run without emulated latency.
This isolates the upload logic from worker startup and UI rendering.
The default is one stream. Increase `MAX_STREAMS` to exercise adaptive
selection under the same bandwidth and latency limits.

```bash
MODE=upload-start UPLOAD_KBPS=128 LATENCY_MS=20 RUNS=3 scripts/perf/browser_throughput.mjs
MODE=upload-start UPLOAD_KBPS=1000000 LATENCY_MS=100 MAX_STREAMS=6 RUNS=3 scripts/perf/browser_throughput.mjs
MODE=upload-start UPLOAD_KBPS=0 MAX_STREAMS=6 RUNS=4 scripts/perf/browser_throughput.mjs

# Test the one-second window on a link where POST response time matters.
URL='http://127.0.0.1:8080/?measureDuration=1' MODE=upload-start \
  UPLOAD_KBPS=1000000 LATENCY_MS=10 MAX_STREAMS=1 RUNS=4 scripts/perf/browser_throughput.mjs
```

```bash
# Start the server in another terminal.
make dev

# Point the following experiments at the development server.
export URL=http://127.0.0.1:8081/
RUNS=5 scripts/perf/browser_throughput.mjs ui

# Opt-in experiments.
MODE=upload-blobs BLOB_MB=8,32,64 MAX_STREAMS=4 scripts/perf/browser_throughput.mjs
MODE=upload-stream MAX_STREAMS=4 scripts/perf/browser_throughput.mjs
MODE=download-shards SHARDS=1,2,4 scripts/perf/browser_throughput.mjs
MODE=upload-shards SHARDS=1,2,4 scripts/perf/browser_throughput.mjs
```

The local h2 proxy remains available for request-stream experiments:

```bash
go run scripts/perf/h2_reverse_proxy.go -target http://127.0.0.1:8081 -addr 127.0.0.1:8443
URL=https://localhost:8443/ IGNORE_HTTPS_ERRORS=1 MODE=upload-stream scripts/perf/browser_throughput.mjs
```

Previous Cloud VM measurements favored HTTP/1.1 and did not show a production
sharding or request-streaming win. Treat that as a hypothesis, not a universal
result: use interleaved medians on the intended 25G hardware before changing the
production transfer strategy.

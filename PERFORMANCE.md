# Performance Guide

Measure the HTTP data path before changing it. The browser worker, reverse proxy,
and protocol choice have much larger effects than nanosecond middleware changes.

## Browser throughput

`make perf-compare` builds the current checkout and runs the adaptive browser
test against two isolated local TLS servers. It alternates which protocol goes
first each round. The JSON Lines output includes the samples and the change in
median Mbps from HTTP/1.1 to HTTP/2 for each direction.

Use the [browser harness](test/perf/README.md) to repeat the comparison against
two deployments from a separate client. Local runs share CPU and memory
bandwidth between the server and Chromium.

Uploads start with a 1 MiB probe. Each subsequent window uses the fastest
ramp rate divided by the new stream count to target at least six responses
per window, with a target request duration of at most 500 ms. Requests round
up to 64 KiB units and are capped at 1 MiB during ramping and short tests,
or 64 MiB for normal measurement. If the first response outlasts the ramp,
its full elapsed time guides sizing. Reported speed still uses only the
portion of completed requests overlapping the post-warm-up measurement.

Each upload worker grows a random source on demand up to 4 MiB, matching
the server's download source. Larger bodies concatenate immutable Blob
references plus a final slice. Streams share the same body for each window.
The byte pattern repeats beyond 4 MiB, so use an uncompressed path without
deduplicating intermediaries for representative speed tests. Payload setup
finishes before the transfer window starts.

## Page delivery

The embedded UI versions the JavaScript, CSS and font graph together so
returning visitors can reuse these files without network revalidation.
The HTML entry points, branding and ping are still fetched on each visit.
Use the [page-load harness](test/perf/README.md#single-endpoint-and-experimental-modes)
against the embedded binary to compare first and repeat visits.

## Curated benchmarks

```bash
make perf-bench
```

The suite covers transfer read/write loops, cached gzip assets, JSON handling,
ping responses, complete upload-handler lifecycle, and SQLite result save/get.
Each `BenchmarkStaticColdGzip` iteration populates a fresh cache of public
text assets. The gzip writer pool can reuse scratch space across iterations.
`BenchmarkStoreSaveBurst` times eight simultaneous saves to a file-backed
database, including the wait for the last share ID. A standalone insert
benchmark cannot show contention between writers.
It intentionally excludes trivial predicates and has no pretend regression gate
without a maintained baseline.

`BenchmarkUploadHandler` covers 64 KiB and 8 MiB bodies with concurrency policy,
deadline setup, and teardown. Its in-memory byte rate is not network throughput.
Compare allocation counts separately from elapsed time, and use `-cpu=1,4` to
check both serial and concurrent request overhead.

## Profiling

```bash
make build
DATA_DIR=./.agent/perf-data PPROF_ENABLED=true PPROF_ADDR=127.0.0.1:6060 ./bin/openbyte
curl -sf http://127.0.0.1:8080/api/v1/ping
curl -s "http://127.0.0.1:6060/debug/pprof/profile?seconds=10" -o /tmp/openbyte-cpu.pprof
go tool pprof /tmp/openbyte-cpu.pprof
```

Use the browser UI for end-to-end upload/download profiling. Manual browser,
TLS/h2, proxy, and sharding harnesses are documented in
[`test/perf/README.md`](test/perf/README.md).
Keep profiling data separate from development or production databases: opening
the results store runs retention cleanup. The example uses an ignored directory.

## Guardrails

- Compare interleaved medians on the target hardware.
- Profile plain HTTP, direct TLS, and the deployed proxy separately. A browser
  or same-host client can limit throughput before the Go server saturates;
  confirm server capacity with a separate load-generating host.
- Preserve cancellation, concurrency limits, random payloads, warm-up gating,
  adaptive streams, and result sharing unless evidence says otherwise.
- Keep advanced telemetry opt-in and server-side.
- Do not ship benchmark-only complexity for a marginal or noisy result.

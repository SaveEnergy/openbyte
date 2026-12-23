# openByte Architecture

openByte is a browser-first HTTP speed test server. The product deliberately stays lean: one `openbyte` binary, embedded web UI, HTTP APIs, and a small SQLite-backed results store.

## Runtime shape

```text
Browser / HTTP client
         │
         ▼
openbyte (:8080)
  ├─ Web UI + static assets
  ├─ HTTP speed APIs: ping, download, upload
  ├─ Shared-results API
  └─ SQLite results store
```

## Public API

[`api/openapi.yaml`](api/openapi.yaml) defines the HTTP API. The UI requests
`/api/v1/ping?meta=1` on startup for the server name and client IP.
Measurement pings return only the client IP.

## Frontend

- Speed tests use HTTP `/api/v1/download`, `/api/v1/upload`, and `/api/v1/ping` only.
- Browser transfers run in a module Web Worker where supported.
- Adaptive ramping saturates the link, then measures using the selected stream count.
- Client IP discovery stays eager on page load. `/api/v1/ping` alone allows cross-origin reads so the UI can probe dedicated IPv4/IPv6 hostnames; all other API routes are same-origin.
- The address toggle masks idle readings for the tab using a session flag.
  Language, appearance and opt-in history use local storage and synchronize
  through browser storage events. Changes to the language wait until the
  active test settles. A language reload hands off the completed readings,
  comparison timestamp and test addresses through session storage. Startup
  removes the snapshot before rendering and accepts it only on a reload
  within one minute. It never saves a second history entry or restores
  consent to share addresses.
- Static serving derives its allowed paths from `web/embed.go`; `WEB_ROOT` can override those files but cannot expose additional paths.
- `make build`, release archives, Docker and Playwright use
  `scripts/build-web` to bundle the three page entry points and the worker
  with esbuild. The Go embed overlay also compacts public and theme CSS,
  trims HTML indentation and removes redundant module preloads without
  writing to `web/`. The builder expands the flat imports in `web/site.css`,
  rewrites font links, hashes the finished stylesheets and inserts versioned
  URLs into HTML. The overlay generates one byte slice per public file from
  the `web/embed.go` allowlist and compiles the corresponding revisions
  into the binary. The server shares these bytes read-only. Plain `go build`
  prepares the source files from `embed.FS` at server startup.
- The release build marks the self-contained results and privacy scripts
  for independent caching. The home page, shared state and worker keep one
  URL prefix so relative imports resolve consistently. Plain Go builds use
  one revision for the source module graph. Fonts and images have individual
  revisions. While opening SQLite, the server checks the revision list
  against the public embedded files. Revisions and private theme
  stylesheets cannot add routes. Theme publication uses the same artwork URL for
  the CSS and the home page preload.
  Only matching revisions receive a year of immutable caching. Earlier tabs
  can still fetch modules after a rollout with `no-store`. HTML, branding
  and admin routes stay fresh. Development overrides use unversioned paths
  and native CSS imports.
- Embedded shared-result pages preload the validated result's same-origin
  API URL, both stylesheets and the results module through
  HTTP Link headers. HTML stays independent of the result. The browser
  still uses the rate-limited, uncached API and renders the measurements
  only after they arrive.
- Share opens a local preview. Only Share link or Copy link creates a
  shared result. Closing the preview clears address consent and prevents
  a pending save from opening the share sheet.
  It omits both address fields unless the user opts in for that test.
  Each version has its own cached link for the duration of the result view.
  The canvas preview and PNG are generated on the device and use the same
  address choice. On browsers that can share PNG files, Share image sends
  the current preview to the native share sheet without a results API call.
  Comparisons and trend lines stay in the local UI.
- The live and completed views reuse the same speed elements. The public UI
  and the admin preview share one progress calculation for the native meter
  and percentage across all four designs. Ping takes the first 10%, download the next 45% and upload the final
  45%. Each transfer uses its own adaptive ramp and measurement progress estimate.
- The unlinked admin panel uses separate embedded files outside the public
  allowlist. It previews server-rendered CSS against an inert, scriptless
  copy of the page. Visitors never load the editor. Published designs take
  precedence over Classic, the deployment default. Classic uses any configured
  brand colors and logos and requests no theme artwork. Each optional
  design reuses the same controls, measurement worker and responsive layout.
  Orbit uses a glass dial, Bloom shapes the meter as a wave, and Current
  carries the ribbon into the live and completed readings. The
  optional card color travels in a URL fragment. It has no effect
  on the result payload or the choice to include IP addresses.
  The server resolves retired preset names to Classic on load, retaining
  logo overrides and leaving the stored selection available for rollback.

## Backend

- A missing jitter value and a measured zero are distinct. SQLite records
  availability on each insert. Pre-upgrade zeros have no availability flag
  and are reported as unavailable. The result API keeps the numeric field
  and signals an unavailable value with `jitter_unavailable: true`.

- Routing uses stdlib `net/http.ServeMux` method patterns.
- Direct HTTP/2 advertises a 128 KiB maximum incoming frame size while
  retaining the existing flow-control windows of 4 MiB minus one byte
  per stream and per connection. Proxy-facing HTTP/1.1 is unaffected.
- Download/upload handlers enforce bounded concurrency, per-IP limits, configured maximum duration, body deadlines, and body draining on error paths; download chunk requests are also range-checked. Upload bodies are read until EOF or the configured deadline and do not have a byte limit.
- Results use pure-Go SQLite (`modernc.org/sqlite`) with WAL mode, configurable retention (90 days by default), max-count cleanup, and cancellation-aware lock retries.
- The store prepares one insert and one lookup after migration and closes
  both on shutdown. The database pool manages their per-connection handles.
  Each lookup reads the current row, so pruning takes effect immediately.
- Each store queues local result saves, admin changes and pruning
  before they take a pooled connection. Readers stay independent. A writer
  releases its slot before backing off on an external database lock.
- After age-based pruning, SQLite counts and deletes excess rows in one
  statement. A store within its limit skips ordering the rows. Ties still
  favor the lexicographically larger share ID.
- `internal/results/store_retry.go` owns the shared SQLite busy-retry policy for reads, inserts, migrations, and cleanup. A save keeps the same busy deadline across ID collisions; exhausted retries retain the SQLite cause and expose `ErrStoreRetryable`.
- Each active upload borrows one 64 KiB read buffer from the speed-test
  handler's pool. Its size stays fixed regardless of body length and rate.
- Uploads use one deadline timer to unblock stalled bodies, stopped when the request finishes. The earlier of the request deadline and configured duration wins; successful uploads need no waiting goroutine or child context.
- The environment supplies deployment defaults. The admin settings API can
  override the ten values in `config.ServerSettings`. A null column in
  `site_settings` inherits its deployment value. Result cleanup reads
  the saved retention period even before the router starts. Each deletion
  verifies the age policy or resolves the count cap in the same statement.
  After a successful write the router atomically publishes the settings,
  ping metadata, redirects, result limiter and transfer limits. Ongoing
  transfers share slot counters and buffers across updates. The editor
  sends the current settings ETag with writes to detect stale drafts.
- The optional admin API uses a digest configured via the environment, a
  bearer token per request, and a rate limit separate from result sharing.
  Draft logos use local object URLs. Only publication sends the image bytes.
  The server bounds multipart reads, accepts one logo upload at a time and
  validates PNG and JPEG data with the same decoder as deployment files.
  Theme and logo overrides live in `site_theme` and `site_logo`, separate from
  measurement retention. Color-only edits skip image writes. The server
  validates saved overrides on startup. A single SQLite transaction commits
  each edit before the server replaces the in-memory snapshot. Public
  `/branding.css` and `/branding/logo` reads never query SQLite or acquire the
  publication lock. Gzip is lazy and scoped to the current snapshot.

## Deployment

- Docker exposes only port `8080`.
- Traefik deployments route HTTP(S) through one generic router per entrypoint to internal port `8080` and default openByte HTTPS ALPN to HTTP/1.1.
- `SERVER_NAME` supplies the default display name. Bootstrap ping metadata and
  the UI use the active name, including any saved admin override.

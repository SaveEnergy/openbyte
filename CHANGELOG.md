# Changelog

Notable user-facing changes are documented here. Internal refactor diaries belong
in Git history and pull requests, not release notes.

## [Unreleased]

## [0.12.0] - 2026-12-30

### Added

- The existing `/admin` token now also grants access to server settings.
  Administrators can change the name, legal links, transfer limits, shared
  result request rates, count limit and retention period without a restart.
  The default retention period remains 90 days. Set `RESULT_RETENTION_DAYS`
  to change the deployment default. Saved
  overrides persist in SQLite and can be reset independently of appearance.
- An optional, token-protected theme studio at `/admin` previews and publishes
  Classic, Orbit, Bloom and Current, with separate light and dark brand colors
  and optional PNG or JPEG header logos.

### Changed

- Speed units stay aligned when readings switch between kbps, Mbps and
  Gbps. Wide windows give both speeds the full top row, with latency and
  actions below.
- Download and upload graphs now appear by default during the test and
  on the results screen. Both use the same speed scale. Use `?traces=0`
  to keep just the single live graph.
- Classic remains the default. Servers using the retired Nebelwald or
  Feldberg designs fall back to Classic and keep their published logos.
- Each theme has a completion animation that respects reduced motion.
  The theme editor previews phone, tablet and desktop layouts and all test phases.
- Each theme has a distinct result card. The preview and saved PNG show
  the server on its own line and group larger latency readings in two rows.
- Share opens a bottom sheet on phones and places actions beside the image
  on wider screens. Closing the sheet returns you to the same spot in the results.
- At larger text sizes, speed readings use the full width when graphs are off.
- The **Recent tests** list groups up to ten saved runs by local date and
  shows their times and speed trends. Pick an earlier test to compare or
  remove a single entry. The comparison picker stays available during the run.
  Differences appear at completion and hide unchanged values.
- Preferences preview light and dark appearances and show which one
  **System** is using. The panel adapts to short windows and large text.
  Turning off **Save recent tests** asks for confirmation if tests are saved.
- Preferences sync across tabs. Changing language keeps the completed result
  and waits for an active test to finish.
- The start screen shows server readiness and, when history is enabled,
  the last saved test. **Hide** and **Show** collapse and expand the public
  IP addresses for the current tab.
- New results distinguish zero jitter from unavailable measurements. Previous
  ambiguous zeros display as unavailable. Shared links show their creation time.
- The English and German privacy pages describe how openByte handles data
  from the first address check through sharing and cleanup.
- All themes keep download and upload in place through completion. A single
  line and percentage follow the run from ping through upload. Compact
  layouts prioritize Cancel over the live graph.
- Classic gives speeds more space on phones and keeps the direction arrows
  in color. The progress bar fits between the phase and percentage when
  space allows. Live and shared results group idle latency, loaded latency,
  jitter and bufferbloat in two columns, with the change beside Latency.
- Shared results omit public IP addresses by default. You can include
  them in the Share preview, which groups link and image actions. Closing
  the preview clears the choice. Only Share link or Copy link saves a result
  on the server. Existing links are unchanged.
- Test and sharing errors stay beside the relevant controls until retry.
  When local history is enabled, recent tests are also available below GO.
- Building openByte from source now requires Go 1.27.5 or later.
- Test again and Share now sit beside the results so keyboard focus keeps
  the speed readings in view on short screens.
- Slower uplinks now use smaller upload requests so long transfers during
  warm-up no longer leave the measurement without samples on common links.
- Repeat visits reuse the embedded scripts, stylesheets and fonts. Large
  uploads need less setup work, and simultaneous shares avoid SQLite
  retries caused by other saves on the same server.

### Security

- Traefik deployments keep port 8080 internal and require Compose support for
  `!reset`. The standalone host mapping is unchanged.
- Deployments keep registry tokens out of SSH arguments and verify every
  scanned host key against the configured fingerprint.
- Newly created result directories use owner-only permissions. Existing
  volumes retain their permissions.

## [0.11.0] - 2026-10-23

### Added

- **Privacy controls**: a localized `/privacy` technical summary
  documents request IPs, sharing, retention, logs, recipients, and device
  storage. `PRIVACY_URL` can redirect to the operator-specific GDPR notice.
  Recent-result persistence is now an explicit, default-off browser choice
  rather than an automatic write.
- **Operator legal notice**: `IMPRESSUM_URL` redirects to the operator's
  separate legal notice and reveals its footer link.

- **Environment-driven visual branding**: operators can provide accessible
  dark/light primary and secondary colors plus a bounded local header logo;
  both the speed-test and shared-result pages apply the branding before paint.
- **Theme-specific logos**: `BRAND_LOGO_PATH_LIGHT` and `BRAND_LOGO_PATH_DARK`
  select separate artwork for light and dark backgrounds, including saved and
  system theme preferences. The existing single-logo option remains supported.
  Operator assets and settings stay outside the published source and images.
- **English and German UI**: the speed test and shared-result pages now detect
  the browser language, provide a persistent reload-based selector that exposes
  the resolved system language, localize accessible status text, and format
  results and history for the chosen locale. Language preferences stay on the
  device instead of being propagated through navigation and share links.
- **Test legibility**: the testing screen now shows a determinate progress ring
  (ramp windows + measure countdown reported by the worker), a phase stepper
  (Ping → Download → Upload) that keeps completed phase results visible as
  chips, and a live throughput sparkline under the speed number.
- **Result context**: a loaded-latency advisory, a colored bufferbloat grade
  badge, and a "What do these numbers mean?" disclosure explaining the
  secondary metrics without assigning a subjective connection label.
- **Recent tests**: users can explicitly enable storage of the last runs in
  `localStorage`; disabling it deletes the history (`web/history.js`).
- **Preferences menu**: one header disclosure exposes language, explicit
  system/light/dark choices, and result storage on every page.

### Changed

- **Header polish**: removed the underline accent from the wordmark, moved
  device preferences behind one compact settings trigger, and the optional
  brand logo is requested only on branded deployments (no more
  `/branding/logo` 404 in the console). Unresolvable `v4.`/`v6.` probe hosts
  are remembered only in page memory, never device storage.
- **Official container contract**: the published image and bundled Compose now
  use plain HTTP on internal port `8080` and persist only at `/app/data`, while
  runtime defaults come from the binary. Custom data-path, direct-TLS, HTTP/2,
  and pprof deployments now require an explicit container override.
- **Server configuration**: deployment settings are now environment-only; the
  pre-release command-line configuration flags were removed.
- **Compose setup**: local source builds now layer a minimal override on the
  published-image base; the unused Traefik dashboard and upload-specific routers
  were removed.
- **Deployment**: releases now deploy through one verified SSH connection while
  retaining checksum, image, health, and rollback checks.
- **Transfer concurrency**: replaced the inferred capacity heuristic with the
  explicit `MAX_CONCURRENT_TRANSFERS` limit, defaulting to the same 200
  download streams and 200 upload streams. Migrate a previous capacity value
  with `max(old*8, 50)`.
- **Ping response**: `/api/v1/ping` now returns only `client_ip` by default;
  `?meta=1` also returns `server_name`. Removed `pong`, `timestamp`, and the
  redundant `ipv6` flag; the UI derives the address family locally while keeping
  eager same-origin, IPv4, and IPv6 discovery.
- **Throughput reporting**: download and upload now report measured payload
  goodput without adding an estimated HTTP/1 protocol-overhead multiplier.
- **One-tap share**: tapping Share now saves the result and copies the link in
  a single gesture (previously it required two taps).
- **Cancel behavior**: cancelling aborts the active transfer, discards the
  incomplete run, and returns to the ready screen without saving history or a
  shareable result.
- **Offline handling**: the server health check re-runs every 30 s while idle,
  and an offline server disables the GO button instead of failing on click.
- **Light theme & toast polish**: light mode gains card borders/shadows, and
  toasts use fixed high-contrast colors in both themes.
- **Mobile results layout**: the four secondary stats render as a 2×2 grid on
  small screens, while download and upload remain side by side.
- **Brand and localization polish**: restored mint as the stable openByte brand
  color without reusing it for low-contrast light-theme text, grouped language
  and theme preferences into one compact control, shortened German copy, and
  stopped exposing adaptive-stream jargon in the test UI.
- **Shared result page**: aligned with the live results view — loaded-latency
  advisory, colored bufferbloat badge, metric explanations, and the theme
  toggle now appear on `/results/{id}` too. The explanations live in a shared
  `stats-help.js` module used by both pages.
- **Release archives**: Linux and macOS builds are published for amd64 and arm64
  as `.tar.gz` files with one checksum manifest.

### Security

- Raised the Go baseline to 1.26.5 for the `crypto/tls` fix tracked as
  GO-2026-5856; CI follows the latest 1.26.x patch and Dependabot watches Docker
  base images.
- Updated the development-only Redocly CLI to 2.70.0, including the fix for
  its split-command path traversal vulnerability.

### Fixed

- Shared-result saves retry duplicate IDs without returning an existing result
  as a successful save; exhausting the retry limit preserves the original result.
- Result creation rejects JSON `null` and returns HTTP 413 when trailing
  whitespace pushes a request past the 4096-byte body limit.
- Prevented browsers from synthesizing unavailable display-font weights and
  made native form controls inherit the bundled DM Sans font.
- Required `MAX_TEST_DURATION` to be whole seconds of at least `1s`, and bounded
  an omitted download duration by the configured maximum.

### Removed

- Removed the browser API quick reference, configurable generic CORS, and
  `/api/v1/version`. `api/openapi.yaml` is the canonical contract, and only the
  ping route permits cross-origin discovery requests.
- Removed the CLI speed-test clients, Go SDK, diagnostics package, and shared
  client transfer helpers. The `openbyte` binary now runs only the server; use
  the browser or HTTP API for tests and automation.
- Removed the compatibility-only `diagnostics` field from result creation;
  result sharing and persisted result fields are unchanged.
- Removed unused `PUBLIC_HOST`, nonfunctional `LOG_LEVEL`, periodic runtime
  statistics, and `/debug/runtime-metrics`; loopback pprof remains available.
- Removed the obsolete multi-server Compose example; use independent deployments
  with explicit URLs when comparing regions.
- Removed the unadvertised curl installer; release archives and their checksum
  manifest remain available for manual installation.

## [0.10.2] - 2026-05-04

### Fixed

- Corrected browser upload accounting so only bytes overlapping the measured
  window contribute to upload throughput.

## [0.10.1] - 2026-05-04

### Fixed

- Aligned release race coverage with CI while retaining the full race suite in
  nightly runs.

## [0.10.0] - 2026-05-04

### Added

- Added adaptive browser stream ramping and Web Worker transfer loops.
- Added the in-app `/api.html` quick reference.

### Removed

- Removed manual browser stream/duration settings, TCP/UDP testing, websocket
  stream APIs, direct data ports, the downloads page, and the load-test command.
  The runtime is HTTP-only and exposes port 8080.

## [0.9.1] - 2026-05-03

### Added

- Added `SERVER_NAME` for the UI, version response, and shared results.

## [0.9.0] - 2026-05-03

### Removed

- Removed the MCP server, registry, server selector, legacy client aliases, and
  standalone integration guide. Integrations use the HTTP/OpenAPI contract.

## [0.8.0] - 2026-03-19

### Changed

- Moved shared JSON decoding and HTTP client helpers into focused packages and
  upgraded the Go and dependency baselines.

[Unreleased]: https://github.com/SaveEnergy/openbyte/compare/v0.12.0...HEAD
[0.12.0]: https://github.com/SaveEnergy/openbyte/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/SaveEnergy/openbyte/compare/v0.10.2...v0.11.0
[0.10.2]: https://github.com/SaveEnergy/openbyte/compare/v0.10.1...v0.10.2
[0.10.1]: https://github.com/SaveEnergy/openbyte/compare/v0.10.0...v0.10.1
[0.10.0]: https://github.com/SaveEnergy/openbyte/compare/v0.9.1...v0.10.0
[0.9.1]: https://github.com/SaveEnergy/openbyte/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/SaveEnergy/openbyte/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/SaveEnergy/openbyte/compare/v0.7.0...v0.8.0

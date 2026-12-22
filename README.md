<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/openbyte-wordmark-dark.svg">
    <img src="docs/assets/openbyte-wordmark-light.svg" alt="openByte" width="460">
  </picture>
</p>

<p align="center">
  <a href="https://github.com/saveenergy/openbyte/actions/workflows/ci.yml">
    <img src="https://github.com/saveenergy/openbyte/actions/workflows/ci.yml/badge.svg" alt="CI">
  </a>
  <a href="https://github.com/saveenergy/openbyte/releases">
    <img src="https://img.shields.io/github/v/release/saveenergy/openbyte?sort=semver" alt="Latest Release">
  </a>
  <a href="https://github.com/saveenergy/openbyte/blob/main/LICENSE">
    <img src="https://img.shields.io/github/license/saveenergy/openbyte" alt="License">
  </a>
  <a href="https://go.dev/">
    <img src="https://img.shields.io/github/go-mod/go-version/saveenergy/openbyte" alt="Go Version">
  </a>
</p>

openByte measures download and upload speed, idle and loaded latency, jitter,
and bufferbloat from a browser. One Go binary serves the UI and HTTP API
and stores shared results in SQLite.

## Quick Start

Build with Go 1.27.5 or later and run the server from the repository root.

```bash
make build
SERVER_NAME="Frankfurt 25G" ./bin/openbyte
```

Alternatively, use Compose to run the published `edge` image with a persistent
data volume.

```bash
docker compose -f docker/docker-compose.yaml up -d
```

Open [localhost:8080](http://localhost:8080). The page checks your public
IP addresses on load. Press **GO** to start a test. For local image
builds and Traefik, see the [Docker guide](DEPLOYMENT.md#docker).

## Measurement Methodology

The browser measures baseline latency and jitter, filtering outliers with
the interquartile range and reporting the median latency. A Web Worker
ramps up parallel HTTP streams to find the fastest stream count for each
direction. It excludes warm-up traffic from the result. The browser also
samples latency during transfers to measure bufferbloat.

## Configuration

### Server Environment Variables

Environment variables set deployment defaults. The optional [admin panel](DEPLOYMENT.md#administration)
at `/admin` lets you change [ten server settings](DEPLOYMENT.md#server-settings)
without restarting. The panel controls the server name, privacy and Impressum
links, transfer limits, shared-result request rates, stored result count and retention period.
SQLite keeps overrides across deployments. You can restore one field or all
server defaults independently of appearance. The same admin token grants
access to both sections. For CI deployments, configure the
[GitHub Actions admin secret](DEPLOYMENT.md#github-actions-admin-access).

The official container uses plain HTTP on port `8080` and stores data in
`/app/data`.
See the [container settings](DEPLOYMENT.md#official-container-contract-and-upgrades)
for listener, TLS and profiling overrides.

| Variable              | Default           | Description                                                        |
| --------------------- | ----------------- | ------------------------------------------------------------------ |
| `PORT`                | 8080              | HTTP API port                                                      |
| `SERVER_NAME`         | `openByte Server` | Display name in bootstrap ping metadata, the Web UI, and saved results |
| `THEME_ADMIN_TOKEN_SHA256` | — | Hex SHA-256 digest of a random token. Enables the unlinked [admin panel](DEPLOYMENT.md#administration) at `/admin`. |
| `IMPRESSUM_URL`       | —                 | Absolute http(s) URL of the operator's legal notice (Impressum); when set, `/impressum` redirects there and the footer shows the legal-notice link |
| `PRIVACY_URL`         | —                 | Absolute http(s) URL of the operator-authored privacy notice; when set, `/privacy` redirects there instead of serving the bundled technical summary |
| `BRAND_PRIMARY_COLOR_DARK` / `BRAND_PRIMARY_COLOR_LIGHT` | — | Primary action/download color pair, in exact `#RRGGBB` form |
| `BRAND_SECONDARY_COLOR_DARK` / `BRAND_SECONDARY_COLOR_LIGHT` | — | Secondary/upload color pair, in exact `#RRGGBB` form |
| `BRAND_LOGO_PATH`     | —                 | PNG or JPEG logo path readable by the server (maximum 1 MiB)       |
| `BRAND_LOGO_PATH_LIGHT` | —               | Logo for light backgrounds; requires `BRAND_LOGO_PATH_DARK`        |
| `BRAND_LOGO_PATH_DARK` | —                | Logo for dark backgrounds; requires `BRAND_LOGO_PATH_LIGHT`        |
| `MAX_CONCURRENT_TRANSFERS` | 200           | Concurrent HTTP transfer streams allowed server-wide per direction |
| `MAX_CONCURRENT_PER_IP` | 64              | Concurrent speed-test streams allowed per client IP and direction  |
| `RATE_LIMIT_PER_IP`   | 100               | Per-IP requests/minute for shared-result routes                     |
| `GLOBAL_RATE_LIMIT`   | 1000              | Global requests/minute for shared-result routes                     |
| `TRUST_PROXY_HEADERS` | false             | Trust proxy headers for client IP                                  |
| `TRUSTED_PROXY_CIDRS` | —                 | Comma-separated trusted proxy CIDRs                                |
| `WEB_ROOT`            | _(embedded)_      | Override path to static web assets (for development)               |
| `MAX_TEST_DURATION`   | `300s`            | Maximum test duration (whole seconds in Go duration format, at least `1s`) |
| `DATA_DIR`            | `./data`          | Path to SQLite database directory (official image: `/app/data`)    |
| `MAX_STORED_RESULTS`  | 10000             | Maximum shared results kept after cleanup |
| `RESULT_RETENTION_DAYS` | 90              | Age limit for shared results in whole days (1–106751). Cleanup runs at startup and hourly. |
| `BIND_ADDRESS`        | `0.0.0.0`         | Address to bind listeners                                          |
| `PPROF_ENABLED`       | false             | Enable pprof profiling server                                      |
| `PPROF_ADDR`          | `127.0.0.1:6060`  | pprof server listen address                                        |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | —      | Serve TLS with this PEM pair; both values are required              |
| `TLS_AUTO_GEN`        | false             | Generate an ephemeral self-signed localhost certificate for development |
| `HTTP2_ENABLED`       | true              | Enable HTTP/2 when the server is serving TLS                        |

- The bundled `/privacy` page explains how openByte uses data in a direct deployment, but
  generic self-hosted software cannot identify the controller or choose an
  operator's legal bases, processors, transfers, log/backup retention, DPO, or
  supervisory authority. Public deployments subject to GDPR should set
  `PRIVACY_URL` to a reviewed operator-specific Article 13 notice.
- Privacy notices and Impressum/legal notices are independent operator
  documents; configure `PRIVACY_URL` and `IMPRESSUM_URL` separately.
- Behind a [reverse proxy](DEPLOYMENT.md#reverse-proxies), configure trusted
  proxy ranges, allow uploads larger than 64 MiB and disable upload buffering.
  For [IPv4 and IPv6 discovery](DEPLOYMENT.md#ipv4-and-ipv6-discovery), route
  the dedicated single-stack hostnames to the same server.
- See [visual branding](DEPLOYMENT.md#visual-branding) for color contrast
  requirements, logo limits and a working Compose example.

### Site themes

Classic is the default. It uses the configured brand colors and logo, if
provided, and loads no scenic artwork. A published theme takes precedence.

The [Appearance section](DEPLOYMENT.md#theme-studio) switches the whole
server between Classic, Nebelwald and Feldberg. Preview the start screen,
both transfer directions and results in light or dark mode. Upload one PNG
or JPEG header logo or separate light and dark versions. Publishing applies
the design, four colors and logos to future page loads. Each visitor's System,
Light or Dark preference still works independently.

## Development

Use Go 1.27.5+, Node.js 22+ and Bun. Building the standalone server only
requires Go. `make build` bundles the browser modules with esbuild's Go API
before embedding them. Plain `go build ./cmd/openbyte` embeds the original
modules for development.

```bash
make setup
make dev
```

Open [127.0.0.1:8081](http://127.0.0.1:8081). Refresh after editing an
existing web asset. Go edits and changes to the set of web files trigger a
rebuild, keeping the previous server available until compilation succeeds.
The browser talks directly to Go. The watcher adds no proxy or injected script.

`make dev` sets `WEB_ROOT=./web` and uses `./data-dev` for SQLite even if
`DATA_DIR` is set. Override the development defaults with `DEV_DATA_DIR`,
`PORT` or `BIND_ADDRESS`. Use `make run` for the regular embedded server.

### Testing

| Command | What it runs |
| --- | --- |
| `make test-js` | Measurement and benchmark logic in Bun, without a browser or server |
| `bun test --watch ./test/unit/web` | Rerun those tests on edits |
| `make -j3 check` | Go formatting, vet, Go tests, JS unit tests and OpenAPI lint |
| `make test-ui` | Full Playwright suite with headless Chromium |
| `make test-race` | Go race detector |
| `make perf-compare` | [Interleaved HTTP/1.1 and HTTP/2 measurements](test/perf/README.md) |

`make setup` downloads Go modules, installs the locked JS dependencies and
fetches Chromium's headless shell. If Linux browser libraries are missing,
run `bunx playwright install-deps chromium`.

Playwright owns `127.0.0.1:8080` and uses `.playwright/data` for SQLite.
Leave that port free. The default development server can stay running.

## Documentation

- [Architecture](ARCHITECTURE.md) — System design and components
- [`api/openapi.yaml`](api/openapi.yaml) — canonical API contract
- [Deployment Guide](DEPLOYMENT.md) — Production deployment
- [Performance Guide](PERFORMANCE.md) — Profiling, load testing, perf checks

## License

MIT License — see [LICENSE](LICENSE)

## Acknowledgments

Inspired by [Breitbandmessung](https://github.com/breitbandmessung) from the German Federal Network Agency (BEREC Net Neutrality Reference Measurement System).

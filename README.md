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

High-performance browser-first network speed test server for multi-gigabit links. HTTP streaming, adaptive multi-stream testing, latency, jitter, and bufferbloat measurement.

## Quick Start

### Build & Run

```bash
make build
./bin/openbyte

# Server configuration is environment-only
SERVER_NAME="Frankfurt 25G" ./bin/openbyte
```

### Docker

```bash
# Published edge image
cd docker && docker compose up -d

# Build the current checkout locally
cd docker && docker compose -f docker-compose.yaml -f docker-compose.local.yaml up -d --build

# Published image with Traefik reverse proxy
cd docker && docker compose -f docker-compose.yaml -f docker-compose.traefik.yaml up -d
```

The official image serves plain HTTP on container port `8080` and stores its
SQLite files under `/app/data`. Change the published host port in the Compose
port mapping for standalone deployments. The Traefik overlay requires Compose
support for `!reset` to keep 8080 internal. See the [deployment checks](DEPLOYMENT.md#docker).
The Go binary owns all other runtime
defaults; bundled Compose forwards only explicitly configured server,
legal, branding, proxy, transfer-limit, and result-retention overrides.

### Web Interface

Open `http://localhost:8080` — minimal fast.com-inspired UI with adaptive stream ramping, Web Worker transfer loops, and real-time speed visualization.

## Features

- **Protocols**: HTTP streaming for the Web UI and API
- **Test Types**: Download, Upload
- **Metrics**: Throughput, idle latency, jitter, loaded latency, bufferbloat
- **Public IP**: IPv4 and IPv6 discovery shown immediately, before a speed test
- **Adaptive web test**: Browser UI ramps parallel HTTP streams automatically, then measures with the stream count that saturated the path; transfer loops run in a Web Worker to keep the UI responsive
- **Automation**: OpenAPI-documented HTTP API

## Measurement Methodology

The browser client implements:

- Adaptive Web Worker stream ramping plus dynamic warm-up with throughput stabilization detection
- Baseline latency measurement before each test
- Metrics reset after warm-up for accurate results
- Median latency reporting with IQR outlier filtering

## Configuration

### Server Environment Variables

These variables configure the binary. The official container fixes its
internal listener at plain HTTP `:8080` and its data path at `/app/data`;
listener, direct-TLS, and pprof changes require a custom container invocation
or Compose overlay.

| Variable              | Default           | Description                                                        |
| --------------------- | ----------------- | ------------------------------------------------------------------ |
| `PORT`                | 8080              | HTTP API port                                                      |
| `SERVER_NAME`         | `openByte Server` | Display name in bootstrap ping metadata, the Web UI, and saved results |
| `THEME_ADMIN_TOKEN_SHA256` | — | Hex SHA-256 digest of a random token. Enables the unlinked [theme editor](DEPLOYMENT.md#theme-studio) at `/admin`. |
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
| `MAX_STORED_RESULTS`  | 10000             | Maximum stored results; results older than 90 days are also purged  |
| `BIND_ADDRESS`        | `0.0.0.0`         | Address to bind listeners                                          |
| `PPROF_ENABLED`       | false             | Enable pprof profiling server                                      |
| `PPROF_ADDR`          | `127.0.0.1:6060`  | pprof server listen address                                        |
| `TLS_CERT_FILE` / `TLS_KEY_FILE` | —      | Serve TLS with this PEM pair; both values are required              |
| `TLS_AUTO_GEN`        | false             | Generate an ephemeral self-signed localhost certificate for development |
| `HTTP2_ENABLED`       | true              | Enable HTTP/2 when the server is serving TLS                        |

Notes:

- If you bind `127.0.0.1` only, open the UI at `http://127.0.0.1:PORT`.
- The bundled `/privacy` page documents openByte's technical defaults, but
  generic self-hosted software cannot identify the controller or choose an
  operator's legal bases, processors, transfers, log/backup retention, DPO, or
  supervisory authority. Public deployments subject to GDPR should set
  `PRIVACY_URL` to a reviewed operator-specific Article 13 notice.
- Privacy notices and Impressum/legal notices are independent operator
  documents; configure `PRIVACY_URL` and `IMPRESSUM_URL` separately.
- Configure public DNS and reverse-proxy routing outside openByte; saved-result URLs are relative.
- For reverse proxy deployments, set `TRUST_PROXY_HEADERS=true` and `TRUSTED_PROXY_CIDRS` to the proxy IP ranges.
- `/api/v1/ping` is the only cross-origin API: it allows any origin so the UI can probe dedicated IPv4/IPv6 hostnames. Other API routes are same-origin.
- There is no `/api/v1/version` route. A ping returns `client_ip`, and the UI infers its address family from the canonical address; `/api/v1/ping?meta=1` also returns `server_name` during bootstrap.
- If running behind a reverse proxy, allow more than the browser's adaptive 64 MiB maximum request payload and disable request buffering for `/api/v1/upload` to avoid upload failures or inflated results.
- Server configuration uses environment variables only; `openbyte --help` lists command-only options.
- Direct TLS, HTTP/2 policy, and pprof remain available to the binary, but the
  bundled Compose service deliberately does not expose or forward them.
- During alpha, the inferred capacity setting was removed. Migrate its old value
  with `MAX_CONCURRENT_TRANSFERS=max(old*8, 50)`.

Brand colors are optional, but each dark/light pair must be set together.
Primary colors must meet a 4.5:1 contrast ratio and secondary colors a 3:1
ratio against the corresponding built-in surfaces; invalid combinations fail
startup instead of silently producing an unreadable UI. A custom logo replaces
the header wordmark on both the speed-test and shared-result pages. It is read
once at startup, must be a bounded PNG or JPEG, and does not replace the
favicon, page metadata, or upstream attribution. `BRAND_LOGO_PATH` uses the same
artwork in both themes. Alternatively, leave it unset and configure both
`BRAND_LOGO_PATH_LIGHT` (positive/dark artwork for light backgrounds) and
`BRAND_LOGO_PATH_DARK` (negative/light artwork for dark backgrounds). Each image
has the same format, size, and dimension limits. Incomplete pairs or combining
the pair with `BRAND_LOGO_PATH` fail startup. Logos follow the user's Light,
Dark, or System preference on the speed-test, shared-result, and privacy pages.

### Site themes

Nebelwald at dusk is the default for unbranded installations. Its Black
Forest backdrop stays at dusk in both appearance modes. The **Motion**
button pauses the mist for the current page. Visitors who prefer reduced
motion see a still scene automatically.

Deployments with environment-configured brand colors or a logo start with
Classic. A published theme takes precedence over either default.

The optional [Theme studio](DEPLOYMENT.md#theme-studio) switches the whole
server between Classic, Nebelwald and Feldberg. Preview the start screen,
both transfer directions and results in light or dark mode. Upload one PNG
or JPEG header logo or separate light and dark versions. Publishing applies
the design, four colors and logos to future page loads. Each visitor's System,
Light or Dark preference still works independently.

### Deployment With Environment Variables

```bash
# docker run
docker run --rm -p 8080:8080 \
  -v openbyte-data:/app/data \
  -e SERVER_NAME="Frankfurt 25G" \
  ghcr.io/saveenergy/openbyte:latest

# Branded deployment (the light values are deliberately darker for contrast)
mkdir -p branding
cp /path/to/company-logo.png branding/logo.png
docker run --rm -p 8080:8080 \
  -v openbyte-data:/app/data \
  -v "$PWD/branding:/app/branding:ro" \
  -e BRAND_LOGO_PATH=/app/branding/logo.png \
  -e BRAND_PRIMARY_COLOR_DARK="#66E3FF" \
  -e BRAND_PRIMARY_COLOR_LIGHT="#00677A" \
  -e BRAND_SECONDARY_COLOR_DARK="#FFB45C" \
  -e BRAND_SECONDARY_COLOR_LIGHT="#9A4D00" \
  ghcr.io/saveenergy/openbyte:latest

```

Bundled Compose reads supported explicit overrides from `docker/.env` and
mounts `BRAND_ASSETS_DIR` read-only at `/app/branding`. It does not forward
listener, data-path, direct-TLS, HTTP/2, or pprof variables; declare those in a
custom overlay when intentionally departing from the official image contract.

For two logo variants, replace the single-logo variable in the example with
`BRAND_LOGO_PATH_LIGHT=/app/branding/logo-positive.png` and
`BRAND_LOGO_PATH_DARK=/app/branding/logo-negative.png`, and place both files in
the mounted directory. Restart after changing images. Keep operator assets in
the ignored `branding/` directory and private settings in an ignored `.env`
file; neither belongs in the image or Git history.

### IPv4/IPv6 Detection

The web UI displays both client IPv4 and IPv6 addresses using dedicated single-stack subdomains. To enable:

1. Add a DNS **A-only** record for `v4.<your-domain>` → server IPv4 (no AAAA).
2. Add a DNS **AAAA-only** record for `v6.<your-domain>` → server IPv6 (no A).
3. Include both in your Traefik host rule or reverse proxy config.

See [Deployment Guide](DEPLOYMENT.md#ipv4-and-ipv6-discovery) for details.

## Development

Use Go 1.27.5+, Node.js 22+ and Bun. Building the standalone server only
requires Go.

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

The server does not duplicate the OpenAPI contract as a browser page.

## Project Structure

```
cmd/
  openbyte/   # Server entry point and lifecycle
internal/
  api/        # REST API + HTTP speed test handlers
  config/     # Configuration
  httpbody/   # Bounded request-body draining and aborts
  results/    # SQLite results store
  tlsutil/    # Development TLS certificate helper
docker/       # Docker + Compose configurations
web/          # Web UI (embedded in binary)
  fonts/      # Self-hosted font files
test/         # Go, Bun and Playwright tests
scripts/      # Development, deployment and performance harnesses
```

## License

MIT License — see [LICENSE](LICENSE)

## Acknowledgments

Inspired by [Breitbandmessung](https://github.com/breitbandmessung) from the German Federal Network Agency (BEREC Net Neutrality Reference Measurement System).

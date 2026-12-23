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
./bin/openbyte
```

Alternatively, use Compose to run the published `edge` image with a persistent
data volume.

```bash
docker compose -f docker/docker-compose.yaml up -d
```

Open [localhost:8080](http://localhost:8080). The page checks your public
IP addresses on load. The eye button hides them on the start screen in this
tab while discovery continues. Press **GO** to start a test. For local image
builds and Traefik, see the [Docker guide](DEPLOYMENT.md#docker).

**Test again** starts another run immediately. Open the test with `/?traces=1`
to keep the live download and upload graphs on the results screen. Both use
the same speed scale. The graphs stay in the current page and are omitted
from recent tests and shared links.

Open **Result card** to preview the current theme’s card, choose its color
and save a PNG locally. On compatible devices **Share image** sends that
PNG to the system share sheet without creating a result link. Choose
**Share** or **Copy link** to save a result on the server. Links and images
exclude IP addresses by default. **Include IPs** adds them to both for that
test. The two versions have separate links. Closing the system share sheet
leaves the saved result in place. **Shared at** shows when the link was created.

Turn on **Save recent results on this device** in Preferences to see recent
tests on the start and results screens. Expand **Recent tests** to see
download and upload trends for up to ten tests. Tests are grouped by local
date and show the time down to the second. Select an earlier test to compare
it with the latest reading or delete an individual entry. The comparison
uses the displayed precision and hides unchanged values. Turning off history
clears the saved tests and comparisons across open tabs.

Language and appearance choices also sync across tabs. Language changes wait
for an active test to finish. The tab restores the completed measurements
after the language reload, even with recent results turned off.

## Measurement Methodology

The browser measures baseline latency and jitter, filtering outliers with
the interquartile range and reporting the median latency. A Web Worker
ramps up parallel HTTP streams to find the fastest stream count for each
direction. It excludes warm-up traffic from the result. The browser also
samples latency during transfers to measure bufferbloat. The latency change
is the higher of the two loaded medians minus the idle median.

## Configuration

You can run openByte without an `.env` file. To enable the optional
[admin panel](DEPLOYMENT.md#administration), set `THEME_ADMIN_TOKEN_SHA256`
to the digest of a random token in the server environment or
[GitHub Actions secrets](DEPLOYMENT.md#github-actions-admin-access).
Unlock `/admin` with the original token.

- In [Server settings](DEPLOYMENT.md#server-settings), change the server name,
  privacy and Impressum links, transfer limits, request rates and shared
  result retention. By default, cleanup keeps up to 10,000 results for 90 days.
- In [Appearance](DEPLOYMENT.md#theme-studio), preview and publish Classic,
  Orbit, Bloom or Current, edit colors and upload logos for light and dark modes.
  Classic is the default.

Changes persist in SQLite across restarts. Keep the data volume when upgrading.
For deployment defaults, see the [container settings](DEPLOYMENT.md#official-container-contract-and-upgrades),
[binary settings](DEPLOYMENT.md#bare-metal-service) and
[reverse proxy guide](DEPLOYMENT.md#reverse-proxies).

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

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
IP addresses on load. **Hide** and **Show** control their visibility in the
current tab while discovery continues. When the server is **Ready**, press
**GO** to start a test. For local image builds and Traefik, see the
[Docker guide](DEPLOYMENT.md#docker).

During a test, download and upload fill in where the finished speeds appear.
The units stay in place as speeds change. In wide windows the speeds span
the top row, with latency and actions below when the test finishes.
The progress bar and percentage track the whole run. **Cancel** discards
the incomplete test. **Test again** starts another run immediately.

Each speed has a graph during the test and on the results screen. The
download line stays visible during upload. Both graphs use the same speed
scale and each follows its own phase. Short windows can hide live graphs
to leave room for **Cancel**. The graphs stay on this page and are omitted
from recent tests, shared links and images. Open `/?traces=0` for a single
live graph and no graphs on the results screen.

Open **Share** to choose a color and preview the image. On phones the
sheet opens from the bottom. Wider screens show the controls alongside
the image. **Save PNG** and, where supported, **Share image** use the
exact image shown in the preview. Only **Share link** or **Copy link**
saves a result on the server.

Public IP addresses are off by default for both images and links.
Closing the sheet clears **Include IPs** and returns focus to **Share**.
The two address choices have separate links. Existing links remain unchanged.
**Shared at** shows when a link was created.

Open **Preferences** to preview **Light** or **Dark**. **System** follows your
device and shows the current appearance. The panel adapts to the available
space, keeping **Close** within reach when large text requires scrolling.

Turn on **Save recent tests** in Preferences to keep up to ten tests in this
browser. The start screen shows the last saved test with its time and speeds.
Open **All tests** there or **Recent tests** on the results screen to see tests
grouped by local date, times down to the second and speed trends. During a run
or on the results screen, choose an earlier test with the time picker or
arrows. Differences appear when the test finishes. Wide windows show history
beside the measurements. The comparison uses displayed precision and hides
unchanged values.

Delete individual tests in the list or turn off **Save recent tests** to
clear them all. If there are saved tests, Preferences shows the count and
asks you to confirm. **Keep tests** leaves saving on. Confirming deletion
clears local tests and comparisons across tabs. The current result and
shared links stay available.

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

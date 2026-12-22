# Deployment Guide

openByte exposes the UI and API on one HTTP port, `8080` by default. Web assets
are embedded in the binary.

## Docker

The [Compose quick start](README.md#quick-start) runs the published `edge`
image with no environment file. This command runs the latest release
directly with Docker and a persistent volume.

```bash
docker run --rm -p 8080:8080 -v openbyte-data:/app/data ghcr.io/saveenergy/openbyte:latest
```

To build a local image, start in the repository root.

```bash
cd docker
docker compose -f docker-compose.yaml -f docker-compose.local.yaml up -d --build
```

For manual Compose deployments, add just the settings you need to
`docker/.env` and run Compose from `docker/`. The [sample](.env.example)
has commented examples for [admin access](#administration) and Traefik.
[GitHub Actions](#automated-ghcr-deployment) uses `$REMOTE_DIR/.env` on the host.

### Traefik

Set your hostname and certificate contact in `docker/.env`. For separate
[IPv4 and IPv6 probes](#ipv4-and-ipv6-discovery), include both probe names
in the host rule. Configure [proxy trust](#reverse-proxies) for manual setups.

The overlay removes the host mapping for port 8080. Use a Compose client
that supports `!reset`. Run the following in `docker/` and check that
`openbyte` has no `ports` section before starting. Upgrade the client if
it keeps the port mapping.

```bash
docker compose -f docker-compose.yaml -f docker-compose.traefik.yaml config openbyte
docker compose -f docker-compose.yaml -f docker-compose.traefik.yaml up -d
```

Traefik handles TLS and streams uploads. The default router uses HTTP/1.1.
Use `TRAEFIK_TLS_OPTIONS=openbyte-h2@file` to benchmark HTTP/2.

### Official container contract and upgrades

The container serves plain HTTP on port `8080` and stores data in `/app/data`.
For a different public port, change the host side of the mapping. With
Traefik, only the proxy publishes ports 80 and 443. Compose forwards
[server defaults](#server-settings), [branding](#visual-branding),
[admin access](#administration) and [proxy trust](#reverse-proxies) when set.

New data directories created by the server and the image use owner-only
permissions (0700). Existing directories and mounts retain their permissions.
Restrict access to the database and its sidecars. They contain shared results
that can include client addresses, published appearance and server settings.
Restoring a backup also restores the overrides saved at that time.

Default `openbyte-data` volume users need no migration. If an existing custom
deployment sets `DATA_DIR`, stop openByte before upgrading and retarget the same
bind mount or named volume to `/app/data`; copy `results.db` plus any present
`results.db-wal` and `results.db-shm` sidecars together. If the old directory
was not mounted from the host, copy its contents from the stopped container
before Compose recreates it, for example:

```bash
docker compose stop openbyte
mkdir -p openbyte-data-backup
docker cp openbyte:/old/data/path/. ./openbyte-data-backup/
```

Restore that complete directory into the bind mount or named volume mapped to
`/app/data` before starting the new container, preserving or granting write
access for the image's `openbyte` user.

For direct TLS, HTTP/2 or profiling, use the [binary settings](#bare-metal-service).
Custom TLS containers also need certificate mounts and an HTTPS health check.

## Administration

The unlinked `/admin` page and its API are disabled by default. To enable
them, generate a random bearer token in a private terminal. Keep the token
in a password manager and put only its digest in the server environment.
Run these commands outside CI and with shell tracing off.

```bash
token="$(openssl rand -hex 32)"
printf 'Admin token  %s\n' "$token"
printf 'THEME_ADMIN_TOKEN_SHA256=%s\n' "$(printf %s "$token" | openssl dgst -sha256 -r | cut -d' ' -f1)"
unset token
```

For a binary installation, set the printed `THEME_ADMIN_TOKEN_SHA256` line
in the service environment. For local Compose, put it in `docker/.env`.
Restart the binary or recreate the app container after changing the digest.
For automated deployments, follow [GitHub Actions admin access](#github-actions-admin-access).
For local development, export the variable before `make dev` and visit
`http://127.0.0.1:8081/admin`.

For remote access, open `https://your-host/admin`. Administration requires
direct TLS or a trusted reverse proxy that **overwrites** `X-Forwarded-Proto`
with `https`. Set `TRUST_PROXY_HEADERS` and restrict `TRUSTED_PROXY_CIDRS` to
that proxy. The automatic Traefik deployment configures proxy trust. Plain
HTTP is accepted only with a direct loopback peer and loopback host.

Unlock the panel with the original token. The editor keeps it in page
memory and sends it in the Authorization header. Lock the editor or
reload the page to clear it.

**The existing theme admin token now controls both appearance and server
settings**, including legal redirects and result storage limits. Rotate the
token before upgrading if you previously shared it for design work. Removing
the digest disables administration and keeps saved overrides in place.
To clear both sets of overrides, choose **Restore defaults** under **Server
settings** and **Reset theme** under **Appearance** before disabling access.
Keep the data volume across deployments.

### Server settings

Select **Server settings**, edit the fields and choose **Save settings**.
Each field shows its environment variable. On save, SQLite stores only values
that differ from the current deployment defaults. Fields set to their defaults
follow later environment changes on restart. The server still validates its
environment at startup, even for fields with saved overrides.

To restore one field, choose **Use default** beside it and **Save settings**.
**Restore defaults** immediately clears all server overrides after confirmation
and preserves the theme and logo. Clearing a legal URL can override a nonempty
deployment value. Use its default to inherit the deployment link again.

| Setting | Default | Optional environment override |
| --- | --- | --- |
| Server name | `openByte Server` | `SERVER_NAME` |
| Privacy notice | Built-in summary | `PRIVACY_URL` |
| Legal notice (Impressum) | Hidden | `IMPRESSUM_URL` |
| Maximum transfer duration | 300 seconds | `MAX_TEST_DURATION` (e.g. `300s`) |
| Streams per direction | 200 total, 64 per IP | `MAX_CONCURRENT_TRANSFERS`, `MAX_CONCURRENT_PER_IP` |
| Shared result requests per minute | 1,000 total, 100 per IP | `GLOBAL_RATE_LIMIT`, `RATE_LIMIT_PER_IP` |
| Retention in days | 90 | `RESULT_RETENTION_DAYS` |
| Stored results | 10,000 | `MAX_STORED_RESULTS` |

- Enter a name of 1–200 UTF-8 bytes. Existing shares keep their original name.
- Use separate absolute HTTP(S) links for privacy and Impressum, each up to
  2,048 UTF-8 bytes without credentials. A blank privacy URL serves the
  built-in summary for direct deployments. A blank Impressum URL hides
  the link and disables its redirect.
- Use positive whole numbers. The panel accepts seconds for transfer
  duration. The environment takes a Go duration in whole seconds. A cap
  below five seconds can reject standard tests. Active transfers keep
  their deadlines and count toward the new stream limits.
- Changing either request rate refills the public request budgets. The
  global rate must cover the per-IP rate. If the deployment defaults change
  and conflict with a saved rate, both rates revert to deployment defaults.
- Retention accepts 1–106,751 whole days of 24 hours each.

For a public deployment subject to the GDPR, use the privacy setting to
link to the operator's reviewed Article 13 notice. Keep the Impressum
separate. The built-in summary covers openByte's own data handling and
default retention period.

At startup and hourly, cleanup applies the current retention period to all
shared results, then removes the oldest entries above the count limit.
The panel asks for confirmation if saving or restoring defaults would lower
either limit. Cleanup permanently deletes those results and breaks their
links. Raising the limits later cannot recover them.

New requests use saved settings immediately. Reload open pages to see a new
name or footer. If another tab saves first, load the latest settings before
editing again. The panel never writes the environment or deployment files.
Listener, TLS, HTTP/2 transport, proxy trust, profiler, filesystem and token
configuration remain deployment-only. HTTP/2's per-connection stream limit
still uses the startup configuration.

For automation, see the [OpenAPI contract](api/openapi.yaml). Send the admin
token as a bearer token. `GET /api/v1/admin/settings` returns the active
values, deployment defaults, override status and an `ETag`. Send the full
ten-field object from `active` with your edits as a JSON `PUT` to the same
path, or send `DELETE` to restore all server defaults. Include the latest
`ETag` as `If-Match` on either write. A `412` means the state changed. Read it
again and review the new values before retrying. For compatibility, a
`PUT` that omits `resultRetentionDays` preserves its current value.

### Theme studio

Classic is the default. Orbit uses a luminous dial, Bloom changes shape for
each phase, and Current pairs a ribbon with three progress bars. All designs let
visitors choose a color for their result card. The link carries that choice
in its fragment. Changing color alone does not save another result.

Servers with a saved Nebelwald or Feldberg selection open in Classic with
the deployment colors and their published logo choice. Startup leaves
the old record intact for rollback. Publishing a theme replaces that record.

1. Under **Appearance**, select a theme. Edit the primary (action and
   download) and secondary (upload) colors for light and dark modes. The
   preview shows phone, tablet and desktop layouts in light or dark mode.
   Switch between Ready, Ping, Download, Upload and Results to see sample
   values and long addresses without running transfers. **Use preset** restores
   that design's colors in the draft.
2. Under **Header logo**, choose a PNG or JPEG for both modes. Add a
   **Dark override** if you have a separate version for dark backgrounds.
   Click either thumbnail to replace it. Each image can be up to 1 MiB,
   4096 pixels per side and 16 million pixels total. The header fits the
   image inside 180 × 32 CSS pixels. Draft files stay in the browser until
   publication. The original files become public, including any embedded
   metadata. **Remove logo** switches to the openByte wordmark.
3. **Publish theme** saves the complete selection to the server's SQLite
   database. New page loads pick it up immediately. Open pages keep their
   current design until reloaded. Switching designs keeps the selected logo.
   **Reset theme** removes the saved overrides after confirmation and
   restores Classic with any colors and logos configured in the environment.
   Server settings, including legal links, stay unchanged.

### Visual branding

Use [Appearance](#theme-studio) to publish colors and logos. For optional
startup defaults, supply dark and light colors together in `#RRGGBB` format.
Use `BRAND_PRIMARY_COLOR_DARK` and `BRAND_PRIMARY_COLOR_LIGHT` for the
primary pair (minimum contrast 4.5:1) and `BRAND_SECONDARY_COLOR_DARK` and
`BRAND_SECONDARY_COLOR_LIGHT` for the secondary pair (3:1).

For one logo set `BRAND_LOGO_PATH`. For separate versions, set only
`BRAND_LOGO_PATH_LIGHT` and `BRAND_LOGO_PATH_DARK` for the corresponding
backgrounds. The same image limits apply as in the editor.

Compose mounts `../branding` relative to the Compose file read-only at
`/app/branding`. For example, put `logo.png` in the repository's `branding/`
directory and set `BRAND_LOGO_PATH=/app/branding/logo.png` in `docker/.env`.
Use `BRAND_ASSETS_DIR` only for a different source directory. Provision
files yourself on the deployment host and restart after replacing them.
Branding keeps the favicon, metadata, product copy and GitHub attribution.

## Automated GHCR deployment

Pushes to `main` publish `edge` and a commit-specific image. Release tags
publish Linux and macOS binaries for amd64 and arm64 plus multi-architecture
images tagged `X.Y.Z`, `X.Y`, `X` and `latest` with SBOM and provenance.

Configure the shared target under **Settings → Secrets and variables → Actions**.

| Type | Required for deployment |
| --- | --- |
| Variables | `SSH_HOST`, `SSH_USER`, `SSH_HOST_FINGERPRINT` (ED25519 SHA256), `REMOTE_DIR`, `GHCR_USERNAME` |
| Secrets | `SSH_KEY` (unencrypted deployment key with Docker access), `GHCR_TOKEN` (with `read:packages`) |

The workflow derives the image owner and tag. Set `SSH_PORT` only for a
port other than 22. An optional `SERVER_NAME` sets the deployment default.
To enable the panel, add the [admin digest secret](#github-actions-admin-access).

Read the fingerprint from a trusted console on the deployment host before
enabling deployment.

```bash
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub -E sha256
```

On first setup, create the deployment directory (for example
`/opt/openbyte`) and a `.env` file inside it. Set your hostname and
certificate contact. The workflow supplies proxy trust automatically.

```dotenv
TRAEFIK_HOST_RULE="Host(`speedtest.example.com`)"
ACME_EMAIL=admin@example.com
```

Both CI and release call `scripts/deploy/deploy.sh`. Every scanned ED25519
key must match the configured fingerprint. The deployment sends the registry
token and optional admin digest as two lines over SSH standard input ahead
of the Compose archive. Neither value appears in SSH arguments or the archive.
The host verifies the archive checksums and passes the registry token to
`docker login --password-stdin`.

Automated deployment requires Docker Compose with `up --wait-timeout` and
`!reset` support. The host script checks the rendered upstream port mapping
before login, network changes, image pulls or application replacement.
It pulls the requested commit-SHA or release tag and verifies the image ID.
The host script inspects the active `traefik` network and overrides
`TRUST_PROXY_HEADERS` plus `TRUSTED_PROXY_CIDRS` with its exact IPv4/IPv6 IPAM
subnets. Deployment fails before replacing the application if no subnet exists.

Compose applies a bounded 60-second health gate that requires both openByte and
Traefik to be running and healthy. Before replacement, the current openByte
image is pinned under a temporary rollback tag. Compose failure, image mismatch,
or failed health checks restore that image through the same bounded gate and
verify its identity. A failed first deployment remains available for inspection
because no previous image exists.

### GitHub Actions admin access

1. [Generate an admin token](#administration) locally and save it in your
   password manager. Copy only the 64 hexadecimal characters after
   `THEME_ADMIN_TOKEN_SHA256=` from the digest line.
2. In your GitHub repository, open **Settings → Secrets and variables →
   Actions → Secrets → New repository secret**. Set the name to
   `THEME_ADMIN_TOKEN_SHA256` and paste the digest as the value. Keep the
   original login token out of GitHub.
3. Deploy a push to `main` or run **Actions → ci → Run workflow** on
   `main`. After the deploy job succeeds, open `https://your-host/admin`
   and unlock the panel using the original token.

Both the main and release workflows use this secret for their shared
deployment target. A nonempty secret takes precedence over the digest in
`$REMOTE_DIR/.env` for that deployment. The workflow leaves the host file
unchanged. Without the secret, Compose uses the host configuration. A
manual Compose recreation also needs the digest supplied locally.

To rotate access, replace the secret with a fresh digest and redeploy.
To disable access, remove the secret and any host digest, then redeploy.
Changing a GitHub secret alone leaves the running container unchanged.
A disabled panel or an insecure request returns `404`. An enabled panel
returns `200` for `/admin` and `401` for an unauthenticated
`GET /api/v1/admin/settings`.

## Reverse proxies

Browser uploads use adaptive request bodies up to 64 MiB. Allow larger
bodies, disable buffering on `/api/v1/upload` and forward the original
client address. Use HTTP/1.1 upstream unless measurements on the target
hardware favor another protocol.

For a manual deployment, replace the example subnet with the proxy network.

```bash
TRUST_PROXY_HEADERS=true
TRUSTED_PROXY_CIDRS="172.18.0.0/16"
```

Use `docker network inspect traefik` to find the exact subnet for Traefik.

This Nginx example terminates TLS and forwards the original scheme.

```nginx
server {
    listen 443 ssl;
    server_name speedtest.example.com v4.speedtest.example.com v6.speedtest.example.com;
    client_max_body_size 70m;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_request_buffering off;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    }
}
```

## IPv4 and IPv6 discovery

The UI deliberately probes both address families on page load so it also works
as a quick public-IP lookup. Configure two single-stack hostnames:

```text
v4.speedtest.example.com.  A     203.0.113.10
v6.speedtest.example.com.  AAAA  2001:db8::10
```

`v4` must have no AAAA record and `v6` must have no A record. Route all three
hosts to the same server:

```bash
TRAEFIK_HOST_RULE='Host(`speedtest.example.com`) || Host(`v4.speedtest.example.com`) || Host(`v6.speedtest.example.com`)'
```

Verify DNS and reachability independently:

```bash
dig A v4.speedtest.example.com
dig AAAA v6.speedtest.example.com
curl -4 https://v4.speedtest.example.com/api/v1/ping
curl -6 https://v6.speedtest.example.com/api/v1/ping
```

A failed single-stack probe displays `Not available` for that family without
preventing the speed test. Make sure HTTP/HTTPS firewall rules permit both IPv4
and IPv6. `/api/v1/ping` is the only API route that allows cross-origin reads;
openByte does not expose configurable generic CORS for the remaining routes.

## Bare-metal service

```ini
[Unit]
Description=openByte Speed Test Server
After=network-online.target

[Service]
User=openbyte
Group=openbyte
WorkingDirectory=/opt/openbyte
ExecStart=/opt/openbyte/openbyte
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
```

Install the binary and create `/opt/openbyte/data` writable by `openbyte`.
The service uses its working directory to resolve relative paths.
Override only the defaults your deployment needs.

| Binary setting | Default | Purpose |
| --- | --- | --- |
| `BIND_ADDRESS`, `PORT` | `0.0.0.0`, `8080` | HTTP listener |
| `DATA_DIR` | `./data` | Persistent SQLite directory |
| `TLS_CERT_FILE`, `TLS_KEY_FILE` | Unset | Supply both PEM files for direct HTTPS |
| `TLS_AUTO_GEN` | `false` | Temporary self-signed localhost certificate for development |
| `HTTP2_ENABLED` | `true` | HTTP/2 over direct TLS |
| `PPROF_ENABLED`, `PPROF_ADDR` | `false`, `127.0.0.1:6060` | Loopback profiling |
| `WEB_ROOT` | Embedded assets | Local asset overrides for development |

Expose only the application port or the required reverse proxy ports.

## High-capacity links

- Prefer direct TLS or a bypass for ping/download/upload when proxy CPU becomes
  the bottleneck.
- Benchmark `HTTP2_ENABLED=false` and Traefik h1/h2 on the target hardware.
- Use host networking only after measuring Docker bridge/NAT overhead.
- Tune socket buffers, RSS queues, IRQ affinity, CPU governor, congestion
  control, and MTU for the actual bandwidth-delay product.

The committed performance harness and prior protocol evidence are documented in
[`test/perf/README.md`](test/perf/README.md).

## Verification and monitoring

```bash
curl -f http://127.0.0.1:8080/health
curl -f 'http://127.0.0.1:8080/api/v1/ping?meta=1'
sudo journalctl -u openbyte -f   # bare metal
docker compose ps               # containers
```

Use `/health` for deployment health checks. The metadata ping verifies the
server name shown in the UI.

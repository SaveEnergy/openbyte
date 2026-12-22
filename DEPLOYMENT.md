# Deployment Guide

openByte exposes the UI and API on one HTTP port, `8080` by default. Web assets
are embedded in the binary.

## Docker

The [quick start](README.md#quick-start) uses Compose and the `edge` tag.
To run the latest release directly with Docker, use a persistent volume.

```bash
docker run --rm -p 8080:8080 -v openbyte-data:/app/data ghcr.io/saveenergy/openbyte:latest
```

Build and run the current checkout:

```bash
cd docker
docker compose -f docker-compose.yaml -f docker-compose.local.yaml up -d --build
```

The Traefik overlay removes the host mapping for port 8080. Use a Compose
client that supports `!reset`. Before starting, check that the rendered
`openbyte` service has no `ports` section. Compose 2.17 silently keeps the
mapping. Upgrade the client if the check shows a published port.

```bash
cd docker
docker compose -f docker-compose.yaml -f docker-compose.traefik.yaml config openbyte
TRAEFIK_HOST_RULE='Host(`speedtest.example.com`)' \
  docker compose -f docker-compose.yaml -f docker-compose.traefik.yaml up -d

# Add -f docker-compose.local.yaml before the Traefik overlay to build locally.
```

The overlay terminates TLS, forwards requests without a buffering middleware,
and defaults the openByte router to the measured-faster `openbyte-h1@file` ALPN policy. Set
`TRAEFIK_TLS_OPTIONS=openbyte-h2@file` only for an intentional comparison.

### Official container contract and upgrades

The published image and bundled Compose service use one fixed internal
contract: plain HTTP on `8080`, with persistent SQLite data at `/app/data`.
The binary supplies the remaining defaults, and Compose forwards only
explicitly configured server, admin digest, branding, proxy, transfer,
rate and retention settings. Change the public port through the host port
mapping for standalone deployments. With Traefik, only the proxy publishes
ports 80 and 443.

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

Direct TLS, its HTTP/2 policy, and loopback pprof remain binary features, not
part of the bundled container contract. An existing custom direct-TLS overlay
must now explicitly declare either `TLS_CERT_FILE` plus `TLS_KEY_FILE` or
`TLS_AUTO_GEN`, optional `HTTP2_ENABLED`, any required certificate mounts, and
an HTTPS-aware healthcheck. A custom pprof deployment must likewise declare its
variables and exposure deliberately. The bare-metal settings below are
unchanged.

## Visual branding

The header logo and primary/secondary test colors can be supplied without
rebuilding the image. For a manual Compose deployment, run these commands from
the repository root. Put a PNG or JPEG logo in the repository-root branding
directory and create `docker/.env` on first setup:

```bash
mkdir -p branding
install -m 0644 /path/to/company-logo.png branding/logo.png
test -f docker/.env || cp .env.example docker/.env
```

Then add the branding values to `docker/.env`:

```dotenv
BRAND_ASSETS_DIR=../branding
BRAND_LOGO_PATH=/app/branding/logo.png
BRAND_PRIMARY_COLOR_DARK="#66E3FF"
BRAND_PRIMARY_COLOR_LIGHT="#00677A"
BRAND_SECONDARY_COLOR_DARK="#FFB45C"
BRAND_SECONDARY_COLOR_LIGHT="#9A4D00"
```

Compose resolves the default `../branding` source relative to
`docker/docker-compose.yaml` and mounts it read-only at `/app/branding`.
Automated deployment instead reads `$REMOTE_DIR/.env`; it leaves
`$REMOTE_DIR/branding` in place but does not upload operator-provided logos.
Supply each color as a dark and light pair in `#RRGGBB` format. At startup,
openByte checks each color against its background. Primary colors require
a contrast ratio of at least 4.5:1 and secondary colors require 3:1.

The logo replaces the header wordmark on the speed test, shared results
and privacy pages. Restart the service after changing a logo file.
To use different logos on light and dark backgrounds, remove
`BRAND_LOGO_PATH` and set both paths below.

```dotenv
BRAND_LOGO_PATH_LIGHT=/app/branding/logo-positive.png
BRAND_LOGO_PATH_DARK=/app/branding/logo-negative.png
```

Place both files in `BRAND_ASSETS_DIR`. `LIGHT` means artwork for a light
background; `DARK` means artwork for a dark background. Both must be PNG or
JPEG, at most 1 MiB each, at most 4096 pixels per dimension and 16 million
pixels total. A single theme path or mixing these paths with `BRAND_LOGO_PATH`
fails startup. The browser follows both manual and system theme changes.
Operator assets in `branding/` and configuration in `.env` files are excluded
from Git and Docker build contexts; provision them privately on the host.

Branding leaves the favicon, metadata, translated product copy and GitHub
attribution in place.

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

| Controls | Effect |
| --- | --- |
| `SERVER_NAME` | Enter 1–200 UTF-8 bytes. New bootstrap requests see the name. Existing shared results keep their recorded name. |
| `PRIVACY_URL`, `IMPRESSUM_URL` | Use separate absolute HTTP(S) links of up to 2,048 UTF-8 bytes each, without credentials. A blank privacy URL restores the bundled technical summary. A blank Impressum URL hides the footer link and disables its redirect. |
| `MAX_TEST_DURATION` | Enter whole seconds. The standard browser test requests up to five seconds per transfer. A shorter cap can reject these requests. |
| `MAX_CONCURRENT_TRANSFERS`, `MAX_CONCURRENT_PER_IP` | The same server-wide and per-IP limits apply independently to downloads and uploads. Existing transfers keep their deadlines and count toward the new limits. |
| `RATE_LIMIT_PER_IP`, `GLOBAL_RATE_LIMIT` | Requests per minute to save or read shared results. Changing either rate refills the public request budgets. The global limit must cover the per-IP limit. If a changed environment creates a conflict on restart, both rates fall back to deployment values. |
| `RESULT_RETENTION_DAYS` | **Retention (days)** sets the maximum age of shared results in whole 24-hour periods, from 1 to 106751. The default is 90. |
| `MAX_STORED_RESULTS` | **Stored results** limits how many shared results the server keeps after deleting expired entries. The default is 10000. |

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

1. Under **Appearance**, select Classic, Nebelwald or Feldberg. Edit the primary (action and
   download) and secondary (upload) colors for light and dark modes. The
   preview uses sample values and runs no transfers. **Use preset** restores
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

## Automated GHCR deployment

Pushes to `main` publish `edge` and commit-SHA images. SemVer tags publish
Linux/macOS amd64/arm64 archives plus `X.Y.Z`, `X.Y`, `X`, and `latest`
multi-architecture images with SBOM and provenance.

Configure these GitHub repository variables:

- `SSH_HOST`, `SSH_USER`, optional `SSH_PORT`
- `SSH_HOST_FINGERPRINT` — expected SHA256 fingerprint of the host's ED25519 key
- `REMOTE_DIR` — deployment directory, for example `/opt/openbyte`
- `GHCR_USERNAME`
- optional `SERVER_NAME`

Configure these secrets:

- `SSH_KEY` — unencrypted deployment key with Docker access
- `GHCR_TOKEN` — token with `read:packages`
- optional `THEME_ADMIN_TOKEN_SHA256` — [admin token digest](#github-actions-admin-access)

Read the fingerprint from a trusted console on the deployment host before
enabling deployment.

```bash
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub -E sha256
```

Create the remote directory and `.env` once:

```bash
mkdir -p /opt/openbyte
cat >/opt/openbyte/.env <<'EOF'
SERVER_NAME="Frankfurt 25G"
TRAEFIK_HOST_RULE="Host(`speedtest.example.com`) || Host(`v4.speedtest.example.com`) || Host(`v6.speedtest.example.com`)"
PRIVACY_URL="https://example.com/privacy"
IMPRESSUM_URL="https://example.com/impressum"
EOF
```

For a public deployment subject to the GDPR, point `PRIVACY_URL` at the
operator's reviewed Article 13 notice. The bundled `/privacy` page describes how
openByte processes data when serving users directly. It covers the default
retention period and omits operator-specific infrastructure.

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

Browser uploads use adaptive request bodies up to 64 MiB. Every proxy must:

- accept bodies larger than 64 MiB;
- disable request buffering on `/api/v1/upload`;
- forward the original client address; and
- use HTTP/1.1 upstream unless target-hardware measurements prove otherwise.

When proxy headers are enabled, restrict trust to the proxy network:

```bash
TRUST_PROXY_HEADERS=true
TRUSTED_PROXY_CIDRS="172.18.0.0/16"
```

For Docker, obtain that exact subnet with `docker network inspect traefik`
instead of trusting a blanket private range.

Minimal Nginx example:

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
Environment="PORT=8080"
Environment="MAX_CONCURRENT_TRANSFERS=200"
Environment="DATA_DIR=/opt/openbyte/data"
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
```

Install the binary, create `/opt/openbyte/data`, enable the service, and expose
only the application port or reverse-proxy ports required by the deployment.

## High-capacity links

- Prefer direct TLS or a bypass for ping/download/upload when proxy CPU becomes
  the bottleneck.
- Keep `MAX_CONCURRENT_TRANSFERS=200` and `MAX_CONCURRENT_PER_IP=64` unless
  deliberately changing server-wide or per-client stream limits.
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

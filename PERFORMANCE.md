# Performance Guide

Measure the HTTP data path before changing it. The browser worker, reverse proxy,
and protocol choice have much larger effects than nanosecond middleware changes.

## Browser throughput

Use [`make perf-compare`](test/perf/README.md#end-to-end-browser-measurements)
to compare HTTP/1.1 and HTTP/2. Local runs share CPU and memory bandwidth
between Chromium and the server. For real links, run the browser harness
on a separate machine against two deployments.

Use `MODE=ui-cpu` in the [browser harness](test/perf/README.md#single-endpoint-and-experimental-modes)
to check whether rendering competes with the transfer worker. Nebelwald
moves both mist layers on the same 50 ms tick on idle and results views
and pauses the full-scene mist reblend while `#testingState` is active so
compositing does not compete with the transfer worker. This keeps the
original 88 and 48 second drift periods whenever the scene is idle or
showing results while freeing GPU/CPU headroom during measurement.

During active measurement, the instrument ring pulse animates `transform`
and `opacity` instead of SVG `stroke-width`, the determinate arc skips
continuous `stroke-dasharray` and `filter` transitions across 100–200 ms
updates, Classic's Aligned dial disables the inherited 60 FPS
`instrumentArcBreathe` opacity loop on its flat progress arc so compositor
and Viz frames track the 100 ms progress ticks, and Feldberg moves its
gondola along the cable with a `translate3d()` transform inside a
size-contained `.landscape` rather than transitioning `top` and `left`. `speedtest.js` coalesces live speed and
progress updates into the same 100 ms tick, while `ui.js` scopes
`--instrument-glow-size` to `#progressRing` and `--phase-progress` to
`.landscape` and the active phase step rather than `#testingState`, steps
the visually-hidden `#progressMeter` in 5% increments (with
`contain: strict`) to avoid forced shadow-DOM progress layouts on every 1%
tick, and caches sparkline dimensions, stroke colors and gradients while
measuring before style writes.

The first stream of each ramp and measurement window starts on a microtask.
This avoids browser delays on nested zero-length timers. Later streams
keep their 20 ms stagger, capped at 250 ms from the start of the window.

The first upload starts at 4 KiB so even a 128 kbps uplink can return a
sample within a one-second ramp. During that single-stream window, each
acknowledged request can grow the next body by up to 16 times. This lets
fast links reach 1 MiB in three requests.

On a one-second ramp with at least five seconds configured for measurement,
the second body grows by at most eight times if the idle estimate covers
the whole first POST and the server took at least 250 ms to read it.
This keeps a stale estimate from turning a slow 4 KiB upload into a
64 KiB probe. The worker uses the server's timing field only for sizing.
Shorter measurements keep the original probe sizes because a different
size can leave no time for a measured POST after warm-up.

When idle latency is missing or too low, small probes can spend most of
the ramp waiting for responses. If the first size estimate falls short of
doubling the initial probe, the first stream also considers doubling each
acknowledged byte count, up to 1 MiB. It limits this alternative
to what the full POST rate could carry in 250 ms, rounding down to a body
size step. The larger of the two estimates sets the next probe. This
extra growth applies only to the initial single-stream ramp.

Waiting for a response after each POST can make a fast, high-latency
connection look slow. For sizing, the worker divides acknowledged bytes
by the sum of first-window request times less idle latency per request.
The fastest completed probe bounds the idle latency used for sizing.
The estimate can raise the sizing rate up to eight times the best observed
ramp rate. The worker divides that rate across streams, budgeting a sixth
of a window per body up to 500 ms. Sizes round up in 1 KiB steps below
64 KiB and 64 KiB steps above it.

On fast HTTP/1.1 links a fixed 1 MiB ramp can require hundreds of POSTs
per second. During ramps and measurements shorter than three seconds,
bodies above 1 MiB must fit in a quarter of the usual time budget at the
observed rate, including response wait. The first stream uses the last
acknowledged POST. Parallel streams divide the best completed ramp rate
by the new stream count. This permits up to 8 MiB on fast HTTP/1.1 links.
HTTP/2 and unknown protocols keep the 1 MiB ceiling because larger requests
can distort adaptive stream selection. Normal measurement caps each body at
64 MiB. If a proxy rejects a larger body with HTTP 413, the worker falls
back to 1 MiB for that run.

Stream selection and reported Mbps still include the response wait.
The result counts only the portion of completed requests overlapping
the post-warm-up measurement. For a one-second upload measurement, the
500 ms warm-up clock starts at the send time of the first POST to succeed.
The response that completes warm-up still contributes no measured bytes.
If a single stream's adjusted idle latency is at least 500 ms and its
planned body would take the whole second at the observed ramp rate,
warm-up uses at most three quarters of that one-second byte budget,
rounded up to a byte. The measured POST keeps its original size and can
finish after the deadline. Only its overlap with the interval counts.
Ramps and longer uploads start warm-up at the first successful response.
Downloads count bytes when a read completes.
A shared deadline stops pending fetches, body reads and network retry waits
across download streams at the end of a window or on early convergence.
Upload retries wait at most until the scheduled window ends. Neither
direction starts a retry with a shortened delay. In-flight uploads can
still finish, and HTTP 429 and 503 keep their separate `Retry-After` waits.
The UI shows positive speeds below 1 Mbps in kbps to keep slow transfers
visible. The API, history data and benchmark results retain Mbps.

Each upload worker grows a random source on demand up to 4 MiB, matching
the server's download source. Larger bodies concatenate immutable Blob
references plus a final slice. Streams share the same body for each window.
The byte pattern repeats beyond 4 MiB, so use an uncompressed path without
deduplicating intermediaries for representative speed tests. The worker
finishes preparing the measurement payload before the measurement timer starts.

## Page delivery

`make build` uses esbuild's Go API at build time. The home page requests
the application bundle and a separately minified `state.js` shared with
direct module imports. The results and privacy pages each request one
script. A worker loads both transfer directions in one module after GO.
The second worker can reuse that response from the browser cache.

The release build also strips CSS whitespace and comments, including in
the theme files used to generate `/branding.css` on every deployment.
It expands the imports in `site.css` in cascade order, trims leading
indentation from the three public HTML pages and inserts versioned links.
The finished files and Go overlay live under `bin/web/`. The overlay
replaces `web/release_files.go` with generated `//go:embed` declarations
and a map of versioned filenames to their revisions. At startup the server
validates the map against the public files without decoding a JSON manifest.
It serves the byte slices directly without copying the filesystem to the heap.
Treat the bytes as read-only, including when slicing for range responses.
Plain `go build` prepares the original sources at startup.
`make dev` serves editable files directly from `web/`.
Compare the same build path on both sides when measuring unrelated changes.

The builder hashes the results and privacy bundles individually. Updating
just the results script leaves the home page scripts cached.

The release build selects translation groups with `import.meta.catalog`.
All three public pages include the common controls in English and German.
Home and shared results also include the metric labels and explanations.
The speed test group includes the test phases and worker errors.
Shared-link messages and the privacy notice stay in their respective
bundles. Keep the conditions on `import.meta.catalog` inline so esbuild
can remove unused groups.
Direct imports, plain Go builds and development keep the complete catalogs.

Only mark a bundle as standalone in `scripts/build-web` if it resolves no
relative imports or worker URLs. The home page shares its revision with
the state module and worker. Unbundled builds keep a single script revision.

Returning visitors can reuse fonts and scene artwork across script and
style changes. Each stylesheet gets its own revision after the shared
preparation step expands the local imports and inserts the versioned font
URLs. Changing a font therefore also invalidates the stylesheets that
reference it. HTML, branding and ping are still fetched on each visit.

Keep the flat imports in cascade order and in the same directory. Use
double-quoted URLs such as `url("fonts/dm-sans-latin.woff2")` and
`url("/themes/nebelwald.webp")` without query strings. The server matches
these references to the preloads even when esbuild removes the quotes.
`WEB_ROOT` uses the original paths directly.

Release builds bundle the admin editor and the speed test translations
used by its preview into one script. The editor stays in `web.ThemeFiles`,
outside the public asset manifest. The server compresses the static admin
HTML, CSS and JavaScript on the first gzip request for each file and reuses
the bytes in memory.
Admin responses retain `Cache-Control: no-store`. Range requests use the
original bytes.

On token submission, the admin editor requests `/api/v1/admin/theme?preview=1`
in parallel with the public home layout and its stylesheet (using the versioned
`site.css` URL on embedded routers and `/site.css` under `WEB_ROOT`).
Authentication failures cancel the layout fetch and discard the preloaded
stylesheet link before unlocking or parsing markup. Publications and resets
also pass `preview=1` to reuse the active snapshot's rendered CSS without a
follow-up preview POST. Switching presets or finishing a logo check still
requests an immediate preview POST; only typing and color picker changes wait
for 140 ms of inactivity. Selecting a preset cancels a pending color update,
and the editor ignores responses for older drafts.

Theme previews and publications reuse the four fixed scene stylesheets.
The first use of each embedded theme stylesheet resolves artwork URLs
against the existing revision map. Only matching font or artwork references
require an output buffer. Embedded and `WEB_ROOT` routers keep separate
copies, so development URLs remain unversioned.
Each edit validates its colors against fixed RGB backgrounds and reuses
validated lowercase hex values when assembling CSS. Glow and ambient
opacities use fixed CSS literals. The stylesheet reflects current logo
visibility. The server lazily builds a second version with the Impressum
link visible. Each request selects the version for the active legal settings.
A preview borrows a private buffer for one response and clears it after
the write. Only buffers up to 32 KiB return to the pool. Publication keeps
an independent, immutable copy.
`BenchmarkThemePreview` measures decoding through response writing after
authentication. Its in-memory writer accepts read deadlines to avoid timing
unsupported-operation errors. `BenchmarkThemeRender` measures publication
before compression or storage. Both alternate two colors per theme.

`BenchmarkAdminTheme` measures repeated editor reads (with and without
`preview=1`) and color changes after authentication. Saves include the SQLite
transaction. The first editor response encodes the presets for that site and
the active palette for that theme snapshot. Later reads reuse both, and
`preview=1` appends the snapshot's rendered CSS using the 32 KiB preview buffer
pool. A new publication can reuse the preset list even when the palette
changes. The server assembles each response in a private buffer and clears it
before reuse.

`BenchmarkAdminSettings` measures repeated reads and conditional saves after
authentication. Saves alternate two server names with the previous response's
`ETag` and include the SQLite write. The server decodes each edit in one pass,
checking that both legal URLs are present and preserving the active retention
period when an older client omits it. Each settings snapshot stores one JSON
response and its `ETag` on first use. Admin responses still use `no-store`.

At startup the server uses the open file's size to reserve space for each
configured logo. It still checks for a byte beyond the 1 MiB limit in case
the file grows. Header inspection and full PNG or JPEG decoding share a
small read buffer.

The server reads deployment logo files one at a time. When restoring a saved
theme or applying an upload, it reuses validation only if the entire image
matches the already validated bytes for that mode. Changed images still
require a full decode. When both images need decoding, the server checks
both headers first. With multiple Go execution slots, the server decodes the
pair concurrently if each image has at least 20,000 pixels and their sum
is at most one million. Smaller images rarely justify a worker. Larger
pairs decode sequentially to limit peak memory.
Both images must pass full validation before publication.

For multipart logo uploads, the server uses the request length to estimate
space for each image. A small first image can leave its buffer available
for the second. Requests of unknown length use bounded streaming reads.
The form and per-image byte limits apply independently of the estimate.

The router shares validated deployment images through read-only snapshots.
Configuration getters that return writable bytes still make independent
copies. On startup the store compares saved images with those snapshots
while scanning the SQLite row. A match keeps the snapshot and avoids a
second copy of the image. A partial logo edit still persists both images
so the override survives removal of the deployment files. The store reads
each retained snapshot directly during the save, without a separate Go
copy for the override.

SQLite prepares palette and logo writes on first use. Both still commit in
one transaction. Logo-only edits can leave the palette page untouched.
SQLite can skip unchanged overflow pages when the row length stays the
same. In newly created `site_logo` tables, each image paired with a sibling
of at least 16,000 bytes gets 65–8,064 bytes of separate zero padding.
This keeps its space constant within each 8,000-byte interval without
changing the image bytes. Crossing an interval or changing the record
header size can still rewrite both images. Existing tables keep their
original layout. `BenchmarkStoreSaveTheme` measures same-length edits and
resizes within and across intervals with a 1 MiB light image in a
file-backed database.

Each validated logo keeps its content type and decimal length with its
image bytes. The two URLs used by `branding.js` select the light or dark
image without parsing a query map. Other queries on paired logos keep
Go's normal decoding and first-value rules. `BenchmarkBrandLogo` exercises
both browser URLs through the router with a published PNG and JPEG.

The server retains one immutable copy of the public assets (about 1 MiB
in the current build). Each embedded text file gets a lazy gzip cache.
The active theme stylesheet uses the same cache mechanism when it
exceeds 1 KiB. Each representation keeps its own `Content-Length`.
Full responses write the selected bytes directly. The router appends
preload links and `Vary: Accept-Encoding` to existing middleware fields
when they have room. Fields that need more space share one allocation
with the other new header values. `BenchmarkEmbeddedFullHeaders` measures
a gzip home page GET after middleware adds three values to each field.

The server prepares the full 4 MiB download source while opening SQLite,
restoring the saved theme and preparing web assets. Theme restoration starts
as soon as SQLite opens. On multiple CPUs, 16 workers each fill a
separate 256 KiB region using 32 KiB reads from `crypto/rand`. With one
CPU the server keeps a single read. Startup waits for all three tasks
before serving requests or reporting a store error.

When `GOMAXPROCS` exceeds one, the server starts loading the host's MIME
database for embedded files while SQLite opens. This can reduce startup
time on hosts with large MIME databases at the cost of some extra CPU.
With one Go execution slot, file types are resolved during route setup.
`WEB_ROOT` resolves them on demand.

The router resolves the embedded home and privacy pages once at startup.
A configured `PRIVACY_URL` still takes precedence over the bundled page.
`BenchmarkPrivacyPage` measures a warm GET to `/privacy` through the full
router. Embedded files have no modification time, so date validators alone
still allow a direct write. The router
checks `If-Match` before `If-None-Match` and both before range selection.
When middleware supplies an ETag, the router can resolve a single matching
tag using strong comparison for `If-Match` and weak comparison for
`If-None-Match`. It also handles wildcards and rules out matches when
neither the tag nor a wildcard appears in the field. Possible matches in
lists and ambiguous syntax still go through `http.ServeContent`.
The same header allocation strategy applies to 304 and 412 responses,
which skip compression even on a cold cache. `BenchmarkEmbeddedConditionalHeaders`
measures a home page 304 with a middleware ETag, `Link` and `Vary` already set.
A successful HEAD still selects the same encoding and length as GET.
Full responses that previously needed
`ServeContent` to check a middleware ETag retain its 32 KiB write limit
and stop on short writes. Embedded requests that reach `ServeContent`
reuse a response wrapper and reader, cleared after each use. Comma-separated
ranges and repeated Range fields keep a private reader because multipart
writes can outlive the handler.
`BenchmarkEmbeddedConditionalBody` measures full conditional responses
with a middleware-supplied ETag that differs from the client's tag.
`BenchmarkEmbeddedConditional` covers warm requests and
`BenchmarkEmbeddedColdConditional` resets the asset cache on every request.

For each configured `PRIVACY_URL` or `IMPRESSUM_URL`, the router calls
`http.Redirect` at startup to prepare the escaped `Location` and HTML body.
Requests get their own headers and keep `Cache-Control: no-store`.
`BenchmarkLegalRedirect` measures both routes with fixed destinations.

Full GETs of the embedded home page advertise both stylesheets,
`openbyte.js`, `state.js` and the metadata ping in a `Link` header.
For Nebelwald and Feldberg the background image hint follows these
requests so the artwork is less likely to delay GO on a slow link.
The HTML retains the same startup URLs for browsers that ignore the
headers and for `WEB_ROOT`. The module runs after parsing and the
readiness check still consumes the metadata ping before enabling GO.

The home page preloads DM Sans and lets CSS request JetBrains Mono.
This keeps the main typeface available early while reducing competition
for bandwidth during startup. The IP addresses may use a fallback font
a little longer on a first visit.

Latency sampling keeps all 24 probes and limits live display updates to
one per 100 ms. Worker progress uses the chunk or POST completion timestamp.

Use the [page-load harness](test/perf/README.md#single-endpoint-and-experimental-modes)
against the embedded binary to compare first and repeat visits.

On `/results/{id}` the embedded server sends the result API URL in its own
`Link` field. The router combines the hints for `site.css`, `branding.css`
and the results module into a second field once at startup.
Browsers can request all four before parsing the font preloads. The
versioned URLs match the HTML. The normal fetch consumes the uncached
result response within the document. The results page keeps its font
preloads after the script.
Check both first contentful paint and result readiness. Background
artwork may still be loading when the numbers appear.

## Curated benchmarks

The [`make perf-bench` suite](test/perf/README.md) covers transfer read/write loops, cached gzip assets, JSON handling,
ping responses, complete upload-handler lifecycle, and SQLite result save/get.
`BenchmarkSpeedTestPing` runs the full router with direct IPv4 and IPv6,
trusted proxies sending `X-Forwarded-For`, `X-Real-IP` or neither header,
and the browser's `?meta=1` bootstrap. It reuses the
response buffer to isolate request handling costs, including security
headers and client IP resolution. Each router pools JSON buffers sized
for an IPv6 address and its escaped server name. The handler clears the
buffer after writing each response. A cold pool or a concurrent burst
can require new buffers.
Measure end-to-end latency separately with a browser.

`BenchmarkDownloadParams` compares the browser's plain decimal query with an
equivalent percent-encoded request. Both use the same duration and chunk
limits. Query parsing runs once per download stream, before the first write.

`BenchmarkLoggingMiddleware` isolates access logging around a handler that
only writes a status. It covers text formatting with output discarded,
disabled logging and a short successful upload that stays quiet.
`BenchmarkDefaultDownloadLog` and `BenchmarkDefaultResultLog` measure the
server's default logger for downloads, result lookups and saves. It
preformats the method, path and status for common transfer, result save
and theme responses. For dynamic GET paths it preformats only the method.
The standard logger supplies the timestamp. Replacement handlers receive
the completion time and all five structured fields on each record.
Uploads that reach the logging threshold or
fail can reuse the address checked for the transfer limit when the handler
and logger share a resolver. Short successful uploads stay quiet.
Access records reuse the source location of the middleware's single log call.
The middleware reuses response writer wrappers across requests.
It clears the writer, resolver and client address before returning a
wrapper to the pool. A cold pool can still allocate.
`BenchmarkRateLimitedAccessLog` adds the results rate limiter and compares
direct IPv4, a single forwarded IPv4 address and a trusted proxy chain.
The access log can reuse the address
that the same resolver picked for the limit check.
`BenchmarkRateLimitRejection` measures a shared page request behind a trusted
proxy after the global bucket empties. Until the earliest possible refill,
the middleware can send a 429 without resolving the address or locking the
limiter. API access logs still resolve the client address when enabled.
`BenchmarkRateLimiterPerIP` measures repeated denials and admissions
before and after another client exhausts its quota.
`BenchmarkRateLimiterDenialBurst` measures a fresh limiter with one
admission and one rejection per client. `BenchmarkRateLimiterDeniedClients`
cycles through 8 to 256 exhausted clients in parallel using address
strings stored separately from the cached keys. Compare multiple
processes to sample different hash seeds. `BenchmarkRateLimiterDenialRenewal`
isolates recording another round of denials for the same clients.
`BenchmarkRateLimitProxyClients` measures concurrent admissions through
a trusted proxy with one, two or four clients. The limiter keeps two
client buckets near the lock and global counter to reduce cache traffic
between cores. Both count toward the same map capacity as other clients.
Cleanup frees each expired bucket for reuse independently.
The limiter stores up to two denials directly and allocates a 64-slot table
when a third address is denied while both are active. On the first collision in
a slot, the limiter attaches a 16-entry overflow group to that record.
Records retain an immutable client address. The limiter renews a matching
record by updating its deadline atomically in nanoseconds relative to
the cache's monotonic start time.
Lookups compare each of at most two records once and require an exact
address match.
A second collision falls back to the locked check. Each denial expires by
the next possible client refill, global refill or cleanup, whichever comes
first. Every admission still holds the lock and spends both tokens.
When both buckets have tokens, a single clock reading can rule out a
refill or cleanup.

`BenchmarkClientIPResolver` covers direct IPv6, single forwarded addresses,
proxy chains with trusted IPv4 and IPv6 hops, and expanded IPv6. The
resolver parses each visited hop with `netip` and unmaps IPv4-mapped
addresses before checking trust. Only the selected address needs a
spelling check. The resolver can reuse canonical IPv4 and common lowercase
IPv6 text. Other forms use `netip` formatting.
Ping copies the selected text into its response.
`BenchmarkRateLimitProxyChain` measures repeated admissions from a trusted
proxy chain. Lookups and the built-in access logger can use the selected
address directly during the request. When that address is part of a larger
header, the limiter copies just the address before storing a bucket or
cached denial. Replacement log handlers also receive a separate copy so
retaining a record cannot keep the entire header alive.

Each `BenchmarkStaticColdGzip` iteration populates a fresh cache of public
text assets. Up to two embedded assets or generated theme stylesheets can
compress at once. Additional cold requests queue, while cache hits bypass
the slots. Weak references let the garbage collector reclaim idle writers.
Each writer reuses up to 32 KiB of output capacity and hands larger buffers
to the cache. `WEB_ROOT` files use a separate pool with 32 KiB input buffers
so slow reads cannot occupy the embedded slots. `BenchmarkWebRootColdGzip`
measures recompression of a changed script from an open file.
`BenchmarkWebRootParallelGzip` rotates concurrent requests across four
files whose compressed responses are already cached.
`BenchmarkWebRootResponse` includes opening the file and checking its metadata.
It measures 304 and 412 responses with an empty gzip cache, a cached gzip
GET, identity GETs with and without a stale date, and a 4 KiB range.
At setup the router builds a native path under `WEB_ROOT` for each
allowlisted embedded name. This uses a little extra memory per router
and avoids joining paths on each request. The server still opens and
checks the file on every request. On Linux it cleans the directory once
and stores each allowlisted path with its terminating NUL. This avoids
copying the path for every `openat` call. The server reads the size and
timestamp from the open descriptor and wraps it in an `os.File` only for body access.
This skips regular-file polling setup and avoids a second open if the
file changes between validation and reading. Other platforms and custom
filesystems use the standard file interface.

Each file reuses its formatted HTTP date for validation and gzip headers
while the modification second stays the same. The date lock covers only
the lookup and formatting.
Gzip invalidation still checks file size and the full timestamp.
When `If-Modified-Since` exactly
matches the current file's HTTP date and no other precondition competes,
the handler returns 304 before choosing an encoding or processing a range.
This also applies to fonts and images. When entity tags determine a 304
or 412, the handler checks competing dates and responds from the open
file's metadata, even on identity and range requests. A failed
precondition takes priority over a 304. For other identity requests,
`http.ServeContent` handles preconditions, ranges and byte limits.
Writers without `io.ReaderFrom`,
including HTTP/2, reuse a copy buffer that grows on demand up to 32 KiB.
The handler clears it after each copy. HTTP/1.1 keeps its native file path.
Each `WEB_ROOT` file publishes its gzip bytes, compressed length and
modification time together. A matching request reads that version without
taking the compression lock. Only misses for the same file serialize, and
a failed read leaves the previous version intact. For gzip GET and HEAD
requests without a range, the handler checks remaining dates with
`http.ParseTime` before compression.
The same tag checks used for embedded assets let the handler skip
compression for known 304 and 412 responses and send cached headers
directly when the conditions pass. These responses group new `Vary`,
`Last-Modified` and gzip header values in one allocation per response.
Each field can grow independently. Existing `Vary` values keep their
order and reuse spare capacity. Unresolved tag lists and content
type or encoding overrides on full responses retain `http.ServeContent`
handling.

`BenchmarkHomeGzipBurst` serves the HTML followed by four concurrent asset
requests. To include writer construction, run a single iteration in a fresh
process after `make build`. Longer runs also measure reuse between cold pages.

```sh
go test -overlay=bin/web/overlay.json ./internal/api -run '^$' -bench '^BenchmarkHomeGzipBurst$' -benchtime=1x -benchmem
```

`BenchmarkAcceptEncoding` isolates gzip negotiation for single and repeated
header lines. The server reads the lines directly, starting with the last.
The last explicit gzip entry takes precedence over any wildcard. Only the
selected entry needs its quality weight parsed. For a single `q=` parameter
the server reads the value directly. It checks standard decimal weights
without floating-point conversion and keeps `strconv.ParseFloat` for other
formats. Repeated parameters still use the final weight.

`BenchmarkEmbeddedAsset` measures warm embedded responses using a reusable
request and response buffer. It isolates handler time and allocations
from network and TLS costs.
`BenchmarkEmbeddedRange` exercises versioned script, font and artwork
requests through the router. After preconditions pass, the router supplies
the embedded content type unless middleware has set or suppressed it.
For a single overlapping byte range, the server can send a 206 directly.
It parses decimal offsets once, checks the signed 64-bit limit, then
clips the end or suffix length to the file size. An open end includes the
rest of the file. `Content-Range` and `Content-Length` share one string
allocation. Lists, repeated fields, `If-Range`, unresolved preconditions,
zero-length suffixes and invalid or unsatisfiable ranges go through
Go's `http.ServeContent`. Single ranges use
the uncompressed embedded bytes in chunks of at most 32 KiB. Multipart
responses use the standard library's MIME stream.
`BenchmarkReturningVisit` runs the three requests that still reach the
server after a browser caches the site assets. It measures the home page,
`/branding.css` and the metadata ping together through the full router.
`BenchmarkSharedResultPage` measures the warm `/results/{id}` HTML response
through the full router, including rate limiting and the preload headers.
The browser fetches the result data separately.
`BenchmarkVersionedAssets` measures eight versioned requests through the
same router with warm server caches, covering scripts, CSS, fonts and theme art.
`BenchmarkUnversionedAssets` measures five requests for plain asset URLs.
The router registers these URLs as literal routes for both embedded files
and `WEB_ROOT`, avoiding a second lookup for a trailing slash. This adds a
one-time cost when the server builds its router. Only embedded files also
get a literal route for the current revision and a wildcard route for older
revisions. Older URLs use `no-store` so tabs opened before a rollout can
still load their worker without caching new bytes under an old URL.
`BenchmarkStoreSaveBurst` times eight simultaneous measurement-only saves
to a file-backed database, including the wait for the last share ID.
`BenchmarkStoreSaveCompetingWriters` splits the same burst across four
independent stores sharing one file. When another writer holds the SQLite
lock, the initial retry delay is 1 ms and backs off to 250 ms. Short waits add
retry attempts under sustained contention. Each operation reuses its own
timer and keeps the original 20-second budget and request cancellation.
When one insert encounters `SQLITE_BUSY`, other result inserts already
queued in the same store can use that conflict for their current attempt.
This also applies when a retry timer has fired but the caller has yet to
run. A conflict observed before the timer fired cannot suppress that retry.
Overlapping inserts spread early retries across the second half of each
delay. The 250 ms cap and final budget wait stay fixed. The first successful
insert wakes retrying callers, each of which still writes its own row.
This saves work during bursts, but a lock released just after a failed
attempt can leave callers waiting until the next retry.
New SQLite databases opened with plain file paths use 2 KiB pages.
SQLite writes whole pages to the WAL for each small insert, so smaller
pages reduce the bytes written per share. Large logo replacements can
touch more pages and trigger checkpoints more often. Existing databases
keep their page size. SQLite URIs and paths with driver options retain
their own settings.

HTTP/2 starts a fresh goroutine for each stream. Even a single HTTP/2 save
uses the store's writer goroutine to reuse its stack for SQLite. HTTP/1.1
can reuse the connection goroutine, so it inserts directly when no other
insert is active. Overlapping saves share the same writer. Each insert
keeps its own request context and commits independently. The caller waits
for the result and handles busy retries so backoff does not stall other writes.

When a client cancels a share request before processing starts or while
its store operation is waiting, the result handler aborts the response
through `net/http`. These cancellations skip the access log and save warning.
An insert that already succeeded keeps its share ID and follows the normal
response path. Storage failures and retry timeouts retain their error responses.

When the grade, both addresses and server name are empty, SQLite uses
an insert with four literal empty strings. The first such save prepares
the statement for reuse. `BenchmarkStoreSave` exercises the full insert
with a grade, IPv4 address and server name in an in-memory database.
`BenchmarkStoreGetParallel` reads 256 different IDs from a file-backed
database using the shared prepared statement. It also reports how often
a lookup waits for a database connection. Four connections let four
direct readers run without that wait. In local four-CPU tests, larger
pools increased write latency under mixed load. Each connection has its
own SQLite page cache. `BenchmarkStoreGetByID` isolates lookups of one ID
in memory.
HTTP/2 streams hand each shared-result lookup to one of two reader
goroutines. This reuses their stacks for SQLite and leaves room in the
four-connection pool for other work. HTTP/1.1 uses its connection
goroutine directly. Both paths pass the request context to SQLite and
wait between busy retries outside the readers.
Each lookup reads SQLite and allocates a result only when a row exists.
On plain UTF-8 databases the query omits column type metadata so the driver
returns the stored timestamp as text. Go's RFC3339 parser reads the UTC
timestamp with nanosecond precision after the reader normalizes its
separator and time zone. SQLite returns the grade, addresses and
server name as one string to reduce column metadata and allocations. When
only the server name is present, SQLite returns it directly unless it starts
with NUL. Otherwise a leading NUL and three byte lengths separate the fields
without losing embedded NULs. This leaves the database format and numeric
measurements intact. Unrecognized timestamps and grades or addresses of 128
bytes or more need a second read using the driver's typed columns.
Other database encodings and paths with query parameters keep separate
typed columns so driver options preserve date-like text.
`BenchmarkGetResult` measures a hit and a miss against a file-backed
database, plus an invalid ID rejected before lookup. It uses a cancellable
request and excludes the router and access log. Fixed result errors and
the health response reuse encoded JSON bytes. Dynamic result and theme
responses finish encoding before sending the status.
`BenchmarkResultJSON` isolates shared result encoding and writing with plain
and HTML-sensitive server names. The handler appends numbers and quoted
strings with `jsontext`, preserves `encoding/json` HTML escaping and falls
back to the standard encoder for invalid UTF-8, non-finite numbers or
invalid timestamps. The result buffer starts at 640 bytes and can grow for
heavily escaped rows. The server clears JSON buffers before reuse and
discards those over 4 KiB.
Each result response allocates its own cache and content type headers
together. `BenchmarkCreatedResult`
isolates the successful save response after SQLite returns. The server
checks the generated ID for eight ASCII letters or digits before inserting
it into the JSON and share URL. The body and headers share one allocation
private to that response.
`BenchmarkDecodeResult` measures a browser result and the same JSON padded
to the 4,096-byte limit. Result and theme requests reuse the JSON decoder's
input buffer and decode fields in one pass. The result decoder matches
canonical keys directly and reads measurements from validated JSON number
tokens. Escaped or case-insensitive keys still match the declared JSON
tags. Go's JSON decoder handles strings, nulls and type errors.
Result saves copy the decoded fields by value and clear the temporary
storage before reuse, including after a partial decode.
For bodies with no declared length, the first
read accepts up to the route's limit without waiting for a full buffer.
For fixed-length bodies within the limit, the first read uses the declared
size as a hint. HTTP/2 bodies declared at 256 bytes or less stream directly.
If a buffered read reveals an invalid field, the handler drains the rest
under the 100 ms cleanup deadline, even when the first read returned only
a fragment. If the drain fails, the decoder replays the drained bytes to
check whether the first JSON value exceeded the limit.
Only whitespace may follow a valid first value. Pooled input buffers
hold up to 4 KiB and clear the bytes they used before reuse.
`BenchmarkStoreCleanupAtCapacity` measures a full retention pass on a
file-backed database containing 10,000 recent results with no excess rows.
`BenchmarkStoreCleanupOverCapacity` restores 2,000 older rows outside the
timer and measures the pass that trims them. SQLite selects the oldest
results by creation time, breaking ties by share ID. The same statement
deletes them by internal rowid without looking up each share ID again.
The retention index covers both ordering columns so SQLite can read the
oldest rows without a temporary sort. Expiry uses the same index by date.
At startup and hourly, cleanup reads the saved retention period or its
deployment default. One read checks the age index for expired results and
compares the inclusive rowid span against the active count cap. When both
limits hold, cleanup leaves the write slot free for saves. Gaps can widen
the span, so a possible overflow still requires an exact count. A failed
probe falls back to both deletion statements. Passes that need trimming
pay for the extra read.
`BenchmarkStoreCleanupLargeAtCapacity` covers 100,000 consecutive rowids.

The expiry statement checks that the retention period still matches the
cutoff. If it changed while waiting for a writer, expiry resumes on the
next pass. The count statement reads the current cap and trims only the
excess remaining after expiry.
If another writer blocks a delete, cleanup checks the committed rows once
before waiting. A pass with nothing to remove can finish while that writer
is active. A failed check or pending work keeps the original retry budget.
Each retry evaluates the delete again, so a count from an earlier read
never determines how many rows to remove. Later commits are eligible for
the next retention pass.
On the first start with an older database, SQLite builds the wider index
before dropping the date-only index. Allow disk space for both during the
upgrade. SQLite can reuse the released pages for future writes.

`BenchmarkUploadHandler` covers IPv4 and IPv6 probes at 4 KiB, plus
64 KiB bodies and 8 MiB uploads over IPv4. The `4KiBClients` case uses a
distinct IPv4 address per parallel worker to exercise multi-client admission.
It includes concurrency checks, deadline setup and teardown. Its in-memory
byte rate measures handler performance. Use loopback tests for network I/O.
Compare allocation counts separately from elapsed time, and use `-cpu=1,4` to
check both serial and concurrent request overhead.

Uploads and downloads track active transfers independently. Each direction
has one atomic counter for its server-wide limit. A seeded hash distributes
addresses across 32 locks. The handler checks the per-IP count and reserves
capacity under the address's lock. Each shard tracks one address inline and
uses a map for overlapping clients. The last release for an IP removes its address.
Transfer limits use parsed addresses, with IPv4-mapped IPv6 counted as
IPv4 and all unparseable clients sharing one separate count. Short
successful uploads skip address formatting when no log entry is needed.

Both handlers reuse fixed JSON bodies for transfer limits, download
validation errors and upload read failures. Each handler prepares its
duration error with the configured maximum at startup. Response headers
remain request-specific.
`BenchmarkTransferAtCapacity` measures rejection with a bodyless request,
excluding upload draining and access logging.
Rejected uploads and invalid JSON requests reuse a limited reader for
body cleanup. The reader drops its reference to the body before reuse.
Cleanup allows 100 ms and reads at most 64 KiB plus one byte to detect
overflow. An incomplete drain aborts only the affected stream on HTTP/2.
`BenchmarkTransferError` measures the handlers with an invalid duration,
an out-of-range chunk size or a failed first upload read.

`BenchmarkLoopbackUpload` in `cmd/openbyte` posts 8 MiB through the full
router over plain HTTP/1.1 and TLS HTTP/2. It uses the binary's HTTP/2
settings and validates the protocol and acknowledged byte count. Use it
alongside the in-memory benchmark when changing read sizes. A 128 KiB
incoming frame cap limits how much data the HTTP/2 stack must assemble
at once. Clients that already send smaller frames may see little change.
Check browser uploads separately with `MODE=upload-blobs`.

`BenchmarkReadUploadBody` drains 4 MiB in 4, 16 and 64 KiB reads. Smaller
reads exercise the cancellation and deadline checks more often. Both
transfer loops use the same remaining-time sample to schedule the next
refresh and calculate the socket's idle deadline. The deadline is capped
at the upload cutoff or the download cutoff plus one second of close
grace. The final flush cannot extend that grace.

An upload reuses its 64 KiB read buffer to encode the JSON acknowledgement
and returns it to the pool after the response write. At the default limit
of 200 simultaneous uploads, active buffers total at most 12.5 MiB.
This excludes idle pooled buffers, socket queues and the HTTP and TLS stacks.

Server uploads rely on the HTTP read deadline. If setting or refreshing it
fails, a pooled timer closes the body at the original cutoff, including any
earlier request deadline. Standalone handlers without a server context arm
that timer immediately. Only timers stopped before expiry return to the pool,
after clearing the body reference. An expired timer stays with its callback
until it finishes.
`BenchmarkUploadServerDeadline` exercises the server path with a 4 KiB
body, a fresh cancellation context per request and a writer that accepts
the deadline. The upload loop checks `Context.Err()` before every read
so polling alone does not allocate a `Done` channel. `BenchmarkUploadHandler`
uses a plain response recorder and exercises the fallback.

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

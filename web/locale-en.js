/** English source catalog. Keys are stable UI concepts, not source sentences. */

const common = {
  "common.skipToMain": "Skip to main content",
  "preferences.title": "Preferences",
  "preferences.language": "Language",
  "preferences.appearance": "Appearance",
  "language.system": "System · {locale}",
  "theme.system": "System",
  "theme.light": "Light",
  "theme.dark": "Dark",

  "preferences.close": "Close preferences",
  "theme.resolved": "System · {mode}",
  "history.remember": "Save recent tests",
  "history.rememberHint": "Up to {limit} in this browser.",
  "history.saved": "{count} of {limit} in this browser.",
  "history.stop": "Turn off saving?",
  "history.clearOne": "This deletes 1 saved test from this browser.",
  "history.clearMany": "This deletes {count} saved tests from this browser.",
  "history.keepResult": "This result stays on screen.",
  "history.keepTests": "Keep tests",
  "history.deleteOne": "Delete 1 test",
  "history.deleteMany": "Delete {count} tests",
  "history.changed": "The saved tests changed. Review them before turning off saving.",
  "history.unavailable": "Couldn’t update history in this browser.",

  "nav.speedTest": "Speed Test",
  "nav.privacy": "Privacy",
  "nav.impressum": "Legal Notice",
};

const measurements = {
  "result.download": "Download",
  "result.upload": "Upload",
  "result.loadedLatencyAdvisory": "Calls and games may lag when the connection is busy.",
  "metric.latency": "Latency",
  "metric.latencyChange": "Change",
  "metric.latencyChangeDescription":
    "Latency under load minus idle latency. A positive value means the connection responds more slowly when busy.",
  "metric.idleLatency": "Idle",
  "metric.jitter": "Jitter",
  "metric.loadedLatency": "Under load",
  "metric.bufferbloat": "Bufferbloat",
  "metric.helpSummary": "What do these numbers mean?",
  "metric.idleLatencyDescription":
    "Round-trip time while the connection is quiet. Lower is better.",
  "metric.jitterDescription":
    "Variation between latency measurements. High jitter can disrupt calls and games.",
  "metric.loadedLatencyDescription":
    "Round-trip time while downloading or uploading. Lower means the connection stays responsive under load.",
  "metric.bufferbloatDescription":
    "How much latency rises under load, graded from A+ to F. Lower grades mean more lag when the connection is busy.",
  "network.publicIpAtTest": "Public IP addresses for this test",
};

const speedTest = {
  "common.error": "Error",
  "common.success": "Success",
  "test.speedTitle": "Speed test",

  "server.connecting": "Connecting…",
  "server.ready": "Ready",
  "server.offline": "Offline",
  "test.heading": "openByte internet speed test",
  "test.startAria": "GO — Start speed test",
  "test.startShort": "GO",
  "test.offlineHint": "Automatically retrying…",
  "network.publicIp": "Public IP addresses",
  "network.detecting": "Detecting…",
  "network.notDetected": "Not available",
  "test.progressAria": "Network measurement in progress",
  "test.idleLatency": "Idle latency",
  "test.live.ping": "Measuring ping",
  "test.live.download": "Downloading",
  "test.live.upload": "Uploading",
  "test.phase.ping": "Ping",
  "test.phase.download": "Download",
  "test.phase.upload": "Upload",
  "test.phaseInProgress": "Overall test progress · {phase}",
  "test.cancel": "Cancel",

  "result.heading": "Test complete",
  "result.traceRange": "{direction} graph. Speeds ranged from {low} to {high}.",
  "network.hide": "Hide",
  "network.show": "Show",
  "network.hideIPs": "Hide IP addresses",
  "network.showIPs": "Show IP addresses",
  "network.hidden": "Hidden",
  "history.current": "This result",
  "history.latest": "Latest",
  "history.compare": "Compare with {time}",
  "history.pick": "Select an earlier test to compare with the latest.",
  "history.pickCurrent": "Select a test to compare with this result.",
  "history.remove": "Delete test from {time}",
  "history.deleteTitle": "Delete saved test?",
  "history.confirm": "Delete the test from {time} from this browser?",
  "history.keepTest": "Keep test",
  "history.deleteItem": "Delete test",
  "history.unchanged": "No visible change",
  "history.deleteFailed": "Couldn’t delete this test.",
  "share.imageFailed": "Couldn’t share the image. Try Save PNG.",
  "share.image": "Share image",
  "language.pending": "Language will change after this test.",
  "language.keep": "The language will change when you leave this result.",
  "history.last": "Last test",
  "history.all": "All tests",
  "history.heading": "Recent tests",

  "action.testAgain": "Test again",
  "action.share": "Share",
  "action.copyLink": "Copy link",
  "history.comparedLabel": "Compared with",
  "history.older": "Older test",
  "history.newer": "Newer test",
  "action.close": "Close",
  "share.link": "Share link",
  "share.result": "Share result",
  "share.download": "Save PNG",
  "share.failed": "Couldn’t create the image.",
  "history.compared": "Compared with {time}",
  "history.was": "was {grade}",
  "share.color": "Card color",
  "share.ocean": "Ocean",
  "share.sunset": "Sunset",
  "share.night": "Night",
  "share.includeIPs": "Include IPs",
  "share.notice": "The link and image will show your public IP addresses.",
  "share.preparing": "Creating link…",
  "share.copied": "Link copied",
  "share.unavailable": "Couldn’t create the link. Please try again.",
  "share.nativeTitle": "openByte Speed Test Result",
  "share.copyPrompt": "Copy this link:",

  "announcement.complete":
    "Speed test complete. Download {download}. Upload {upload}. Latency {latency}.",
  "announcement.completeWithGrade":
    "Speed test complete. Download {download}. Upload {upload}. Latency {latency}. Bufferbloat grade {grade}.",
  "error.testInProgress": "Test already in progress",
  "error.serverNotReady": "Server unavailable. Try again when the connection returns.",
  "error.testFailed": "Speed test failed. Please try again.",
  "worker.unsupported": "This browser cannot run the speed test.",
  "worker.failed": "The speed test stopped. Please try again.",
  "worker.unreadable": "The speed test returned an invalid response.",
  "download.network":
    "Network error during download. Please try again.",
  "upload.network": "Network error during upload. Please try again.",
  "server.overloaded":
    "Server overloaded. Please try again in a moment.",
  "download.noStreams": "Download test failed. Please try again.",
  "upload.noStreams": "Upload test failed. Please try again.",
};

const sharedResult = {
  "meta.shared.title": "openByte — Shared Result",
  "result.sharedHeading": "Test result",
  "result.server": "Server",
  "result.shared": "Shared at",
  "result.loading": "Loading result…",
  "action.runOwnTest": "Run your own test",
  "action.runSpeedTest": "Run a speed test",

  "error.resultNotFound": "Result not found or has expired.",
  "error.resultServer": "Server error while loading result.",
  "error.resultUnavailable": "Unable to load result.",
  "error.resultInvalidPayload": "Invalid result payload.",
  "error.resultRender": "Failed to render result.",
  "error.resultInvalidId": "This result link is invalid.",
  "error.resultTimeout": "Loading the result timed out. Please try again.",
};

const privacy = {
  "privacy.meta.title": "openByte — Privacy",
  "privacy.heading": "Privacy and data handling",
  "privacy.intro":
    "Your browser calculates your speed test result. The server saves the result only when you choose Share link or Copy link. Shared results exclude IP addresses by default.",
  "privacy.updated": "Updated 23 December 2026",
  "privacy.scope.heading": "When you open the test page",
  "privacy.scope.body":
    "The server sees the IP address used for each connection. Before you start a test, your browser sends short requests to check availability and display your public IPv4 and IPv6 addresses where available. The server also uses IP addresses to limit simultaneous transfers and requests to save or view results.",
  "privacy.test.heading": "During a speed test",
  "privacy.test.body":
    "Your browser and the server exchange randomly generated data to measure download and upload speeds. The upload uses test data generated in your browser. The server counts the bytes received and discards the upload. Your browser times small requests to measure latency, how much it varies (jitter) and how it changes under load.",
  "privacy.share.heading": "Sharing a result",
  "privacy.share.body":
    "Share opens a local preview. Choosing Share link or Copy link saves a copy on the server and creates a link. Anyone with the link can see your download and upload speeds, latency, jitter, latency under load, bufferbloat grade, server name and sharing time. Closing the preview clears the IP address choice and leaves the saved copy in place. Your browser creates PNG images locally without saving a result on the server. Select “Include IPs” to show your public IP addresses in both the link and image. Changing this choice creates a separate link the next time you share. Existing links remain unchanged.",
  "privacy.retention.heading": "How long shared links work",
  "privacy.retention.body":
    "The server checks saved results when it starts and every hour after that. It deletes results older than the configured retention period (90 days by default). If too many results remain, it deletes the oldest first. A link stops working when its result is deleted.",
  "privacy.local.heading": "What stays in your browser",
  "privacy.local.body":
    "Your browser remembers your language and appearance choices. Saving recent results is off by default. If you turn it on, this browser keeps up to 10 tests with the time, speeds, idle and loaded latency, jitter and bufferbloat grade for local comparisons. You can delete individual tests. Turning history off asks you to confirm deletion of saved tests. Clearing site data also deletes them all. Copies you shared on the server are separate.",
  "privacy.local.tab":
    "The eye button hides addresses on the start screen for this tab. Address checks still run. When a language change reloads a completed test, the tab briefly keeps the readings and test IP addresses in session storage, even with history off. The page removes that copy on reload.",
  "privacy.logs.heading": "Request logs and limits",
  "privacy.logs.body":
    "To help diagnose errors and slow requests, openByte can log the IP address, request method, path, response status and duration of API requests. The path can include a shared result ID. The access log skips ping requests. The server keeps request counters per IP address in memory and can remove them after 10 minutes of inactivity. Restarting clears the counters.",
  "privacy.tracking.heading": "Cookies and tracking",
  "privacy.tracking.body":
    "openByte serves its own fonts and page assets. It uses no cookies, advertising trackers or third-party analytics.",
};

export const en = Object.freeze({
  ...common,
  ...(import.meta.catalog === "privacy" ? {} : measurements),
  ...(!import.meta.catalog || import.meta.catalog === "speedtest" ? speedTest : {}),
  ...(!import.meta.catalog || import.meta.catalog === "results" ? sharedResult : {}),
  ...(!import.meta.catalog || import.meta.catalog === "privacy" ? privacy : {}),
});

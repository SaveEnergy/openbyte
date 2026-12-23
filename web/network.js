/** Server health, client IP discovery, and network display. */

import { API_BASE, elements, probeSkips, state, TEST_CONFIG } from "./state.js";
import { t } from "./i18n.js";
import { renderIPv6 } from "./presentation.js";
import { fetchWithTimeout, parseJSONOrThrow } from "./utils.js";

const fallbackServerName = "openByte Server";
const LEGACY_PROBE_SKIP_KEY = "openbyte-probe-skip";

// Older releases cached optional probe failures in persistent browser storage.
// The cache is now document-local, so remove that obsolete automatic state.
try {
  localStorage.removeItem(LEGACY_PROBE_SKIP_KEY);
} catch {
  // Storage can be blocked; network discovery must still initialize.
}

/**
 * In-memory negative cache for optional v4./v6. probe hosts. It avoids
 * repeating failed probes during this document's lifetime without writing
 * device storage before the user has made a choice.
 */
const PROBE_SKIP_TTL_MS = 24 * 60 * 60 * 1000;

function shouldSkipProbe(host) {
  const expiry = probeSkips[host];
  if (typeof expiry === "number" && Date.now() < expiry) return true;
  delete probeSkips[host];
  return false;
}

function rememberProbeOutcome(host, reachable, sameOriginOK) {
  if (reachable) {
    delete probeSkips[host];
  } else if (sameOriginOK) {
    probeSkips[host] = Date.now() + PROBE_SKIP_TTL_MS;
  } else {
    // The server itself was unreachable: probably offline, not a missing
    // probe host, so keep probing on the next attempt.
  }
}

function isIdle() {
  return !state.isRunning && state.phase === "idle";
}

export function resolveServerName() {
  return normalizeServerName(state.serverName);
}

function setServerName(name) {
  state.serverName = normalizeServerName(name);
  if (elements.serverName) {
    elements.serverName.textContent = state.serverName;
  }
}

function normalizeServerName(name) {
  const value = typeof name === "string" ? name.trim() : "";
  return value || fallbackServerName;
}

export function renderNetworkState(status) {
  const online = status === "ready";
  state.serverOnline = online;
  const label = t(`server.${status}`);
  if (elements.serverText) elements.serverText.textContent = label;
  // A repeated readiness check shouldn't reannounce the same status.
  if (elements.startStatus && elements.startStatus.textContent !== label) {
    elements.startStatus.textContent = label;
  }
  if (elements.retryHint) elements.retryHint.hidden = status !== "offline";
  elements.serverDot?.classList.toggle("connected", online);
  elements.serverDot?.classList.toggle("error", status === "offline");
  if (elements.startBtn) elements.startBtn.disabled = !online;
  updateNetworkDisplay();
}

function startsWithDigit(value) {
  if (!value || typeof value !== "string") return false;
  const code = value.codePointAt(0);
  return typeof code === "number" && code >= 48 && code <= 57;
}

// Screen privacy is deliberately tab-local. Probes and explicit share
// consent remain independent of what is visible on the start screen.
const MASK_KEY = "openbyte-hide-addresses";

export function initAddressToggle() {
  const button = document.getElementById("addressToggle");
  if (!button) return;
  try {
    state.addressesHidden = sessionStorage.getItem(MASK_KEY) === "true";
  } catch {
    // The control still works for the life of this document.
  }
  const label = document.getElementById("addressToggleLabel");
  function sync() {
    if (label) label.textContent = t(state.addressesHidden ? "network.show" : "network.hide");
    elements.idleNetworkInfo?.classList.toggle("hidden", state.addressesHidden);
    button.setAttribute("aria-expanded", String(!state.addressesHidden));
    button.classList.toggle("masked", state.addressesHidden);
    button.setAttribute("aria-label", t(state.addressesHidden ? "network.showIPs" : "network.hideIPs"));
    updateNetworkDisplay();
  }
  button.addEventListener("click", () => {
    state.addressesHidden = !state.addressesHidden;
    try {
      if (state.addressesHidden) sessionStorage.setItem(MASK_KEY, "true");
      else sessionStorage.removeItem(MASK_KEY);
    } catch {
      // Storage is optional.
    }
    sync();
  });
  sync();
}

export function updateNetworkDisplay() {
  const pending = t(
    state.networkInfo.complete ? "network.notDetected" : "network.detecting",
  );
  const ipv4 = state.networkInfo.ipv4 || pending;
  const ipv6 = state.networkInfo.ipv6 || pending;
  if (elements.idleNetworkIPv4) {
    elements.idleNetworkIPv4.textContent = state.addressesHidden ? t("network.hidden") : ipv4;
  }
  renderIPv6(elements.idleNetworkIPv6, state.addressesHidden ? t("network.hidden") : ipv6);
  if (elements.networkIPv4) elements.networkIPv4.textContent = ipv4;
  renderIPv6(elements.networkIPv6, ipv6);
  if (elements.idleNetworkInfo) {
    elements.idleNetworkInfo.setAttribute(
      "aria-busy",
      state.networkInfo.complete ? "false" : "true",
    );
  }
}

async function discoverAddress(
  url,
  options,
  shouldUpdate = () => true,
  includeServerName = false,
) {
  try {
    const response = await fetchWithTimeout(
      url,
      options,
      TEST_CONFIG.HEALTH_CHECK_TIMEOUT_MS,
    );
    const data = await parseJSONOrThrow(response);
    if (includeServerName) setServerName(data?.server_name);
    if (data.client_ip && shouldUpdate()) {
      const family = data.client_ip.includes(":") ? "ipv6" : "ipv4";
      state.networkInfo[family] = data.client_ip;
      updateNetworkDisplay();
    }
    return true;
  } catch (err) {
    console.debug("IP discovery failed", err);
    return false;
  }
}

export function getNextHopProtocol() {
  try {
    const entries = performance.getEntriesByType("resource");
    for (let i = entries.length - 1; i >= 0; i--) {
      const entry = entries[i];
      if (
        String(entry.name || "").includes(`${API_BASE}/ping`) &&
        entry.nextHopProtocol
      ) {
        return entry.nextHopProtocol;
      }
    }
  } catch (err) {
    console.debug("protocol detection failed", err);
  }
  return "";
}

/** Periodic idle re-check: probe the same-origin ping and update readiness. */
export async function checkServer() {
  const online = await discoverAddress(
    `${API_BASE}/ping`,
    { cache: "no-store" },
    isIdle,
  );
  renderNetworkState(online ? "ready" : "offline");
}

export function detectNetworkInfo() {
  const discoveryGeneration = state.runGeneration;
  const canUpdateStartupAddress = () =>
    state.phase !== "results" &&
    (state.runGeneration === discoveryGeneration ||
      (state.runGeneration === discoveryGeneration + 1 && state.isRunning));
  const sameOriginProbe = discoverAddress(
    `${API_BASE}/ping?meta=1`,
    { cache: "no-store" },
    canUpdateStartupAddress,
    true,
  );
  void sameOriginProbe.then((ready) => {
    renderNetworkState(ready ? "ready" : "offline");
  });
  const probes = [sameOriginProbe];

  const hostname = globalThis.location.hostname;
  const canProbe =
    hostname &&
    hostname !== "localhost" &&
    !hostname.startsWith("v4.") &&
    !hostname.startsWith("v6.") &&
    !hostname.startsWith("[") &&
    !startsWithDigit(hostname);

  const probeOpts = { cache: "no-store", credentials: "omit", mode: "cors" };
  const proto = globalThis.location.protocol;

  const subdomainProbes = [];
  if (canProbe) {
    for (const host of [`v4.${hostname}`, `v6.${hostname}`]) {
      if (shouldSkipProbe(host)) continue;
      subdomainProbes.push(
        discoverAddress(
          `${proto}//${host}${API_BASE}/ping`,
          probeOpts,
          canUpdateStartupAddress,
        ).then((reachable) => ({ host, reachable })),
      );
    }
    probes.push(...subdomainProbes);
  }

  return Promise.allSettled(probes).then(async (results) => {
    const sameOriginOK = await sameOriginProbe.catch(() => false);
    for (const settled of await Promise.allSettled(subdomainProbes)) {
      if (settled.status === "fulfilled") {
        rememberProbeOutcome(
          settled.value.host,
          settled.value.reachable,
          sameOriginOK,
        );
      }
    }
    state.networkInfo.complete = true;
    updateNetworkDisplay();
    return results;
  });
}

import "../theme.js";
import { createSettingsEditor } from "./settings.js";
import { createLogoEditor } from "./logos.js";
import { t } from "../i18n.js";
import { formatLatency, formatLatencyChange, formatSpeed, renderIPv6, renderLatencyTracks } from "../presentation.js";

const $ = (id) => document.getElementById(id);
const de = document.documentElement.lang === "de";
const german = {
  studio: "Administration", lock: "Sperren", token: "Admin-Token",
  intro: "Verwalte das Aussehen und die Einstellungen dieses openByte-Servers.",
  unlock: "Verwaltung entsperren", appearance: "Erscheinungsbild",
  collection: "Serverdesign", colors: "Markenfarben", restore: "Vorgabe laden",
  contrast: "Mindestkontrast von 4,5 für Primärfarben und 3 für Sekundärfarben.",
  logo: "Kopfzeilenlogo", removeLogo: "Logo entfernen", darkOnly: "Dunkle Variante",
  choose: "+ Datei wählen", sameLogo: "Helles Logo für beide Modi verwenden",
  logoHint: "PNG oder JPEG bis je 1 MiB. Eine dunkle Variante ist optional.",
  phone: "Smartphone", preview: "Live-Vorschau", light: "Hell", dark: "Dunkel", ready: "Bereit",
  results: "Ergebnis", save: "Veröffentlichen", reset: "Design zurücksetzen",
  settings: "Servereinstellungen", resetSettings: "Standardwerte", saveSettings: "Speichern",
  settingsIntro: "Änderungen gelten für alle auf diesem Server. Jedes Feld übernimmt den Standardwert der Bereitstellung, bis du es änderst.",
};
if (de) {
  for (const el of document.querySelectorAll("[data-copy]")) {
    el.textContent = german[el.dataset.copy];
  }
  $("preview").title = german.preview;
}

const fields = {
  primaryLight: de ? "Primär · Hell" : "Primary · Light",
  primaryDark: de ? "Primär · Dunkel" : "Primary · Dark",
  secondaryLight: de ? "Sekundär · Hell" : "Secondary · Light",
  secondaryDark: de ? "Sekundär · Dunkel" : "Secondary · Dark",
};
const title = (name) => name[0].toUpperCase() + name.slice(1);
let credential;
let loginController;
let server;
let draft;
let mode = "dark";
let step = "idle";
let preview;
let sheet;
let timer;
let revision = 0;
const logos = createLogoEditor((nextMode) => {
  if (nextMode) mode = nextMode;
  schedulePreview();
});

const settings = createSettingsEditor((method, body, tag) => request(method, body, { resource: "settings", tag }), de);
function selectSection(showSettings) {
  $("studio").hidden = showSettings;
  $("settings").hidden = !showSettings;
  $("appearanceTab").setAttribute("aria-pressed", String(!showSettings));
  $("settingsTab").setAttribute("aria-pressed", String(showSettings));
  if (showSettings) void settings.open();
}
$("appearanceTab").onclick = () => selectSection(false);
$("settingsTab").onclick = () => selectSection(true);

function lock() {
  credential = "";
  loginController?.abort();
  logos.reset();
  if (preview) logos.preview(preview, mode);
  clearTimeout(timer);
  revision++;
  $("token").value = "";
  settings.clear();
  $("sections").hidden = $("settings").hidden = $("studio").hidden = $("lock").hidden = true;
  $("login").hidden = false;
}
$("lock").onclick = () => { lock(); $("token").focus(); };
window.addEventListener("pagehide", lock);

async function request(method, data, { resource = "theme", tag, signal, preview } = {}) {
  const path = "/api/v1/admin/" + resource
    + (method === "POST" ? "/preview" : "")
    + (preview ? "?preview=1" : "");
  const body = resource === "theme" && method === "PUT" ? logos.body(data) : JSON.stringify(data);
  const headers = { Authorization: "Bearer " + credential };
  if (tag) headers["If-Match"] = tag;
  if (typeof body === "string") headers["Content-Type"] = "application/json";
  const res = await fetch(path, {
    method, mode: "same-origin", credentials: "omit", redirect: "error", cache: "no-store",
    headers, body, signal,
  });
  if (!res.ok) {
    const message = (await res.json().catch(() => null))?.error;
    if (res.status === 401) {
      lock();
      $("loginError").textContent = de ? "Ungültiger Admin-Token." : "Invalid admin token.";
    }
    throw new Error(message === "invalid logo" ? "logo" : String(res.status));
  }
  if (resource === "settings") return { ...await res.json(), tag: res.headers.get("ETag") };
  return method === "POST" ? res.text() : res.json();
}

function problem(error) {
  if (error.message === "429") return de ? "Bitte kurz warten." : "Too many requests. Try again shortly.";
  if (["413", "logo"].includes(error.message)) return de ? "Bitte Größe und Format des Logos prüfen." : "Check the logo size and format.";
  if (error.message === "400") return de ? "Bitte Farbformat und Kontrast prüfen." : "Check the color format and contrast.";
  return de ? "Anfrage fehlgeschlagen. Bitte erneut versuchen." : "Request failed. Please try again.";
}

async function fetchLayout(signal) {
  const response = await fetch("/", { mode: "same-origin", credentials: "omit", redirect: "error", signal });
  if (!response.ok) throw new Error();
  return response.text();
}

function preloadPreviewStyle() {
  const frame = $("preview");
  const href = frame.dataset.style;
  if (!href || !frame.contentDocument) return null;
  const link = frame.contentDocument.createElement("link");
  link.rel = "stylesheet";
  link.href = href;
  frame.contentDocument.head.append(link);
  return link;
}

// Use the public layout and styles in a scriptless, inert frame. No worker,
// address probes, history entries, or real shared results are created.
function preparePreview(html, preloaded) {
  if (!html) throw new Error();
  const source = new DOMParser().parseFromString(html, "text/html");
  const frame = $("preview");
  preview = frame.contentDocument;
  preview.documentElement.lang = document.documentElement.lang;
  let reused = false;
  for (const link of source.querySelectorAll('link[rel="stylesheet"]')) {
    const href = link.getAttribute("href");
    if (href === "/branding.css") continue;
    if (preloaded && preloaded.getAttribute("href") === href) {
      reused = true;
      continue;
    }
    preview.head.append(link);
  }
  if (preloaded && !reused) preloaded.remove();
  const app = preview.importNode(source.querySelector(".app"), true);
  app.inert = true;
  for (const el of app.querySelectorAll("[data-i18n]")) el.textContent = t(el.dataset.i18n);
  preview.body.replaceChildren(app);
  sheet = new frame.contentWindow.CSSStyleSheet();
  preview.adoptedStyleSheets = [sheet];
  const set = (id, value) => { preview.getElementById(id).textContent = value; };
  app.querySelector(".server-dot").classList.add("connected");
  app.querySelector(".server-text").textContent = "openByte · Frankfurt am Main";
  app.querySelector("#startBtn").disabled = false;
  app.querySelector(".start-btn-hint").remove();
  for (const prefix of ["idleNetwork", "network"]) {
    set(prefix + "IPv4", "203.0.113.128");
    renderIPv6(preview.getElementById(prefix + "IPv6"), "2001:0db8:3400:1f82:41bc:cc39:8af1:7c56");
  }
  set("downloadResult", formatSpeed(486.2).value);
  set("uploadResult", formatSpeed(84.6).value);
  set("latencyResult", formatLatency(12.4));
  set("jitterResult", formatLatency(1.6));
  set("loadedLatencyResult", formatLatency(21.2));
  set("latencyChangeResult", formatLatencyChange(12.4, 21.2));
  renderLatencyTracks(12.4, 21.2, preview);
  set("bufferbloatResult", "A");
  app.querySelector("#shareBtn").classList.remove("hidden");
  app.querySelector("#testingState .theme-progress").style.setProperty("--phase-progress", ".63");
  // Canvas shows fallback content in a scriptless frame. Use a static sample.
  const svg = preview.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("class", "speed-sparkline");
  svg.setAttribute("viewBox", "0 0 280 44");
  svg.setAttribute("preserveAspectRatio", "none");
  const line = preview.createElementNS(svg.namespaceURI, "path");
  line.setAttribute("d", "M0 42L24 36 42 21 55 25 78 9 110 17 130 10 150 14 178 6 198 11 222 4 240 8 265 5 280 7");
  line.setAttribute("fill", "none");
  line.setAttribute("stroke", "var(--instrument-color)");
  line.setAttribute("stroke-width", "2");
  svg.append(line);
  app.querySelector("#speedSparkline").replaceWith(svg);
}

function press(selector, attribute, value) {
  for (const el of document.querySelectorAll(selector)) {
    el.setAttribute("aria-pressed", String(el.dataset[attribute] === value));
  }
}

// Render at the actual viewport width so media queries, text wrapping and
// viewport units match the selected device even in a narrow admin column.
const devices = { phone: [390, 844], tablet: [768, 1024], desktop: [1440, 900] };
let device = "phone";
function fitPreview() {
  const box = $("previewBox");
  if (!box.clientWidth) return;
  const [width, height] = devices[device];
  const scale = Math.min(1, box.clientWidth / width, 760 / height);
  const frame = $("preview");
  frame.style.width = width + "px";
  frame.style.height = height + "px";
  frame.style.transform = "translateX(-50%) scale(" + scale + ")";
  box.style.height = Math.ceil(height * scale) + "px";
  $("dimensions").textContent = width + " × " + height;
  press("[data-device]", "device", device);
}
new ResizeObserver(fitPreview).observe($("previewStage"));
for (const button of document.querySelectorAll("[data-device]")) {
  button.onclick = () => {
    device = button.dataset.device;
    fitPreview();
    preview.defaultView.scrollTo(0, 0);
  };
}

function showPreview() {
  press("[data-mode]", "mode", mode);
  press("[data-step]", "step", step);
  preview.documentElement.dataset.theme = mode;
  logos.preview(preview, mode);
  const state = ["idle", "results"].includes(step) ? step : "testing";
  preview.body.classList.toggle("results-view", state === "results");
  for (const section of preview.querySelectorAll(".speed-section")) {
    section.classList.toggle("hidden", section.id !== state + "State");
  }
  preview.defaultView.scrollTo(0, 0);
  if (state !== "testing") return;
  const ping = step === "ping";
  const upload = step === "upload";
  const phase = ping ? "measuring" : step + "ing";
  const overall = ping ? 10 * .63 : (upload ? 55 : 10) + 45 * .63;
  preview.querySelector(".theme-progress").style.setProperty("--overall", overall + "%");
  preview.getElementById("progressRing").style.strokeDasharray = (overall / 100 * 565.5) + " 565.5";
  preview.getElementById("testingState").dataset.phase = phase;
  const number = preview.getElementById("speedNumber");
  number.textContent = ping ? "12" : formatSpeed(upload ? 84.6 : 486.2).value;
  preview.getElementById("speedUnit").textContent = ping ? "ms" : "Mbps";
  preview.getElementById("progressMeter").value = overall;
  preview.getElementById("phaseStepPing").dataset.status = ping ? "active" : "done";
  preview.getElementById("phaseValuePing").textContent = ping ? "" : formatLatency(12.4);
  number.className = "speed-number " + phase;
  preview.getElementById("testType").textContent = (ping ? "↔ " : upload ? "↑ " : "↓ ") + t("test.phase." + step);
  preview.getElementById("phaseStepDownload").dataset.status = ping ? "pending" : upload ? "done" : "active";
  preview.getElementById("phaseStepUpload").dataset.status = upload ? "active" : "pending";
  preview.getElementById("phaseValueDownload").textContent = upload ? formatSpeed(486.2).value + " Mbps" : "";
}

function status(message, error = false) {
  $("status").textContent = message;
  $("status").classList.toggle("error", error);
}

function applyPreview(css) {
  sheet.replaceSync(css);
  showPreview();
  const changed = logos.changed() || Object.keys(draft).some((key) => draft[key] !== server.active[key]);
  $("save").disabled = !changed || logos.checking();
  if (changed) status(de ? "Unveröffentlichte Änderungen" : "Unpublished changes");
}

function schedulePreview({ message = "", debounce = false } = {}) {
  const id = ++revision;
  clearTimeout(timer);
  $("save").disabled = true;
  status(message);
  if (debounce) timer = setTimeout(refresh, 140);
  else void refresh();

  async function refresh() {
    try {
      const css = await request("POST", draft);
      if (id !== revision) return;
      applyPreview(css);
    } catch (error) {
      if (id === revision) status(problem(error), true);
    }
  }
}

function selectTheme(theme, message, css) {
  draft = { ...theme };
  press("[data-theme-id]", "themeId", draft.name);
  for (const key of Object.keys(fields)) {
    $(key).value = $(key + "Picker").value = draft[key];
  }
  if (typeof css === "string") {
    ++revision;
    clearTimeout(timer);
    status(message || "");
    applyPreview(css);
    return;
  }
  schedulePreview({ message });
}

for (const [key, label] of Object.entries(fields)) {
  const cell = document.createElement("div");
  const caption = document.createElement("label");
  caption.htmlFor = key;
  caption.textContent = label;
  const box = document.createElement("div");
  box.className = "color";
  const picker = document.createElement("input");
  picker.type = "color";
  picker.id = key + "Picker";
  picker.setAttribute("aria-label", label);
  const hex = document.createElement("input");
  hex.id = key;
  hex.required = true;
  hex.maxLength = 7;
  hex.pattern = "#[0-9a-fA-F]{6}";
  hex.spellcheck = false;
  box.oninput = (e) => {
    if (e.target === picker) hex.value = picker.value;
    if (hex.validity.valid) picker.value = hex.value;
    draft[key] = hex.value.toLowerCase();
    mode = key.endsWith("Light") ? "light" : "dark";
    schedulePreview({ debounce: true });
  };
  box.append(picker, hex);
  cell.append(caption, box);
  $("colors").append(cell);
}

function populate(data, message) {
  server = data;
  logos.reset(server.logo);
  $("published").textContent = (de ? "Aktiv · " : "Published · ") + title(server.active.name);
  $("reset").disabled = !server.customized;
  $("themes").replaceChildren();
  for (const preset of server.presets) {
    const button = document.createElement("button");
    button.type = "button";
    button.dataset.themeId = preset.name;
    button.textContent = title(preset.name);
    button.onclick = () => selectTheme(server.active.name === preset.name ? server.active : preset);
    $("themes").append(button);
  }
  selectTheme(server.active, message, data.css);
}

$("login").onsubmit = async (e) => {
  e.preventDefault();
  if (loginController) return;
  $("loginError").textContent = "";
  credential = $("token").value.trim();
  $("token").value = "";
  const submit = $("login").querySelector("button");
  submit.disabled = true;
  loginController = new AbortController();
  const { signal } = loginController;
  const style = sheet ? null : preloadPreviewStyle();
  try {
    // Fetch only public markup and stylesheet in parallel with auth.
    // Authentication errors take precedence over layout failures, and
    // only an unlocked editor parses or displays the preview.
    const [data, html] = await Promise.all([
      request("GET", undefined, { preview: true, signal }),
      sheet ? null : fetchLayout(signal).catch(() => null),
    ]);
    if (!credential || signal.aborted) {
      style?.remove();
      return;
    }
    if (!sheet) preparePreview(html, style);
    $("login").hidden = true;
    $("sections").hidden = $("lock").hidden = false;
    selectSection(false);
    populate(data);
  } catch (error) {
    style?.remove();
    credential = "";
    if (!signal.aborted) $("loginError").textContent = problem(error);
    loginController.abort();
  } finally {
    loginController = null;
    submit.disabled = false;
  }
};

for (const button of document.querySelectorAll("[data-mode]")) {
  button.onclick = () => { mode = button.dataset.mode; showPreview(); };
}
for (const button of document.querySelectorAll("[data-step]")) {
  button.onclick = () => { step = button.dataset.step; showPreview(); };
}
$("restore").onclick = () => selectTheme(server.presets.find((p) => p.name === draft.name));

async function publish(reset) {
  const id = ++revision;
  clearTimeout(timer);
  $("controls").disabled = $("save").disabled = $("reset").disabled = true;
  status(de ? "Wird gespeichert…" : "Saving…");
  try {
    const data = await request(reset ? "DELETE" : "PUT", reset ? undefined : draft, { preview: true });
    if (id !== revision) return;
    // Refresh the preview even when the new image uses the same public URL.
    preview.querySelector(".brand-logo").removeAttribute("src");
    populate(data, de ? "Gespeichert. Gilt ab dem nächsten Seitenaufruf." : "Published. Applies on the next page load.");
  } catch (error) {
    if (id !== revision) return;
    status(problem(error), true);
    $("reset").disabled = !server.customized;
    $("save").disabled = reset;
  } finally {
    $("controls").disabled = false;
  }
}
$("editor").onsubmit = (e) => {
  e.preventDefault();
  if (!$("save").disabled) void publish(false);
};
$("reset").onclick = () => {
  if (confirm(de ? "Für alle das Standarddesign, die Serverfarben und das Serverlogo wiederherstellen?" : "Restore the deployment's default theme, colors and logo for everyone?")) {
    void publish(true);
  }
};

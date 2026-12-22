const $ = (id) => document.getElementById(id);

function element(tag, text) {
  const node = document.createElement(tag);
  node.textContent = text;
  return node;
}

export function createSettingsEditor(request, de) {
  const form = $("settings");
  const fields = $("settingsFields");
  const save = $("saveSettings");
  const reset = $("resetSettings");
  const reload = $("reloadSettings");
  if (de) reload.textContent = "Aktuelle Werte laden";
  const controls = new Map();
  let state;
  let revision = 0;

  function group(title, description) {
    const section = document.createElement("section");
    const heading = document.createElement("div");
    heading.append(element("h2", title), element("p", description));
    const grid = document.createElement("div");
    grid.className = "settings-grid";
    section.append(heading, grid);
    fields.append(section);
    return grid;
  }

  function field(grid, id, label, env, type = "number") {
    const wrapper = document.createElement("div");
    const caption = element("label", label);
    caption.htmlFor = id;
    const input = document.createElement("input");
    input.id = id;
    input.type = type;
    input.required = type !== "url";
    if (type === "number") {
      input.min = 1;
      input.max = id === "resultRetentionDays" ? 106751 : 2147483647;
    } else {
      input.spellcheck = false;
      input.maxLength = type === "url" ? 2048 : 200;
    }
    const restore = document.createElement("button");
    restore.type = "button";
    restore.onclick = () => {
      input.value = state.defaults[id];
      changed();
      input.focus();
    };
    const meta = document.createElement("div");
    meta.append(element("code", env), restore);
    wrapper.append(caption, input, meta);
    grid.append(wrapper);
    controls.set(id, { input, restore });
  }

  const site = group(de ? "Name und Links" : "Name and links", de
    ? "Ohne Datenschutz-URL erscheint die integrierte technische Zusammenfassung. Ohne Impressum-URL bleibt der Link ausgeblendet."
    : "Leave the privacy URL blank to show the built-in technical summary. Leave the legal notice URL blank to hide its link.");
  field(site, "serverName", de ? "Servername" : "Server name", "SERVER_NAME", "text");
  field(site, "privacyUrl", de ? "Datenschutz-URL" : "Privacy URL", "PRIVACY_URL", "url");
  field(site, "impressumUrl", de ? "Impressum-URL" : "Legal notice URL (Impressum)", "IMPRESSUM_URL", "url");

  const transfers = group(de ? "Transfertests" : "Speed tests", de
    ? "Limits gelten getrennt für Download und Upload. Laufende Transfers werden fortgesetzt. Der Standardtest benötigt bis zu 5 Sekunden pro Transfer."
    : "Limits apply separately to downloads and uploads. Active transfers continue. The default test needs up to 5 seconds per transfer.");
  field(transfers, "maxTestDurationSeconds", de ? "Max. Dauer (Sekunden)" : "Max duration (seconds)", "MAX_TEST_DURATION");
  field(transfers, "maxConcurrentTransfers", de ? "Streams insgesamt" : "Streams server-wide", "MAX_CONCURRENT_TRANSFERS");
  field(transfers, "maxConcurrentPerIp", de ? "Streams pro IP" : "Streams per IP", "MAX_CONCURRENT_PER_IP");

  const results = group(de ? "Geteilte Ergebnisse" : "Shared results", de
    ? "Anfragelimits gelten pro Minute. Beim Start und danach stündlich löscht der Server abgelaufene Ergebnisse. Ist das Speicherlimit noch überschritten, löscht er die ältesten zuerst."
    : "Request limits apply per minute. At startup and then hourly, the server deletes expired results. If the count still exceeds the limit, it deletes the oldest results first.");
  field(results, "rateLimitPerIp", de ? "Anfragen pro IP" : "Requests per IP", "RATE_LIMIT_PER_IP");
  field(results, "globalRateLimit", de ? "Anfragen insgesamt" : "Requests server-wide", "GLOBAL_RATE_LIMIT");
  field(results, "maxStoredResults", de ? "Gespeicherte Ergebnisse" : "Stored results", "MAX_STORED_RESULTS");
  field(results, "resultRetentionDays", de ? "Aufbewahrungsdauer (Tage)" : "Retention (days)", "RESULT_RETENTION_DAYS");

  function status(message, error = false) {
    $("settingsStatus").textContent = message;
    $("settingsStatus").classList.toggle("error", error);
  }

  function draft() {
    const values = {};
    for (const [id, { input }] of controls) {
      values[id] = input.type === "number" ? input.valueAsNumber : input.value.trim();
    }
    return values;
  }

  function changed() {
    const values = draft();
    let dirty = false;
    let error = "";
    for (const [id, { input, restore }] of controls) {
      const value = values[id];
      dirty ||= value !== state.active[id];
      restore.hidden = value === state.defaults[id];
      let issue = "";
      if (input.validity.rangeOverflow) {
        issue = de ? `Höchstens ${input.max} eingeben.` : `Enter a value no greater than ${input.max}.`;
      } else if (id === "globalRateLimit" && value < values.rateLimitPerIp) {
        issue = de ? "Das Gesamtlimit muss mindestens dem IP-Limit entsprechen." : "The server request limit must cover the per-IP limit.";
      } else if (input.type === "text" && (!value || new TextEncoder().encode(value).length > 200)) {
        issue = de ? "Der Servername muss 1 bis 200 Byte lang sein." : "Enter a server name of 1 to 200 bytes.";
      } else if (input.type === "url" && value) {
        const url = URL.parse(value);
        if (!url || !/^https?:\/\//i.test(value) || url.username || url.password || /[\s\\]/.test(value) || new TextEncoder().encode(value).length > 2048) {
          issue = de ? "Bitte eine vollständige HTTP(S)-URL ohne Zugangsdaten eingeben." : "Enter an absolute HTTP(S) URL without credentials.";
        }
      }
      input.setCustomValidity(issue);
      if (!input.validity.valid) error ||= issue || (de ? "Bitte positive ganze Zahlen eingeben." : "Enter positive whole numbers.");
    }
    save.disabled = !dirty || !!error;
    reset.disabled = !state.customized;
    status(error || (dirty ? (de ? "Ungespeicherte Änderungen" : "Unsaved changes") : ""), !!error);
  }

  async function sync(method, values) {
    const id = ++revision;
    reload.hidden = true;
    fields.disabled = save.disabled = reset.disabled = true;
    status(method === "GET" ? (de ? "Laden…" : "Loading…") : (de ? "Speichern…" : "Saving…"));
    try {
      const data = await request(method, values, method === "GET" ? undefined : state.tag);
      if (id !== revision) return;
      state = data;
      fields.disabled = false;
      $("settingsSource").textContent = data.customized
        ? (de ? "Angepasst" : "Customized") : (de ? "Standardwerte" : "Deployment defaults");
      for (const [key, { input, restore }] of controls) {
        input.value = data.active[key];
        const fallback = data.defaults[key] || (de ? "leer" : "blank");
        restore.textContent = (de ? "Standard · " : "Use default · ") + fallback;
        restore.title = restore.textContent;
      }
      changed();
      if (method !== "GET") status(de ? "Einstellungen gespeichert." : "Settings saved.");
    } catch (error) {
      if (id !== revision) return;
      if (error.message === "412" || method === "GET") {
        reload.hidden = false;
        status(error.message === "412"
          ? (de ? "Die Einstellungen wurden geändert. Lade die aktuellen Werte, um deinen Entwurf zu ersetzen." : "Settings changed elsewhere. Load the latest settings to replace this draft.")
          : (de ? "Laden fehlgeschlagen." : "Could not load settings."), true);
        return;
      }
      fields.disabled = false;
      changed();
      status(error.message === "400"
        ? (de ? "Bitte die Eingaben prüfen." : "Check the settings and try again.")
        : (de ? "Anfrage fehlgeschlagen. Bitte erneut versuchen." : "Request failed. Please try again."), true);
    }
  }

  function submit(restore) {
    const values = restore ? state.defaults : draft();
    const warning = [];
    if (restore) warning.push(de ? "Alle Servereinstellungen zurücksetzen? Das Design bleibt erhalten." : "Restore all server settings to deployment defaults? Appearance will stay unchanged.");
    const days = values.resultRetentionDays;
    if (days < state.active.resultRetentionDays) {
      warning.push(de
        ? `Bei der nächsten Bereinigung werden Ergebnisse, die älter als ${days} ${days === 1 ? "Tag" : "Tage"} sind, unwiderruflich gelöscht. Ihre Links werden ungültig.`
        : `The next cleanup will permanently delete results older than ${days} ${days === 1 ? "day" : "days"}. Their links will stop working.`);
    }
    if (values.maxStoredResults < state.active.maxStoredResults) {
      warning.push(de
        ? `Bei der nächsten Bereinigung werden nur die neuesten ${values.maxStoredResults} Ergebnisse behalten. Ältere werden unwiderruflich gelöscht.`
        : `The next cleanup will keep at most ${values.maxStoredResults} results. Older results will be permanently deleted.`);
    }
    if (!warning.length || confirm(warning.join("\n\n"))) void sync(restore ? "DELETE" : "PUT", restore ? undefined : values);
  }
  form.oninput = changed;
  form.onsubmit = (event) => {
    event.preventDefault();
    if (!save.disabled) submit(false);
  };
  reset.onclick = () => submit(true);
  reload.onclick = () => void sync("GET");
  return {
    open() { if (!state) return sync("GET"); },
    clear() {
      revision++;
      state = undefined;
      reload.hidden = true;
      fields.disabled = save.disabled = reset.disabled = true;
      for (const { input, restore } of controls.values()) {
        input.value = restore.textContent = restore.title = "";
        input.setCustomValidity("");
      }
      $("settingsSource").textContent = "";
      status("");
    },
  };
}

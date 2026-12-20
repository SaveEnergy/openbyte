const $ = (id) => document.getElementById(id);

// Keep unpublished files in this tab. The server independently checks the
// complete raster before it can become part of the public theme.
async function imageURL(file) {
  if (!file.size || file.size > 1048576) throw new Error();
  const header = new Uint8Array(await file.slice(0, 8).arrayBuffer());
  const png = [137, 80, 78, 71, 13, 10, 26, 10].every((v, i) => header[i] === v);
  if (!png && !(header[0] === 255 && header[1] === 216 && header[2] === 255)) {
    throw new Error();
  }
  const url = URL.createObjectURL(file.slice(0, file.size, png ? "image/png" : "image/jpeg"));
  try {
    const img = new Image();
    img.src = url;
    await img.decode();
    const { naturalWidth: w, naturalHeight: h } = img;
    if (w > 4096 || h > 4096 || w * h > 16000000) throw new Error();
    return url;
  } catch (error) {
    URL.revokeObjectURL(url);
    throw error;
  }
}

export function createLogoEditor(onChange) {
  const de = document.documentElement.lang === "de";
  let published, selection;
  const uploads = {};
  let generation = 0;
  let checking = false;

  function discard(key) {
    if (uploads[key]) URL.revokeObjectURL(uploads[key].url);
    delete uploads[key];
  }

  function source(mode) {
    if (selection === "wordmark") return "";
    const key = selection === "pair" ? mode : "light";
    return uploads[key]?.url ?? "/branding/logo?theme=" + key;
  }

  function updateImage(img, url) {
    if (!url) img.removeAttribute("src");
    else if (img.getAttribute("src") !== url) img.src = url;
    img.hidden = !url;
  }

  function render() {
    const pair = selection === "pair";
    $("lightLabel").textContent = pair ? (de ? "Hell" : "Light") : (de ? "Beide Modi" : "Both modes");
    $("logoDark").disabled = $("removeLogo").hidden = selection === "wordmark";
    $("sameLogo").hidden = !pair;
    $("logoError").textContent = "";
    updateImage($("lightImage"), source("light"));
    updateImage($("darkImage"), pair ? source("dark") : "");
  }

  function reset(value = "wordmark") {
    generation++;
    checking = false;
    discard("light");
    discard("dark");
    published = selection = value;
    render();
  }

  for (const key of ["light", "dark"]) {
    const input = $(key === "light" ? "logoLight" : "logoDark");
    input.onchange = async () => {
      const file = input.files[0];
      input.value = "";
      if (!file) return;
      const id = ++generation;
      checking = true;
      $("save").disabled = true;
      try {
        const url = await imageURL(file);
        if (id !== generation) return URL.revokeObjectURL(url);
        discard(key);
        uploads[key] = { file, url };
        selection = key === "dark" || selection === "pair" ? "pair" : "single";
        render();
      } catch {
        if (id !== generation) return;
        $("logoError").textContent = de
          ? "Gültiges PNG oder JPEG bis 1 MiB, 4096 px pro Seite und 16 MP auswählen."
          : "Choose a valid PNG or JPEG up to 1 MiB, 4096 px per side and 16 MP.";
      }
      checking = false;
      onChange(key);
    };
  }
  $("removeLogo").onclick = () => {
    generation++;
    checking = false;
    discard("light");
    discard("dark");
    selection = "wordmark";
    render();
    onChange();
  };
  $("sameLogo").onclick = () => {
    generation++;
    checking = false;
    discard("dark");
    selection = "single";
    render();
    onChange();
  };

  function changed() {
    return selection !== published || !!(uploads.light || uploads.dark);
  }

  function body(theme) {
    if (!changed()) return JSON.stringify(theme);
    const json = JSON.stringify({ ...theme, logo: selection });
    if (!uploads.light && !uploads.dark) return json;
    const form = new FormData();
    form.set("theme", json);
    for (const [key, upload] of Object.entries(uploads)) {
      form.set(key, upload.file, key);
    }
    return form;
  }

  function preview(doc, mode) {
    const url = source(mode);
    const img = doc.querySelector(".brand-logo");
    updateImage(img, url);
    img.style.display = url ? "block" : "none";
    doc.querySelector(".brand-wordmark").style.display = url ? "none" : "block";
  }

  return { reset, body, preview, changed, checking: () => checking };
}

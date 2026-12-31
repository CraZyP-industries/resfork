const $ = (s) => document.querySelector(s);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, c => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c]));
let curDir = "";
let selected = null;
let isReadOnly = false;
let statusInfo = null;
let authToken = sessionStorage.getItem("resfork_token") || "";
if (authToken) $("#authOut").hidden = false;

function showMsg(text, ok) { const m = $("#msg"); m.textContent = text; m.className = "msg show " + (ok ? "ok" : "err"); if (ok) setTimeout(() => m.className = "msg", 4000); }
async function api(url, opts) {
  const o = Object.assign({}, opts || {});
  const hdrs = new Headers(o.headers || {});
  if (authToken) hdrs.set("Authorization", "Bearer " + authToken);
  o.headers = hdrs;
  const r = await fetch(url, o);
  if (r.status === 401) {
    const wasLocked = document.body.classList.contains("locked");
    setLocked(true);
    if (signingIn) $("#authErr").textContent = "That access code didn't work. Check it and try again.";
    else if (authToken && !wasLocked) $("#authErr").textContent = "Your sign-in is no longer accepted. Please sign in again.";
    if (!wasLocked) $("#authInput").focus();
    const err = new Error("Authentication required");
    err.auth = true;
    throw err;
  }
  const ct = r.headers.get("content-type") || "";
  const body = ct.includes("json") ? await r.json() : await r.text();
  if (!r.ok) {
    const err = new Error((body && body.error) || ("HTTP " + r.status));
    err.status = r.status;
    err.body = body;
    throw err;
  }
  if (document.body.classList.contains("locked")) { setLocked(false); if (!started) startApp(); }
  return body;
}
const put = (url, data) => api(url, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data || {}) });
const post = (url, data) => api(url, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data || {}) });
const fmtSize = (n) => n >= 1048576 ? (n/1048576).toFixed(1) + " MB" : n >= 1024 ? (n/1024).toFixed(1) + " KB" : n + " B";
const tc = (e) => e.has_finder_info ? esc(e.type || "") : '<span class="muted">—</span>';

// ---------- Navigation: four places named for jobs ----------
const PLACES = { browse: "files", fix: "fix", add: "add", archive: "add", dash: "more", migrate: "more", lookup: "more", hfs: "more", rules: "more" };
const MORE_TOOLS = [
  ["hfs", "Disk images", "Look inside Mac disk images, copy files out, or make new ones.", "disk"],
  ["lookup", "Look up Type/Creator codes", "Find out what a file's Type or Creator code means.", "search"],
  ["rules", "File recognition rules", "Teach ResFork about file types it doesn't know yet.", "rules"],
  ["migrate", "Move old metadata files", "Join hidden Mac information stored in separate companion files.", "meta"],
  ["dash", "Activity and server status", "Recent actions, a quick check of the share, and server settings.", "status"],
];
const ICONS = {
  folder: '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/></svg>',
  file: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4"/></svg>',
  doc: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M6 3h8l4 4v14H6z"/><path d="M14 3v4h4M9 12h6M9 16h6"/></svg>',
  app: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 8h18M8 14l-2 2 2 2M16 14l2 2-2 2"/></svg>',
  archive: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><rect x="3" y="4" width="18" height="5" rx="1"/><path d="M5 9v10a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V9M10 13h4"/></svg>',
  disk: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><rect x="4" y="3" width="16" height="18" rx="2"/><rect x="8" y="3" width="8" height="7"/><path d="M7 15h10v6H7z"/></svg>',
  image: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="9" cy="10" r="2"/><path d="m21 16-5-5-8 8"/></svg>',
  meta: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M4 7h16M4 12h16M4 17h10"/></svg>',
  search: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="11" cy="11" r="6"/><path d="m20 20-4.5-4.5"/></svg>',
  rules: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><path d="M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M20 18h0"/><circle cx="16" cy="6" r="2"/><circle cx="10" cy="12" r="2"/><circle cx="18" cy="18" r="2"/></svg>',
  status: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" aria-hidden="true"><circle cx="12" cy="12" r="9"/><path d="M12 11v6M12 7.5v.5"/></svg>',
};
let currentTab = "browse";
let moreMenuOpen = false;
function renderMoreMenu() {
  const box = $("#moreMenu");
  if (box.childElementCount) return;
  box.innerHTML = MORE_TOOLS.map(([tab, t, d, ic]) => '<button type="button" data-tool="' + tab + '"><span class="ficon">' + ICONS[ic] + '</span><span><span class="t">' + esc(t) + '</span><span class="d">' + esc(d) + '</span></span></button>').join("");
  box.querySelectorAll("[data-tool]").forEach(b => b.onclick = () => showTab(b.dataset.tool));
}
function showTab(name) {
  if (name === "audit") { showTab("fix"); const d = $("#auditDetails"); if (d) { d.open = true; d.scrollIntoView({ block: "start" }); } return; }
  if (name === "more") { showMoreMenu(); return; }
  if (name === "dash" || name === "browse" || name === "migrate" || name === "lookup" || name === "hfs" || name === "rules" || name === "archive" || name === "fix" || name === "add") currentTab = name; else return;
  moreMenuOpen = false;
  ["dash", "browse", "migrate", "lookup", "hfs", "rules", "archive", "fix", "add"].forEach(t => $("#tab-" + t).hidden = t !== currentTab);
  const place = PLACES[currentTab];
  document.querySelectorAll(".places [data-place]").forEach(b => { if (b.dataset.place === place) b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current"); });
  const inMoreTool = place === "more";
  $("#moreMenu").hidden = true;
  $("#subnav").hidden = !inMoreTool;
  if (currentTab === "browse") browse(curDir);
  if (currentTab === "fix") loadFixPage();
  if (currentTab === "add") updateAddDest();
  if (currentTab === "lookup") runLookup();
  if (currentTab === "rules") loadRules();
  if (currentTab === "dash") { loadActivity(); loadQuickAudit(); }
  if (currentTab === "archive" && window.loadArchiveUI) loadArchiveUI();
  window.scrollTo(0, 0);
}
function showMoreMenu() {
  currentTab = "more";
  moreMenuOpen = true;
  renderMoreMenu();
  ["dash", "browse", "migrate", "lookup", "hfs", "rules", "archive", "fix", "add"].forEach(t => $("#tab-" + t).hidden = true);
  $("#moreMenu").hidden = false;
  $("#subnav").hidden = true;
  document.querySelectorAll(".places [data-place]").forEach(b => { if (b.dataset.place === "more") b.setAttribute("aria-current", "page"); else b.removeAttribute("aria-current"); });
  window.scrollTo(0, 0);
}
document.querySelectorAll(".places [data-place]").forEach(b => b.onclick = () => {
  const p = b.dataset.place;
  if (p === "files") showTab("browse");
  else if (p === "more") showMoreMenu();
  else showTab(p);
});
$("#brandLink").onclick = (ev) => { ev.preventDefault(); if (!document.body.classList.contains("locked")) showTab("browse"); };
$("#backToMore").onclick = () => showMoreMenu();
$("#backToAdd").onclick = () => showTab("add");
$("#openArchive").onclick = () => showTab("archive");
let signingIn = false;
let started = false;
function setLocked(on) {
  document.body.classList.toggle("locked", on);
  $("#authCard").hidden = !on;
  if (!on) $("#authErr").textContent = "";
  if (on) { $("#msg").className = "msg"; $("#authOut").hidden = true; }
  else if (authToken) $("#authOut").hidden = false;
}
$("#authForm").onsubmit = async (ev) => {
  ev.preventDefault();
  const code = $("#authInput").value.trim();
  if (!code) { $("#authErr").textContent = "Enter the access code."; $("#authInput").focus(); return; }
  authToken = code;
  sessionStorage.setItem("resfork_token", authToken);
  $("#authErr").textContent = "";
  signingIn = true;
  try {
    await loadStatus();
    if (!document.body.classList.contains("locked")) {
      $("#authInput").value = "";
      $("#authOut").hidden = false;
      loadActivity(); loadQuickAudit();
      showTab(currentTab === "more" ? "browse" : currentTab);
      if (!$("#tab-archive").hidden && window.loadArchiveUI) await loadArchiveUI();
    }
  } finally { signingIn = false; }
};


// ---------- Existing files (HTTP 409) ----------
// Upload, HFS extract, HFS create, HFS fix-icons, and BlueSCSI prep refuse to
// replace an existing file and answer 409. Show that plainly and offer an
// explicit "Replace existing file" button that asks again, then resends with
// overwrite=true. Upload never sends force, because force also replaces
// unpacked output.
function isExistsConflict(e) { return !!e && e.status === 409; }
function existsText(e, what) {
  return (what || "A file with that name") + " already exists, so nothing was written and the existing file was kept.";
}
function offerReplace(box, text, retry) {
  const el = typeof box === "string" ? $(box) : box;
  if (!el) return;
  el.innerHTML = '<div class="replace-box" role="alert"><p>' + esc(text) + '</p>' +
    (isReadOnly ? '' : '<div class="row"><button type="button" class="sec replace-btn">Replace existing file</button><span class="muted small">Asks you to confirm first.</span></div>') +
    '</div>';
  const b = el.querySelector(".replace-btn");
  if (b) b.onclick = async () => {
    if (isReadOnly) return;
    if (!confirm("Replace the existing file? The file that is there now will be overwritten and can't be recovered.")) return;
    b.disabled = true;
    await retry();
  };
  el.scrollIntoView({ block: "nearest" });
}

// ---------- File Upload ----------
async function uploadFile(file, opts) {
  if (!file || isReadOnly) return;
  const o = opts || {};
  const dir = o.dir !== undefined ? o.dir : curDir;
  const unpack = o.unpack !== undefined ? o.unpack : $("#uploadUnpack").checked;
  const btn = $("#btnUpload");
  btn.disabled = true;
  btn.textContent = "Uploading…";
  try {
    const fd = new FormData();
    fd.append("dir", dir);
    fd.append("unpack", unpack ? "true" : "false");
    if (o.overwrite === true) fd.append("overwrite", "true");
    fd.append("file", file, file.name);
    const x = await api("/api/upload", { method: "POST", body: fd });
    const msg = x.unpack ? ("Uploaded " + x.uploaded + " & unpacked -> " + x.unpack.output) : ("Uploaded " + x.uploaded + " (" + fmtSize(x.size) + ")");
    showMsg(msg, true);
    inlineResult("#uploadOut", msg, true);
    browse(curDir);
    loadActivity();
  } catch (e) {
    if (isExistsConflict(e)) {
      const t = existsText(e, '"' + file.name + '" in ' + (dir || "the top folder"));
      showMsg("Upload not saved: a file with that name already exists.");
      offerReplace("#uploadOut", t, () => uploadFile(file, { dir, unpack, overwrite: true }));
    } else {
      showMsg("Upload failed: " + e.message);
      inlineResult("#uploadOut", "Upload failed: " + e.message, false);
    }
  } finally {
    btn.textContent = "Upload File";
    btn.disabled = isReadOnly;
    $("#uploadInput").value = "";
  }
}
$("#btnUpload").onclick = () => { if (!isReadOnly) $("#uploadInput").click(); };
$("#uploadInput").onchange = (ev) => { const f = ev.target.files && ev.target.files[0]; if (f) uploadFile(f); };

// ---------- Direct URL Fetch ----------
async function runFetchURL(ev) {
  ev.preventDefault();
  if (isReadOnly) return;
  const url = $("#fetchUrl").value.trim();
  if (!url) { showMsg("Enter a URL to fetch."); return; }
  const btn = $("#btnFetch");
  btn.disabled = true;
  btn.textContent = "Fetching…";
  try {
    const x = await post("/api/fetch", {
      url,
      dir: curDir,
      unpack: $("#fetchUnpack").checked,
      auto_fix: $("#fetchFix").checked,
    });
    let msg = x.unpack
      ? ("Fetched " + x.fetched + " & unpacked -> " + x.unpack.output)
      : ("Fetched " + x.fetched + " (" + fmtSize(x.size) + ")");
    if (x.fix && x.fix.fixed > 0) {
      msg += " · fixed " + x.fix.fixed + " file(s)";
    }
    showMsg(msg, true);
    inlineResult("#fetchOut", msg, true);
    $("#fetchUrl").value = "";
    browse(curDir);
    loadActivity();
  } catch (e) {
    showMsg("Fetch failed: " + e.message);
    inlineResult("#fetchOut", "Download failed: " + e.message, false);
  } finally {
    btn.textContent = "Fetch URL";
    btn.disabled = isReadOnly;
  }
}
$("#fetchForm").onsubmit = runFetchURL;
$("#authOut").onclick = () => {
  authToken = "";
  sessionStorage.removeItem("resfork_token");
  $("#authOut").hidden = true;
  selected = null;
  loadStatus();
};
function applyReadOnlyUI() {
  $("#roBadge").hidden = !isReadOnly;
  $("#roBanner").hidden = !isReadOnly || document.body.classList.contains("locked");
  document.querySelectorAll("[data-ro-reason]").forEach(el => el.hidden = !isReadOnly);
  ["#fixFolderApply"].forEach(sel => { const el = $(sel); if (el && isReadOnly) el.disabled = true; });
  const addNote = $("#addRoNote"); if (addNote) addNote.hidden = !isReadOnly;
  ["#btnSet", "#btnSaveFlags", "#btnFix", "#btnFixIcons", "#btnUnpack", "#btnPack", "#btnUpload", "#uploadUnpack", "#fetchUrl", "#fetchUnpack", "#fetchFix", "#btnFetch", "#migApply", "#hfsExtract", "#hfsFixIconsBtn", "#hfsCreateBtn", "#bsBtn", "#ruleAddBtn"].forEach(sel => {
    const el = $(sel);
    if (el && isReadOnly) el.disabled = true;
  });
  if ($("#rulesSave") && (isReadOnly || !rulesWritable)) $("#rulesSave").disabled = true;
  if (window.refreshArchiveUI) refreshArchiveUI();
}

// ---------- Resource Fork & Icons ----------
function isPictureFile(f) {
  const t = (f && f.type) || "";
  const n = ((f && f.name) || "").toLowerCase();
  return t === "PICT" || t === "PNTG" || /\.(pict|pct|mac|pntg)$/.test(n);
}

async function loadRsrc(path) {
  const box = $("#rsrcBox");
  if (!box) return;
  box.innerHTML = '<h2 style="margin-top:14px">Resources &amp; Icons</h2><p class="muted">Loading resource fork…</p>';
  try {
    const x = await api("/api/rsrc?path=" + encodeURIComponent(path));
    const pics = x.pictures || [];
    if (!x.has_resource_fork && !pics.length) { box.innerHTML = ""; return; }
    let h = '<h2 style="margin-top:14px">Resources &amp; Icons</h2>';
    const pills = (x.types || []).map(t => '<span class="pill mono">' + esc(t.type) + ': ' + t.count + '</span>').join(" ");
    h += '<p class="muted"><b>' + x.count + '</b> resource' + (x.count === 1 ? '' : 's') + ' (' + fmtSize(x.size) + ')</p><div class="row">' + pills + '</div>';
    if (x.icons && x.icons.length) {
      h += '<div class="icon-grid">' + x.icons.map(ic =>
        '<div class="icon-tile"><img class="mac-icon" src="' + esc(ic.data_url) + '" width="' + (ic.width * 2) + '" height="' + (ic.height * 2) + '" alt="' + esc(ic.type + ' #' + ic.id) + '">' +
        '<span class="mono" style="font-size:11px">' + esc(ic.type) + ' #' + ic.id + '</span>' +
        (ic.name ? '<span class="muted" style="font-size:11px">' + esc(ic.name) + '</span>' : '') + '</div>'
      ).join("") + '</div>';
    }
    const meta = [];
    (x.versions || []).forEach(v => meta.push('<div><b>vers #' + v.id + ':</b> ' + esc(v.long || v.short || (v.major + "." + v.minor + "." + v.bugfix)) + ' <span class="muted">(' + esc(v.stage) + ')</span></div>'));
    (x.bundles || []).forEach(b => meta.push('<div><b>BNDL #' + b.id + ':</b> owner <span class="mono">' + esc(b.owner) + '</span>' + (b.file_types && b.file_types.length ? ' — types: <span class="mono">' + esc(b.file_types.join(", ")) + '</span>' : '') + '</div>'));
    if (meta.length) h += '<div class="rsrc-meta">' + meta.join("") + '</div>';
    if (pics.length) {
      h += '<div class="picture-list">' + pics.map(pc => {
        const label = pc.kind + (pc.source === 'resource' ? ' resource #' + pc.id : ' file') +
          (pc.name ? ' ' + pc.name : '');
        const size = pc.width ? (' <span class="muted">(' + pc.width + 'x' + pc.height + (pc.version ? ', PICT v' + pc.version : '') + ')</span>') : '';
        const note = pc.note ? '<div class="muted small">' + esc(pc.note) + '</div>' : '';
        const img = pc.data_url ? '<div><img class="mac-picture" src="' + esc(pc.data_url) + '" alt="' + esc(label) + '" style="max-width:100%;image-rendering:pixelated;background:#fff"></div>' : '';
        return '<div class="picture-row"><div><span class="mono"><b>' + esc(label) + '</b></span>' + size + '</div>' + img + note + '</div>';
      }).join("") + '</div>';
    }
    if (x.sounds && x.sounds.length) {
      h += '<div class="sound-list">' + x.sounds.map(s => {
        const ch = s.channels === 2 ? 'stereo' : (s.channels === 1 ? 'mono' : '');
        const specs = [s.sample_rate ? (s.sample_rate + ' Hz') : '', s.bits_per_sample ? (s.bits_per_sample + '-bit') : '', ch, s.duration_ms ? (s.duration_ms + ' ms') : ''].filter(Boolean).join(' · ');
        const player = s.wav_data_url
          ? '<audio controls preload="none" src="' + esc(s.wav_data_url) + '"></audio>'
          : '<span class="muted">' + esc(s.note || 'Unavailable') + '</span>';
        return '<div class="sound-row"><div><span class="mono"><b>snd #' + s.id + '</b></span>' +
          (s.name ? ' ' + esc(s.name) : '') +
          (specs ? ' <span class="muted">(' + esc(specs) + ')</span>' : '') +
          '</div>' + player + '</div>';
      }).join("") + '</div>';
    }
    if (x.texts && x.texts.length) {
      h += '<div class="text-list">' + x.texts.map(t => {
        const badges = [fmtSize(t.length)];
        if (t.has_styl) badges.push('styled');
        if (t.truncated) badges.push('truncated preview');
        return '<details class="text-card"><summary><span class="mono">TEXT #' + t.id + '</span>' +
          (t.name ? ' ' + esc(t.name) : '') +
          ' <span class="muted">(' + esc(badges.join(', ')) + ')</span></summary>' +
          '<pre class="text-pre">' + esc(t.text || "") + '</pre></details>';
      }).join("") + '</div>';
    }
    if (x.resources && x.resources.length) {
      h += '<div class="scroll" style="max-height:260px;overflow-y:auto"><table><thead><tr><th>Type</th><th>ID</th><th>Name</th><th>Size</th><th>Preview</th></tr></thead><tbody>' +
        x.resources.map(r => '<tr><td class="mono code">' + esc(r.type) + '</td><td class="mono">' + r.id + '</td><td>' + esc(r.name || "") + '</td><td>' + fmtSize(r.size) + '</td><td>' + esc(r.preview || "") + '</td></tr>').join("") +
        '</tbody></table></div>';
    }
    box.innerHTML = h;
  } catch (e) {
    box.innerHTML = '<h2 style="margin-top:14px">Resources &amp; Icons</h2><p class="muted">Could not parse resource fork: ' + esc(e.message) + '</p>';
  }
}

// ---------- Custom Rules Editor ----------
let customRules = [];
let rulesWritable = false;
let editingRuleIdx = -1;
function rulesMsg(text, ok) { const m = $("#rulesMsg"); m.textContent = text; m.className = text ? ("msg show " + (ok ? "ok" : "err")) : "msg"; }
function renderRulesTable() {
  const wrap = $("#rulesTableWrap");
  if (!customRules.length) {
    wrap.innerHTML = '<p class="muted">No custom rules yet. Add one below and press Save Rules.</p>';
  } else {
    wrap.innerHTML = '<div class="scroll"><table class="stack rules-table"><thead><tr><th>Name</th><th>Type</th><th>Creator</th><th>Extensions</th><th>Magic / Hex</th><th>Offset</th><th>Actions</th></tr></thead><tbody>' +
      customRules.map((r, i) => '<tr><td>' + esc(r.name || "") + '</td><td class="mono code">' + esc(r.type) + '</td><td class="mono code">' + esc(r.creator) + '</td>' +
        '<td class="mono">' + esc((r.extensions || []).join(", ")) + '</td><td class="mono">' + esc(r.magic || (r.magic_hex ? "0x" + r.magic_hex : "")) + '</td>' +
        '<td class="mono">' + (r.offset || 0) + '</td><td style="white-space:nowrap">' +
        '<button type="button" class="mini" data-redit="' + i + '">Edit</button>' +
        '<button type="button" class="mini" data-rdel="' + i + '"' + (isReadOnly ? ' disabled' : '') + '>Delete</button></td></tr>').join("") +
      '</tbody></table></div>';
    wrap.querySelectorAll("[data-redit]").forEach(b => b.onclick = () => startEditRule(+b.dataset.redit));
    wrap.querySelectorAll("[data-rdel]").forEach(b => b.onclick = () => {
      customRules.splice(+b.dataset.rdel, 1);
      if (editingRuleIdx >= 0) cancelEditRule();
      renderRulesTable();
      $("#rulesSave").disabled = isReadOnly || !rulesWritable;
    });
  }
  applyReadOnlyUI();
}
function startEditRule(i) {
  const r = customRules[i];
  if (!r) return;
  editingRuleIdx = i;
  $("#ruleFormTitle").textContent = "Edit rule #" + (i + 1);
  $("#ruleAddBtn").textContent = "Update rule";
  $("#ruleCancelBtn").hidden = false;
  $("#rlName").value = r.name || "";
  $("#rlType").value = r.type || "";
  $("#rlCreator").value = r.creator || "";
  $("#rlExt").value = (r.extensions || []).join(", ");
  $("#rlMagic").value = r.magic || "";
  $("#rlHex").value = r.magic_hex || "";
  $("#rlOffset").value = String(r.offset || 0);
}
function cancelEditRule() {
  editingRuleIdx = -1;
  $("#ruleFormTitle").textContent = "Add custom rule";
  $("#ruleAddBtn").textContent = "Add rule";
  $("#ruleCancelBtn").hidden = true;
  ["#rlName", "#rlType", "#rlCreator", "#rlExt", "#rlMagic", "#rlHex"].forEach(s => $(s).value = "");
  $("#rlOffset").value = "0";
}
async function loadRules() {
  rulesMsg("");
  try {
    const x = await api("/api/rules");
    customRules = x.rules || [];
    rulesWritable = !!x.writable;
    $("#rulesMeta").innerHTML = 'Built-in rules: <b>' + x.builtin_count + '</b> &nbsp;|&nbsp; Custom rules file: <span class="mono">' +
      esc(x.rules_file || "(not configured — start with --rules /etc/retronas/resfork/rules.json)") + '</span>';
    $("#rulesSave").disabled = isReadOnly || !rulesWritable;
    renderRulesTable();
  } catch (e) { rulesMsg("Failed to load rules: " + e.message); }
}
$("#ruleCancelBtn").onclick = cancelEditRule;
$("#rulesReload").onclick = loadRules;
$("#ruleForm").onsubmit = (ev) => {
  ev.preventDefault();
  rulesMsg("");
  const typ = $("#rlType").value;
  const cre = $("#rlCreator").value;
  if (typ.length !== 4 || cre.length !== 4) { rulesMsg("Type and Creator must be exactly 4 characters."); return; }
  const exts = $("#rlExt").value.split(",").map(s => s.trim()).filter(Boolean).map(s => s.startsWith(".") ? s : "." + s);
  const magic = $("#rlMagic").value;
  const magicHex = $("#rlHex").value.trim();
  const offset = parseInt($("#rlOffset").value || "0", 10) || 0;
  if (!exts.length && !magic && !magicHex) { rulesMsg("Provide at least one extension, magic string, or magic hex."); return; }
  const rule = { type: typ, creator: cre };
  if ($("#rlName").value.trim()) rule.name = $("#rlName").value.trim();
  if (exts.length) rule.extensions = exts;
  if (magic) rule.magic = magic;
  if (magicHex) rule.magic_hex = magicHex;
  if (offset) rule.offset = offset;
  if (editingRuleIdx >= 0) { customRules[editingRuleIdx] = rule; cancelEditRule(); }
  else { customRules.push(rule); cancelEditRule(); }
  renderRulesTable();
  if (rulesWritable && !isReadOnly) $("#rulesSave").disabled = false;
  rulesMsg("Rule staged. Press Save Rules to write to disk and reload.", true);
};
$("#rulesSave").onclick = async () => {
  rulesMsg("");
  try {
    const x = await put("/api/rules", { rules: customRules });
    customRules = x.rules || [];
    renderRulesTable();
    rulesMsg("Saved " + x.count + " custom rule(s) and reloaded matcher.", true);
  } catch (e) { rulesMsg("Save failed: " + e.message); }
};

// ---------- Type/Creator Lookup ----------
let lkRows = [];
const showCode = (c) => c ? '<span class="mono code">' + esc(c) + '</span>' : '<span class="muted">—</span>';
async function runLookup() {
  const p = new URLSearchParams();
  const add = (k, v) => { if (v !== "") p.set(k, v); };
  add("q", $("#lkQ").value.trim());
  add("type", $("#lkType").value);
  add("creator", $("#lkCreator").value);
  add("ext", $("#lkExt").value.trim());
  add("group", $("#lkGroup").value);
  if ($("#lkIC").checked) p.set("ignore_case", "1");
  p.set("limit", $("#lkLimit").value);
  const sum = $("#lkSummary");
  sum.textContent = "Searching…";
  try {
    const x = await api("/api/lookup?" + p.toString());
    lkRows = x.entries || [];
    if (!x.total_matches) { sum.textContent = "No matches."; $("#lkOut").innerHTML = ""; return; }
    sum.textContent = "Showing " + x.returned + " of " + x.total_matches + " match" + (x.total_matches === 1 ? "" : "es") +
      (x.total_matches > x.returned ? " (narrow the search or raise the limit to see more)" : "");
    $("#lkOut").innerHTML = '<table id="lkTable" class="stack"><thead><tr><th>Type</th><th>Creator</th><th>Extensions</th><th>App</th><th>Description</th><th>Group</th><th>Actions</th></tr></thead><tbody>' +
      lkRows.map((e, i) => '<tr><td data-label="Type">' + showCode(e.type) + '</td><td data-label="Creator">' + showCode(e.creator) + '</td><td class="mono" data-label="Extensions">' + esc((e.extensions || []).join(", ")) + '</td><td data-label="App">' +
        esc(e.app || "") + (e.publisher && e.publisher !== e.app ? ' <span class="muted">(' + esc(e.publisher) + ')</span>' : '') + '</td><td data-label="Description">' + esc(e.description || e.name || "") +
        (e.category ? ' <span class="pill">' + esc(e.category) + '</span>' : '') + '</td><td data-label="Group">' + esc(e.group || "") + '</td><td data-label="Actions">' +
        '<button type="button" class="mini" data-use="' + i + '" title="' + (selected ? 'Fill the Set Type/Creator form for ' + esc(selected) : 'Copies TYPE/CREA (no file selected in the inspector yet)') + '">Use for open file</button>' +
        '<button type="button" class="mini" data-copy="' + i + '">Copy</button></td></tr>').join("") + '</tbody></table>';
    $("#lkOut").querySelectorAll("[data-use]").forEach(b => b.onclick = () => useInInspector(lkRows[+b.dataset.use]));
    $("#lkOut").querySelectorAll("[data-copy]").forEach(b => b.onclick = () => copyTC(lkRows[+b.dataset.copy]));
  } catch (e) { sum.textContent = ""; $("#lkOut").innerHTML = ""; showMsg("Lookup failed: " + e.message); }
}
$("#lookupForm").onsubmit = (ev) => { ev.preventDefault(); runLookup(); };
$("#lkGroup").onchange = runLookup;
$("#lkLimit").onchange = runLookup;
$("#lkIC").onchange = runLookup;
$("#lkClear").onclick = () => { ["#lkQ", "#lkType", "#lkCreator", "#lkExt"].forEach(s => $(s).value = ""); $("#lkGroup").value = ""; $("#lkIC").checked = false; $("#lkLimit").value = "50"; runLookup(); };
const tcText = (e) => (e.type || "") + "/" + (e.creator || "");
async function copyTC(e) {
  const text = tcText(e);
  try {
    if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(text);
    else {
      const ta = document.createElement("textarea"); ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
      document.body.appendChild(ta); ta.select(); document.execCommand("copy"); ta.remove();
    }
    showMsg("Copied " + text, true);
  } catch (err) { showMsg("Copy failed; the codes are " + text); }
}
async function useInInspector(e) {
  if (!selected) { await copyTC(e); showMsg("No file is open in Files, so " + tcText(e) + " was copied instead. Open a file in Files first to fill in its codes.", true); return; }
  const path = selected;
  showTab("browse");
  await inspect(path);
  const t = $("#tcType"), c = $("#tcCreator");
  if (!t || !c) { showMsg("Could not open " + path + " in the inspector"); return; }
  t.value = e.type || ""; c.value = e.creator || "";
  t.focus();
  const adv = $("#advDetails"); if (adv) adv.open = true;
  showMsg("Filled " + tcText(e) + " for " + path + ". Press Set Type/Creator to save.", true);
}

async function loadStatus() {
  try {
    const s = await api("/api/status");
    if ($("#msg").textContent.startsWith("Status failed: ")) { $("#msg").textContent = ""; $("#msg").className = "msg"; }
    const items = [["Status", s.status], ["Version", s.version], ["Backend", s.backend], ["Watched dir", s.watch_enabled ? s.watch_dir : "(disabled)"],
      ["Share root", s.root], ["Auto fix-tc", s.auto_fix_tc ? "on" : "off"], ["Poll interval", s.poll_interval], ["Uptime", s.uptime], ["Listen", s.listen],
      ["Mode", s.read_only ? "Read-Only" : "Read/Write"], ["Auth", s.auth_enabled ? "Enabled" : "Off"]];
    statusInfo = s;
    isReadOnly = !!s.read_only;
    applyReadOnlyUI();
    $("#status").innerHTML = items.map(([k,v]) => '<div class="card"><div class="k">' + esc(k) + '</div><div class="v mono">' + esc(v) + '</div></div>').join("");
  } catch (e) { if (!e.auth) showMsg("Couldn't reach the ResFork server: " + e.message); }
}
async function loadActivity() {
  try {
    const a = await api("/api/activity");
    const rows = a.events.slice(0, 50).map(e => '<tr><td class="mono">' + esc(new Date(e.time).toLocaleTimeString()) + '</td><td>' + esc(e.action) + '</td><td class="mono">' + esc(e.path) + '</td><td class="lvl-' + esc(e.level) + '">' + esc(e.detail) + '</td></tr>');
    $("#activity tbody").innerHTML = rows.join("") || '<tr><td colspan="4" class="muted">No activity yet.</td></tr>';
  } catch (e) { /* ignore */ }
}
function auditHTML(rep) {
  const counts = Object.entries(rep.counts || {}).sort((a,b) => b[1]-a[1]).map(([k,v]) => '<span class="pill">' + esc(k) + ': ' + v + '</span>').join(" ");
  let h = '<p><b>' + rep.files_scanned + '</b> files, <b>' + rep.dirs_scanned + '</b> directories, <b>' + rep.issue_count + '</b> issues</p><div class="row">' + counts + '</div>';
  if (rep.issues && rep.issues.length) {
    h += '<div class="scroll"><table><thead><tr><th>Kind</th><th>Path</th><th>Detail</th></tr></thead><tbody>' +
      rep.issues.slice(0, 500).map(i => '<tr><td>' + esc(i.kind) + '</td><td class="mono">' + esc(i.path || "/") + '</td><td>' + esc(i.detail) + '</td></tr>').join("") + '</tbody></table></div>';
  }
  return h;
}
async function loadQuickAudit() {
  try { $("#quickaudit").innerHTML = auditHTML(await api("/api/audit?path=")); }
  catch (e) { $("#quickaudit").textContent = "Audit failed: " + e.message; }
}

// ---------- Files: plain list ----------
let showSidecars = false;
let lastBrowse = null;
let folderIssues = {};
let browseSeq = 0;
const parentOf = (p) => { const i = String(p || "").lastIndexOf("/"); return i >= 0 ? p.slice(0, i) : ""; };
const baseOf = (p) => { const s = String(p || ""); return s.slice(s.lastIndexOf("/") + 1); };
const extOf = (name) => { const n = String(name || ""); const i = n.lastIndexOf("."); return i > 0 ? n.slice(i).toLowerCase() : ""; };
const folderLabel = (p) => p ? baseOf(p) : "All files";

// Plain names for common Type/Creator pairs.
const KIND_BY_TC = {
  "TEXT/ttxt": "SimpleText document", "TEXT/MSWD": "Microsoft Word document", "WDBN/MSWD": "Microsoft Word document",
  "APPL/ttxt": "SimpleText application", "APPL/MACS": "System software", "FNDR/MACS": "Finder", "APPL/SIT!": "StuffIt Expander",
  "SIT!/SIT!": "StuffIt archive", "SITD/SIT!": "StuffIt archive", "SITx/SIT!": "StuffIt X archive", "APPL/SITx": "StuffIt Expander",
  "GIFf/ogle": "GIF image", "JPEG/ogle": "JPEG image", "PICT/ogle": "PICT image", "PNGf/ogle": "PNG image", "TIFF/ogle": "TIFF image",
  "PDF /CARO": "PDF document", "MooV/TVOD": "QuickTime movie", "ZIP /ZIP ": "Zip archive", "ZIVU/SITx": "Zip archive",
  "BINA/SIT!": "MacBinary file", "BINA/MDOS": "MacBinary file", "dImg/ddsk": "Disk image", "rohd/ddsk": "Disk image",
  "APPL/hDmp": "Disk Copy", "FFIL/DMOV": "Font suitcase", "FFIL/MACS": "Font suitcase", "tfil/ttxt": "Font",
  "APPL/CWIE": "CodeWarrior application", "APPL/R*ch": "BBEdit application", "TEXT/R*ch": "BBEdit document",
};
const KIND_BY_TYPE = {
  "APPL": "Mac application", "TEXT": "Text document", "PICT": "PICT image", "GIFf": "GIF image", "JPEG": "JPEG image",
  "MooV": "QuickTime movie", "PDF ": "PDF document", "FFIL": "Font suitcase", "FNDR": "Finder file", "APPC": "Control panel",
  "INIT": "Extension", "sfil": "Sound file", "SIT!": "StuffIt archive", "SITD": "StuffIt archive", "WDBN": "Microsoft Word document",
  "XLS8": "Excel spreadsheet", "DRWG": "MacDraw drawing", "PNTG": "MacPaint picture",
};
const KIND_BY_EXT = {
  ".sit": "StuffIt archive", ".sitx": "StuffIt X archive", ".sea": "Self-extracting archive", ".cpt": "Compact Pro archive",
  ".dd": "DiskDoubler archive", ".pit": "PackIt archive",
  ".bin": "MacBinary file", ".hqx": "BinHex file", ".as": "AppleSingle file", ".zip": "Zip archive",
  ".dsk": "Disk image", ".img": "Disk image", ".dc42": "Disk Copy image", ".toast": "CD image", ".hfs": "Disk image", ".dmg": "Disk image", ".iso": "CD image", ".cdr": "CD image", ".smi": "Self-mounting image",
  ".txt": "Text file", ".gif": "GIF image", ".jpg": "JPEG image", ".jpeg": "JPEG image", ".png": "PNG image", ".pdf": "PDF document",
  ".mov": "QuickTime movie", ".aif": "Sound file", ".aiff": "Sound file", ".wav": "Sound file", ".mp3": "Sound file",
};
const ARCHIVE_EXTS = [".sit", ".sitx", ".sea", ".cpt", ".zip", ".dd", ".pit"];
const CONTAINER_EXTS = [".bin", ".hqx", ".as"];
const IMAGE_EXTS = [".dsk", ".img", ".dc42", ".toast", ".hfs", ".dmg", ".iso", ".cdr", ".smi"];
function isArchiveEntry(e) { return ARCHIVE_EXTS.includes(extOf(e.name)) || CONTAINER_EXTS.includes(extOf(e.name)) || /MacBinary|BinHex|AppleSingle|StuffIt/i.test(e.container || ""); }
function isImageEntry(e) { return IMAGE_EXTS.includes(extOf(e.name)); }
function kindOf(e) {
  if (e.is_dir) return e.name === ".AppleDouble" ? "Folder of hidden metadata files" : "Folder";
  if (e.sidecar) return "Hidden metadata file";
  const ext = extOf(e.name);
  if (ARCHIVE_EXTS.includes(ext)) return KIND_BY_EXT[ext];
  if (CONTAINER_EXTS.includes(ext)) return KIND_BY_EXT[ext];
  if (e.container) {
    if (/MacBinary/i.test(e.container)) return "MacBinary file";
    if (/BinHex/i.test(e.container)) return "BinHex file";
    if (/AppleSingle/i.test(e.container)) return "AppleSingle file";
  }
  if (IMAGE_EXTS.includes(ext)) return KIND_BY_EXT[ext];
  if (e.has_finder_info && e.type) {
    const k = KIND_BY_TC[(e.type || "") + "/" + (e.creator || "")];
    if (k) return k;
    const t = KIND_BY_TYPE[e.type];
    if (t) return t;
  }
  if (KIND_BY_EXT[ext]) return KIND_BY_EXT[ext];
  return "File";
}
function iconFor(e) {
  if (e.is_dir) return '<span class="ficon folder">' + ICONS.folder + '</span>';
  if (e.sidecar) return '<span class="ficon">' + ICONS.meta + '</span>';
  const k = kindOf(e);
  let ic = "file";
  if (/archive|MacBinary|BinHex|AppleSingle|Zip/i.test(k)) ic = "archive";
  else if (/image$|Disk Copy|CD image/i.test(k) && !/GIF|JPEG|PICT|PNG|TIFF/i.test(k)) ic = "disk";
  else if (/image|picture|drawing/i.test(k)) ic = "image";
  else if (/application|Finder/i.test(k)) ic = "app";
  else if (/document|Text|Read/i.test(k)) ic = "doc";
  return '<span class="ficon">' + ICONS[ic] + '</span>';
}
function totalSize(e) { return (e.data_fork_size || 0) + (e.resource_fork_size || 0); }

// Short status shown only when something needs attention.
const ISSUE_LABEL = {
  missing_type_creator: "Missing Mac codes",
  orphaned_sidecar: "No matching file",
  corrupt_appledouble: "Damaged metadata",
  corrupt_metadata: "Damaged Mac information",
  zero_byte_resource_fork: "",
  duplicate_metadata: "Duplicate metadata",
};
function statusFor(e) {
  if (e.error && !e.is_dir) return { text: "Can't be read", cls: "err" };
  const kinds = folderIssues[e.path] || [];
  for (const k of kinds) {
    if (k === "missing_type_creator" && (isImageEntry(e) || isArchiveEntry(e) || e.is_dir)) continue;
    const label = ISSUE_LABEL[k];
    if (label) return { text: label, cls: k === "missing_type_creator" ? "warn" : "err" };
  }
  if (!e.is_dir && !e.sidecar && !e.has_finder_info && !isImageEntry(e) && !isArchiveEntry(e)) return { text: "Missing Mac codes", cls: "warn" };
  return null;
}

function renderCrumbs(b) {
  const parts = b.path ? b.path.split("/") : [];
  let h = parts.length ? '<a data-p="">All files</a>' : '<span class="here">All files</span>';
  parts.forEach((p, i) => {
    h += ' <span class="sep" aria-hidden="true">/</span> ';
    h += i === parts.length - 1 ? '<span class="here" aria-current="location">' + esc(p) + '</span>' : '<a data-p="' + esc(parts.slice(0, i + 1).join("/")) + '">' + esc(p) + '</a>';
  });
  $("#crumbs").innerHTML = h;
  $("#crumbs").querySelectorAll("a").forEach(a => a.onclick = () => browse(a.dataset.p));
  const up = $("#upBtn");
  up.hidden = !!b.at_root;
  up.onclick = () => browse(b.parent || "");
}

async function loadFolderIssues(dir) {
  try {
    const rep = await api("/api/audit?recursive=false&path=" + encodeURIComponent(dir));
    const map = {};
    (rep.issues || []).forEach(i => { (map[i.path] = map[i.path] || []).push(i.kind); });
    return map;
  } catch (e) { return {}; }
}

async function browse(dir) {
  const seq = ++browseSeq;
  const list = $("#fileList");
  if (!lastBrowse || lastBrowse.path !== dir) list.innerHTML = '<li class="list-loading">Loading files…</li>';
  try {
    const b = await api("/api/browse?path=" + encodeURIComponent(dir));
    const issues = await loadFolderIssues(b.path);
    if (seq !== browseSeq) return;
    curDir = b.path;
    lastBrowse = b;
    folderIssues = issues;
    renderCrumbs(b);
    renderList();
    updateFolderDownload();
    updateAddDest();
    if (isPhoneLayout() && !(selected && parentOf(selected) === curDir && !$("#inspector").hidden)) showDetailPane(false);
    if (!selected && !isPhoneLayout() && !$("#inspector").querySelector(".detail-head")) resetDetail();
    if (selected && window.innerWidth >= 1000 && parentOf(selected) === curDir) markSelected();
  } catch (e) {
    if (e.auth) return;
    list.innerHTML = '<li class="list-error">Couldn\'t open this folder: ' + esc(e.message) + ' <button type="button" class="mini" id="listRetry">Try again</button></li>';
    const r = $("#listRetry"); if (r) r.onclick = () => browse(dir);
  }
}

function renderList() {
  const b = lastBrowse;
  if (!b) return;
  const list = $("#fileList");
  const all = b.entries || [];
  const sidecars = all.filter(e => e.sidecar || (e.is_dir && e.name === ".AppleDouble"));
  const entries = all.filter(e => showSidecars || !(e.sidecar || (e.is_dir && e.name === ".AppleDouble")));
  $("#sidecarToggleWrap").hidden = !sidecars.length;
  $("#showSidecars").checked = showSidecars;
  if (!entries.length) {
    list.innerHTML = '<li class="list-empty">' + (all.length ? 'This folder only has hidden metadata files.' : (b.at_root ? 'There are no files here yet.' : 'This folder is empty.')) +
      (!isReadOnly && !all.length ? '<br><button type="button" class="sec" id="emptyAdd" style="margin-top:10px">Add files</button>' : '') + '</li>';
    const ea = $("#emptyAdd"); if (ea) ea.onclick = () => showTab("add");
  } else {
    list.innerHTML = entries.map((e) => {
      const i = all.indexOf(e);
      const st = statusFor(e);
      const meta = e.is_dir ? kindOf(e) : kindOf(e) + " · " + fmtSize(e.sidecar ? e.size : totalSize(e));
      return '<li><button type="button" class="item" data-i="' + i + '"' + (selected === e.path && !e.is_dir ? ' aria-current="true"' : '') + '>' +
        iconFor(e) + '<span class="fmain"><span class="fname">' + esc(e.name) + '</span><span class="fmeta">' + esc(meta) + '</span></span>' +
        (st ? '<span class="fstatus"><span class="badge ' + st.cls + '">' + esc(st.text) + '</span></span>' : '') +
        (e.is_dir ? '<span class="chev" aria-hidden="true">›</span>' : '') + '</button></li>';
    }).join("");
    list.querySelectorAll(".item").forEach(btn => btn.onclick = () => {
      const e = all[+btn.dataset.i];
      if (e.is_dir) { selected = null; browse(e.path); }
      else inspect(e.path, { fromList: true });
    });
  }
  const files = entries.filter(e => !e.is_dir).length, dirs = entries.filter(e => e.is_dir).length;
  $("#listCount").textContent = entries.length ? [dirs ? dirs + (dirs === 1 ? " folder" : " folders") : "", files ? files + (files === 1 ? " file" : " files") : ""].filter(Boolean).join(", ") : "";
  // Hidden legacy table, kept so anything that reads the old table still finds the same data.
  $("#files tbody").innerHTML = all.map((e, i) => '<tr class="clickable" data-i="' + i + '"><td>' + esc(e.name) + '</td><td>' + (e.is_dir ? "" : fmtSize(e.data_fork_size)) + '</td><td>' +
    (e.resource_fork_size ? fmtSize(e.resource_fork_size) : "") + '</td><td class="mono">' + (e.is_dir ? "" : tc(e)) + '</td><td class="mono">' +
    (e.is_dir || !e.has_finder_info ? "" : esc(e.creator)) + '</td><td>' + esc(e.backend || "") + '</td></tr>').join("");
}
$("#showSidecars").onchange = (ev) => { showSidecars = ev.target.checked; renderList(); };
function markSelected() {
  document.querySelectorAll("#fileList .item").forEach(btn => {
    const e = lastBrowse && lastBrowse.entries[+btn.dataset.i];
    if (e && !e.is_dir && e.path === selected) btn.setAttribute("aria-current", "true"); else btn.removeAttribute("aria-current");
  });
}
function isPhoneLayout() { return window.innerWidth < 1000; }
function resetDetail() {
  const box = $("#inspector");
  box.innerHTML = '<h2>File details</h2><div class="detail-empty"><p>Choose a file from the list to see what it is and what you can do with it.</p></div>';
  delete box.dataset.path;
}
function showDetailPane(show) {
  if (!isPhoneLayout()) { $("#listPane").hidden = false; $("#inspector").hidden = false; return; }
  $("#listPane").hidden = show;
  $("#inspector").hidden = !show;
}
window.addEventListener("resize", () => { if (!isPhoneLayout()) { $("#listPane").hidden = false; $("#inspector").hidden = false; } });

// ---------- File details ----------
let inspectSeq = 0;
let detailReturnFocus = null;
function backendWords(f) {
  const b = f.backend || "";
  if (b === "xattr") return "Stored with the file (xattr)";
  if (b === "appledouble") return f.format ? "In a companion metadata file (" + f.format + ")" : "In a companion metadata file (AppleDouble)";
  if (b === "dotunderscore") return "In a companion ._ file (AppleDouble)";
  if (b === "macbinary" || b === "binhex" || b === "applesingle") return "Inside this " + (f.format || b) + " file";
  if (b === "plain") return "No Mac information stored";
  return b + (f.format ? " / " + f.format : "");
}
function summarySentence(f, entry) {
  const kind = kindOf(Object.assign({}, entry || {}, f, { name: baseOf(f.path), is_dir: false }));
  const size = fmtSize((f.data_fork_size || 0) + (f.resource_fork_size || 0));
  let s = kind + ", " + size + ".";
  if (f.resource_fork_size > 0) s += " It has a resource fork, the part of a Mac file that holds things like icons, sounds and menus.";
  return s;
}

async function inspect(path, opts) {
  selected = path;
  const box = $("#inspector");
  const seq = ++inspectSeq;
  const fromList = !!(opts && opts.fromList);
  if (fromList) detailReturnFocus = path;
  if (fromList && isPhoneLayout()) showDetailPane(true);
  if (!box.querySelector(".detail-head") || box.dataset.path !== path) box.innerHTML = '<p class="muted">Loading file details…</p>';
  try {
    const r = await api("/api/inspect?path=" + encodeURIComponent(path));
    if (seq !== inspectSeq) return;
    const f = r.file;
    f.path = f.path || path;
    const name = baseOf(path);
    const entry = (lastBrowse && (lastBrowse.entries || []).find(e => e.path === path)) || {};
    const view = Object.assign({}, entry, { name, is_dir: false, has_finder_info: f.has_finder_info, type: f.type, creator: f.creator, container: f.format || entry.container });
    const archive = isArchiveEntry(view);
    const image = isImageEntry(view) || isHFSImageName(name);
    const missing = !f.has_finder_info || !String(f.type || "").trim() || !String(f.creator || "").trim();
    const sidecar = !!entry.sidecar || name.startsWith("._");
    const ro = isReadOnly;
    const sug = r.suggested;

    // Likely actions, most useful first.
    const acts = [];
    if (archive && !sidecar) acts.push({ id: "btnUnpackPrev", cls: "act", t: "Unpack", d: "Take out the Mac files inside. You'll see what will be created before anything changes.", primary: true });
    if (image) acts.push({ id: "btnHFS", cls: archive ? "sec" : "act", t: "Open disk image", d: "See the files inside this disk image and copy them out.", primary: !archive });
    if (missing && !sidecar && !image) acts.push({ id: "btnFixPrev", cls: acts.length ? "sec" : "act", t: "Fix so a Mac recognizes it", d: sug ? "Preview filling in Type " + sug.type + " and Creator " + sug.creator + "." : "Preview filling in its missing Type and Creator codes.", primary: !acts.length });
    acts.push({ id: "btnDownload", cls: "sec", t: "Download a copy", d: "Save a MacBinary (.bin) copy to this device, keeping its Mac information.", link: true });

    let h = '<button type="button" class="sec back-btn" id="detailBack"' + (isPhoneLayout() ? '' : ' hidden') + '>&#8592; Back to ' + esc(folderLabel(parentOf(path))) + '</button>';
    h += '<div class="detail-head">' + iconFor(view) + '<div class="fmain"><h2>' + esc(name) + '</h2><span class="fmeta">' + esc(kindOf(view)) + (parentOf(path) ? ' · in ' + esc(parentOf(path)) : '') + '</span></div></div>';
    h += '<div class="summary"><p>' + esc(summarySentence(f, view)) + '</p></div>';
    if (entry.error) h += '<div class="attention bad"><p><b>This file can\'t be read properly.</b> ' + esc(String(entry.error).replace(/^.*?:\s*/, "")) + '</p></div>';
    else if (missing && !sidecar && !image && !archive) h += '<div class="attention"><p><b>A Mac may not recognize this file.</b> Its Type and Creator codes are missing. These tell a Classic Mac what the file is and which app opens it.' + (sug ? ' ResFork suggests ' + esc(sug.type) + ' / ' + esc(sug.creator) + ' (' + esc(sug.rule) + ').' : '') + '</p></div>';
    if (archive && !sidecar) h += '<p class="muted small">This is a packed file. Unpack it to get the Mac files inside, with their icons and codes.</p>';
    if (ro) h += '<p class="note ro small">This server is view only. You can preview changes and download copies, but nothing on the server will change.</p>';

    h += '<div class="actions" id="likelyActions">' + acts.slice(0, 3).map(a => a.link
      ? '<a id="btnDownload" class="abtn sec" href="/api/pack?download=1&path=' + encodeURIComponent(path) + '"><span class="t">' + esc(a.t) + '</span><span class="d">' + esc(a.d) + '</span></a>'
      : '<button type="button" class="abtn ' + a.cls + '" id="' + a.id + '"><span class="t">' + esc(a.t) + '</span><span class="d">' + esc(a.d) + '</span></button>').join("") + '</div>';
    h += '<div id="quickOut"></div>';
    if (!f.is_dir && isApple2DiskName(name)) h += '<div id="a2Manuals"></div>';

    // Advanced details: everything technical, plus every other action.
    const has = (id) => acts.slice(0, 3).some(a => a.id === id);
    h += '<details class="adv" id="advDetails"><summary>Advanced details</summary>';
    h += '<dl class="kv">' +
      '<div style="display:contents"><dt>Data fork</dt><dd>' + fmtSize(f.data_fork_size) + ' (' + f.data_fork_size + ' bytes)</dd></div>' +
      '<div style="display:contents"><dt>Resource fork</dt><dd>' + fmtSize(f.resource_fork_size) + ' (' + f.resource_fork_size + ' bytes)</dd></div>' +
      '<div style="display:contents"><dt>Type</dt><dd class="mono">' + (f.has_finder_info ? esc(f.type) : '<span class="muted">(no Finder info)</span>') + '</dd></div>' +
      '<div style="display:contents"><dt>Creator</dt><dd class="mono">' + (f.has_finder_info ? esc(f.creator) : "") + '</dd></div>' +
      '<div style="display:contents"><dt>Finder flags</dt><dd class="mono">' + esc(f.finder_flags) + '</dd></div>' +
      '<div style="display:contents"><dt>Label</dt><dd>' + esc(f.label_name || "None") + ' <span class="muted">(' + (f.label || 0) + ')</span></dd></div>' +
      '<div style="display:contents"><dt>Backend</dt><dd>' + esc(backendWords(f)) + '</dd></div>' +
      (f.comment ? '<div style="display:contents"><dt>Comment</dt><dd>' + esc(f.comment) + '</dd></div>' : '') +
      (f.sidecar ? '<div style="display:contents"><dt>Sidecar</dt><dd class="mono">' + esc(f.sidecar) + '</dd></div>' : '') +
      '<div style="display:contents"><dt>Path</dt><dd class="mono">' + esc(path) + '</dd></div>' +
      '</dl>';
    if (sug) h += '<p>Suggested: <span class="mono">' + esc(sug.type) + ' / ' + esc(sug.creator) + '</span> <span class="muted">(' + esc(sug.rule) + ' by ' + esc(sug.by) + ')</span></p>';
    h += '<div id="rsrcBox"></div>';

    h += '<div class="tool-group"><h3>Type and Creator codes</h3><p class="muted">Set the codes that tell a Classic Mac what this file is (Type) and which app opens it (Creator).</p>' +
      '<div class="row"><label>Type <input type="text" id="tcType" maxlength="4" value="' + esc(f.has_finder_info ? f.type : (sug ? sug.type : "")) + '"></label>' +
      '<label>Creator <input type="text" id="tcCreator" maxlength="4" value="' + esc(f.has_finder_info ? f.creator : (sug ? sug.creator : "")) + '"></label>' +
      '<label>Flags <input type="text" id="tcFlags" value="' + esc(f.finder_flags) + '"></label><button class="act" id="btnSet">Set Type/Creator</button></div>' +
      '<div class="row">' + (has("btnFixPrev") ? '' : '<button class="sec" id="btnFixPrev">Preview fix-tc</button>') + '<button class="act" id="btnFix" disabled>Apply fix-tc</button>' +
      '<label><input type="checkbox" id="fixForce"> force</label></div>' +
      (has("btnFixPrev") ? '<p class="muted small">Use <b>Fix so a Mac recognizes it</b> above to preview. Apply fix-tc saves the previewed change.</p>' : '') + '</div>';

    h += '<div class="tool-group"><h3>Finder label and flags</h3><p class="muted">The color label and options the Finder stores for this file.</p>' +
      '<div class="row"><label>Label <select id="flgLabel">' +
      '<option value="0"' + ((f.label||0)===0?' selected':'') + '>0 - None</option>' +
      '<option value="1"' + (f.label===1?' selected':'') + '>1 - Gray (Project 2)</option>' +
      '<option value="2"' + (f.label===2?' selected':'') + '>2 - Green (Project 1)</option>' +
      '<option value="3"' + (f.label===3?' selected':'') + '>3 - Purple (Personal)</option>' +
      '<option value="4"' + (f.label===4?' selected':'') + '>4 - Blue (Cool)</option>' +
      '<option value="5"' + (f.label===5?' selected':'') + '>5 - Yellow (In Progress)</option>' +
      '<option value="6"' + (f.label===6?' selected':'') + '>6 - Red (Hot)</option>' +
      '<option value="7"' + (f.label===7?' selected':'') + '>7 - Orange (Essential)</option>' +
      '</select></label>' +
      '<label><input type="checkbox" id="flgBundle"' + (f.has_bundle?' checked':'') + '> HasBundle</label>' +
      '<label><input type="checkbox" id="flgCustom"' + (f.has_custom_icon?' checked':'') + '> HasCustomIcon</label>' +
      '<label><input type="checkbox" id="flgInvis"' + (f.invisible?' checked':'') + '> Invisible</label>' +
      '<label><input type="checkbox" id="flgStat"' + (f.stationery?' checked':'') + '> Stationery</label>' +
      '<label><input type="checkbox" id="flgInit"' + (f.inited?' checked':'') + '> Inited</label>' +
      '<button class="act" id="btnSaveFlags">Save Flags</button></div></div>';

    h += '<div class="tool-group"><h3>Finder comment</h3><p class="muted">Get Info comment stored in Mac metadata (up to 200 bytes).</p>' +
      '<div class="row"><input type="text" id="finderComment" maxlength="200" style="min-width:20em;flex:1" placeholder="No Finder comment" value="' + esc(f.comment || "") + '">' +
      '<button class="act" id="btnSaveComment"' + (isReadOnly ? ' disabled' : '') + '>Save Comment</button></div></div>';

    h += '<div class="tool-group"><h3>Icons</h3><p class="muted">Repair the Finder icon settings for this file, or for every file if this is a folder.</p>' +
      '<div class="row"><button class="sec" id="btnFixIconsPrev">Fix Icons (Dry Run)</button><button class="act" id="btnFixIcons">Fix Icons (Apply)</button>' +
      '<label><input type="checkbox" id="fixIconsStripDB"> strip Desktop DB</label></div></div>';

    h += '<div class="tool-group"><h3>Unpack and pack</h3><p class="muted">Unpack takes the Mac files out of a packed file. Pack makes a MacBinary .bin copy that keeps the Mac information safe for transfer.</p>' +
      '<div class="row">' + (has("btnUnpackPrev") ? '' : '<button class="sec" id="btnUnpackPrev">Preview unpack</button>') + '<button class="act" id="btnUnpack">Unpack</button>' +
      (has("btnDownload") ? '' : '<a id="btnDownload" class="mono" href="/api/pack?download=1&path=' + encodeURIComponent(path) + '">Download MacBinary .bin</a>') +
      '<button class="sec" id="btnPack">Pack .bin next to file</button></div>' +
      (archive && !sidecar ? '<p class="muted small">Repack turns this archive into a file older Macs can open: <a href="#" id="btnRepackHFS">download as HFS disk image</a> · <a href="#" id="btnRepackZip">download as Mac ZIP</a></p>' : '') +
      (has("btnUnpackPrev") ? '<p class="muted small">Use <b>Unpack</b> above to preview. Unpack here writes the files.</p>' : '') + '</div>';

    if (!has("btnHFS")) h += '<div class="tool-group"><h3>Disk image</h3><div class="row"><button class="sec" id="btnHFS">Inspect HFS Image</button>' + (image ? ' <span class="pill">disk image</span>' : '') + '</div></div>';
    h += '<div id="actOut"></div>';
    h += '</details>';
    box.innerHTML = h;
    box.dataset.path = path;
    if ($("#a2Manuals")) loadApple2Manuals(path);

    const back = $("#detailBack");
    if (back) back.onclick = () => { showDetailPane(false); const btn = [...document.querySelectorAll("#fileList .item")].find(b => { const e = lastBrowse && lastBrowse.entries[+b.dataset.i]; return e && e.path === path; }); if (btn) btn.focus(); };
    $("#btnHFS").onclick = () => openHFSImage(path);
    $("#btnSet").onclick = async () => {
      try { const x = await post("/api/set-tc", { path, type: $("#tcType").value, creator: $("#tcCreator").value, flags: $("#tcFlags").value }); showMsg("Saved Type " + x.type + " and Creator " + x.creator + " for " + name, true); await inspect(path, { keepAdv: true }); browse(curDir); }
      catch (e) { showMsg("Couldn't save the Type/Creator codes: " + e.message); }
    };
    $("#btnFixPrev").onclick = async () => {
      const out = has("btnFixPrev") ? $("#quickOut") : $("#actOut");
      try {
        const x = await post("/api/fix-tc", { path, dry_run: true, force: $("#fixForce").checked });
        $("#btnFix").disabled = isReadOnly || x.changed === 0;
        out.innerHTML = '<div class="preview-box"><b>Preview.</b> Nothing has changed yet.' + fixHTML(x) +
          (x.changed ? (isReadOnly ? '<p class="muted small">This server is view only, so the fix can\'t be applied.</p>' : '<div class="row"><button type="button" class="act" id="quickFixApply">Apply this fix</button></div>') : '') + '</div>';
        const q = $("#quickFixApply");
        if (q) q.onclick = () => $("#btnFix").click();
        out.scrollIntoView({ block: "nearest", behavior: "smooth" });
      } catch (e) { showMsg("Couldn't preview the fix: " + e.message); }
    };
    $("#btnFix").onclick = async () => {
      try { const x = await post("/api/fix-tc", { path, dry_run: false, force: $("#fixForce").checked }); const html = '<div class="result-box"><b>Done.</b>' + fixHTML(x) + '</div>'; showMsg("Fixed " + name, true); await inspect(path, { keepAdv: !has("btnFixPrev") }); const o = has("btnFixPrev") ? $("#quickOut") : $("#actOut"); if (o) o.innerHTML = html; browse(curDir); }
      catch (e) { showMsg("Couldn't fix the file: " + e.message); }
    };
    $("#btnSaveComment").onclick = async () => {
      try {
        const val = $("#finderComment").value;
        await post("/api/set-comment", { path, comment: val });
        showMsg(val ? "Saved Finder comment for " + name : "Cleared Finder comment for " + name, true);
        await inspect(path, { keepAdv: true });
      } catch (e) { showMsg("Couldn't save the Finder comment: " + e.message); }
    };
    $("#btnSaveFlags").onclick = async () => {
      try {
        const x = await post("/api/set-flags", {
          path,
          label: Number($("#flgLabel").value),
          has_bundle: $("#flgBundle").checked,
          has_custom_icon: $("#flgCustom").checked,
          invisible: $("#flgInvis").checked,
          stationery: $("#flgStat").checked,
          inited: $("#flgInit").checked,
        });
        showMsg("Saved Finder settings (label: " + (x.label_name || "None") + ")", true);
        await inspect(path, { keepAdv: true }); browse(curDir);
      } catch (e) { showMsg("Couldn't save the Finder settings: " + e.message); }
    };
    $("#btnFixIconsPrev").onclick = async () => {
      try {
        const x = await post("/api/fix-icons", { path, dry_run: true, recursive: !!f.is_dir, strip_desktop_db: $("#fixIconsStripDB").checked });
        $("#actOut").innerHTML = '<div class="preview-box"><b>Preview.</b> Nothing has changed yet.' + fixIconsHTML(x) + '</div>';
      } catch (e) { showMsg("Couldn't preview the icon fix: " + e.message); }
    };
    $("#btnFixIcons").onclick = async () => {
      try {
        const x = await post("/api/fix-icons", { path, dry_run: false, recursive: !!f.is_dir, strip_desktop_db: $("#fixIconsStripDB").checked });
        const html = '<div class="result-box"><b>Done.</b>' + fixIconsHTML(x) + '</div>';
        showMsg("Icon fix applied (" + x.changed + " fixed, " + x.deleted + " deleted)", true);
        await inspect(path, { keepAdv: true }); $("#actOut").innerHTML = html; browse(curDir);
      } catch (e) { showMsg("Icon fix failed: " + e.message); }
    };
    $("#btnUnpackPrev").onclick = async () => {
      const out = has("btnUnpackPrev") ? $("#quickOut") : $("#actOut");
      try {
        const x = await post("/api/unpack", { path, dry_run: true });
        out.innerHTML = '<div class="preview-box"><b>Preview.</b> Nothing has changed yet.' + unpackHTML(x.result) +
          (isReadOnly ? '<p class="muted small">This server is view only, so the file can\'t be unpacked here.</p>' : '<div class="row"><button type="button" class="act" id="quickUnpack">Unpack now</button></div>') + '</div>';
        const q = $("#quickUnpack"); if (q) q.onclick = () => $("#btnUnpack").click();
        out.scrollIntoView({ block: "nearest", behavior: "smooth" });
      } catch (e) { out.innerHTML = '<div class="preview-box">This file can\'t be unpacked: ' + esc(e.message) + '</div>'; }
    };
    $("#btnUnpack").onclick = async () => {
      try { const x = await post("/api/unpack", { path }); showMsg("Unpacked to " + x.result.output, true); await browse(curDir); const o = $("#quickOut"); } 
      catch (e) { showMsg("Unpack failed: " + e.message); }
    };
    const repackBtn = (fmt) => async (ev) => {
      ev.preventDefault();
      try { const n = await downloadAPI("/api/repack?format=" + fmt + "&path=" + encodeURIComponent(path), name); showMsg("Downloaded " + n, true); }
      catch (e) { showMsg("Repack failed: " + e.message); }
    };
    if ($("#btnRepackHFS")) $("#btnRepackHFS").onclick = repackBtn("hfs");
    if ($("#btnRepackZip")) $("#btnRepackZip").onclick = repackBtn("zip");
    $("#btnPack").onclick = async () => {
      try { const x = await post("/api/pack", { path }); showMsg("Packed to " + x.output, true); browse(curDir); }
      catch (e) { showMsg("Pack failed: " + e.message); }
    };
    $("#btnDownload").onclick = async (ev) => {
      if (!authToken) return;
      ev.preventDefault();
      try {
        const rr = await fetch($("#btnDownload").href, { headers: { "Authorization": "Bearer " + authToken } });
        if (!rr.ok) throw new Error("HTTP " + rr.status);
        const blob = await rr.blob();
        const a = document.createElement("a");
        a.href = URL.createObjectURL(blob);
        a.download = name + ".bin";
        a.click();
        setTimeout(() => URL.revokeObjectURL(a.href), 5000);
      } catch (e) { showMsg("Download failed: " + e.message); }
    };
    if (opts && opts.keepAdv) $("#advDetails").open = true;
    $("#advDetails").addEventListener("toggle", () => { if ($("#advDetails").open && (f.resource_fork_size > 0 || isPictureFile(f)) && $("#rsrcBox") && !$("#rsrcBox").childElementCount) loadRsrc(path); });
    applyReadOnlyUI();
    markSelected();
    if (fromList && isPhoneLayout()) { window.scrollTo(0, 0); const bh = $("#detailBack"); if (bh) bh.focus({ preventScroll: true }); }
  } catch (e) {
    if (e.auth) return;
    box.innerHTML = '<button type="button" class="sec back-btn" id="detailBack"' + (isPhoneLayout() ? '' : ' hidden') + '>&#8592; Back</button><h2>File details</h2><p class="msg show err">Couldn\'t open this file: ' + esc(e.message) + '</p>';
    const b2 = $("#detailBack"); if (b2) b2.onclick = () => showDetailPane(false);
  }
}
function unpackHTML(res) {
  if (!res || typeof res !== "object") return '<pre>' + esc(JSON.stringify(res, null, 2)) + '</pre>';
  let h = '';
  const out = res.output || res.out || "";
  if (out) h += '<p>' + (res.dry_run ? 'Would create ' : 'Created ') + '<span class="mono">' + esc(out) + '</span>' + (res.format ? ' <span class="muted">from this ' + esc(res.format) + ' file</span>' : '') + '</p>';
  if (res.type) h += '<p class="muted small">The file inside: Type <span class="mono">' + esc(res.type) + '</span>, Creator <span class="mono">' + esc(res.creator || "") + '</span>' + (res.resource_fork_size ? ', with a resource fork of ' + fmtSize(res.resource_fork_size) : '') + '.</p>';
  const files = res.files || res.entries || res.written;
  if (Array.isArray(files) && files.length) {
    h += '<ul>' + files.slice(0, 200).map(x => '<li class="mono">' + esc(typeof x === "string" ? x : (x.path || x.output || x.name || JSON.stringify(x))) + '</li>').join("") + '</ul>';
  }
  h += '<details><summary class="muted small">Technical details</summary><pre>' + esc(JSON.stringify(res, null, 2)) + '</pre></details>';
  return h;
}

function fixIconsHTML(x) {
  if (!x.results || !x.results.length) return '<p class="muted">No icon issues found (' + (x.scanned || 0) + ' scanned).</p>';
  return '<p>' + (x.dry_run ? "Preview: " : "") + (x.changed || 0) + ' fixed, ' + (x.deleted || 0) + ' deleted</p><div class="scroll"><table><thead><tr><th>Path</th><th>Action</th><th>Flags</th><th>Changes</th></tr></thead><tbody>' +
    x.results.map(r => '<tr><td class="mono">' + esc(r.path) + '</td><td>' + esc(r.action) + '</td><td class="mono">' + (r.old_flags ? esc(r.old_flags) + ' → ' + esc(r.new_flags || "") : "") + '</td><td>' + esc((r.changes || []).join("; ") || r.reason || "") + '</td></tr>').join("") + '</tbody></table></div>';
}
function fixHTML(x) {
  if (!x.results.length) return '<p class="muted">Nothing to fix.</p>';
  return '<p>' + (x.dry_run ? "Preview: " : "") + x.changed + ' change(s)</p><div class="scroll"><table><thead><tr><th>Path</th><th>Action</th><th>Before</th><th>After</th><th>Rule</th></tr></thead><tbody>' +
    x.results.map(r => '<tr><td class="mono">' + esc(r.path) + '</td><td>' + esc(r.action) + '</td><td class="mono">' + esc(r.old_type) + '/' + esc(r.old_creator) + '</td><td class="mono">' +
    esc(r.new_type || "") + (r.new_type ? "/" : "") + esc(r.new_creator || "") + '</td><td>' + esc(r.rule || r.reason || "") + '</td></tr>').join("") + '</tbody></table></div>';
}

$("#auditRun").onclick = async () => {
  try { $("#auditOut").innerHTML = auditHTML(await api("/api/audit?path=" + encodeURIComponent($("#auditPath").value) + "&recursive=" + $("#auditRec").checked)); }
  catch (e) { showMsg("Audit failed: " + e.message); }
};
function migHTML(x) {
  if (!x.results.length) return '<p class="muted">No sidecars found.</p>';
  return '<div class="scroll"><table><thead><tr><th>Sidecar</th><th>Target</th><th>Action</th><th>Backend</th><th>Type/Creator</th></tr></thead><tbody>' +
    x.results.map(r => '<tr><td class="mono">' + esc(r.sidecar) + '</td><td class="mono">' + esc(r.target) + '</td><td>' + esc(r.action) + (r.reason ? ' <span class="muted">(' + esc(r.reason) + ')</span>' : '') +
    '</td><td>' + esc(r.backend || "") + '</td><td class="mono">' + esc(r.type || "") + (r.type ? "/" : "") + esc(r.creator || "") + '</td></tr>').join("") + '</tbody></table></div>';
}
$("#migPreview").onclick = async () => {
  try { const x = await post("/api/migrate", { path: $("#migPath").value, dry_run: true, recursive: $("#migRec").checked, cleanup: $("#migClean").checked }); $("#migOut").innerHTML = migHTML(x); $("#migApply").disabled = isReadOnly || !x.results.some(r => r.action === "would_migrate"); }
  catch (e) { showMsg("Migrate preview failed: " + e.message); }
};
$("#migApply").onclick = async () => {
  if (!confirm("Apply migration now?")) return;
  try { const x = await post("/api/migrate", { path: $("#migPath").value, dry_run: false, recursive: $("#migRec").checked, cleanup: $("#migClean").checked }); $("#migOut").innerHTML = migHTML(x); $("#migApply").disabled = true; showMsg("Migration done", true); }
  catch (e) { showMsg("Migrate failed: " + e.message); }
};

// ---------- HFS disk images ----------
let hfsCurrent = "";
const hfsExts = [".dsk", ".img", ".dc42", ".toast", ".hfs"];
function isHFSImageName(name) { const n = String(name || "").toLowerCase(); return hfsExts.some(x => n.endsWith(x)); }
function hfsMsg(text, ok) { const m = $("#hfsMsg"); if (!text) { m.className = "msg"; m.textContent = ""; return; } m.textContent = text; m.className = "msg show " + (ok ? "ok" : "err"); }
function defaultHFSOut(p) {
  const i = p.lastIndexOf("/");
  const dir = i >= 0 ? p.slice(0, i + 1) : "";
  let base = i >= 0 ? p.slice(i + 1) : p;
  const dot = base.lastIndexOf(".");
  if (dot > 0) base = base.slice(0, dot);
  return dir + base + "-extracted";
}
function openHFSImage(path) {
  showTab("hfs");
  $("#hfsPath").value = path;
  inspectHFS();
}
async function inspectHFS() {
  const path = $("#hfsPath").value.trim();
  hfsMsg("");
  $("#hfsExtractOut").innerHTML = "";
  $("#hfsExtract").disabled = true;
  if (!path) { hfsMsg("Enter the path of an HFS disk image under the share root."); return; }
  $("#hfsVol").innerHTML = '<p class="muted">Opening ' + esc(path) + '…</p>';
  $("#hfsList").innerHTML = "";
  $("#hfsExtractCard").hidden = true;
  try {
    const x = await api("/api/hfs/ls?path=" + encodeURIComponent(path));
    hfsCurrent = x.path;
    const v = x.volume || {};
    const items = [["Volume", v.volume_name], ["Filesystem", v.filesystem || "hfs"], ["Container", v.container], ["Image", x.path], ["Created", v.created || "—"], ["Modified", v.modified || "—"],
      ["Block size", (v.allocation_block_size || 0) + " bytes"], ["Blocks", (v.allocation_blocks || 0) + " (" + (v.free_blocks || 0) + " free)"],
      ["Files", v.file_count], ["Folders", v.folder_count]];
    $("#hfsVol").innerHTML = '<div class="grid" style="margin:10px 0">' + items.map(([k, val]) => '<div><div class="k">' + esc(k) + '</div><div class="v mono">' + esc(val ?? "") + '</div></div>').join("") + '</div>';
    const canEdit = !isReadOnly && (v.filesystem || "hfs") === "hfs" && ["raw", "diskcopy42", "apm"].includes(v.container || "");
    const rows = (x.entries || []).map(e => {
      const depth = e.path.split("/").length - 1;
      const pad = 'style="padding-left:' + (8 + depth * 18) + 'px"';
      const actBtns = (!isReadOnly ? '<button type="button" class="sec mini" data-hfs-extract="' + esc(e.path) + '">Extract</button>' : '') +
        (canEdit ? ' <button type="button" class="sec mini" data-hfs-rm="' + esc(e.path) + '" data-hfs-dir="' + (e.is_dir ? '1' : '0') + '">Remove</button>' : '');
      return '<tr><td class="mono" ' + pad + '>' + (e.is_dir ? "📁 " : "📄 ") + esc(e.name || e.path) + (e.is_dir ? "/" : "") + '</td>' +
        '<td class="mono code">' + (e.is_dir ? "" : esc(e.type || "")) + '</td><td class="mono code">' + (e.is_dir ? "" : esc(e.creator || "")) + '</td>' +
        '<td class="mono">' + (e.is_dir ? "" : esc(e.finder_flags || "")) + '</td>' +
        '<td>' + (e.is_dir ? "" : fmtSize(e.data_size)) + '</td><td>' + (e.is_dir ? "" : (e.rsrc_size ? fmtSize(e.rsrc_size) : "0 B")) + '</td>' +
        '<td>' + actBtns + '</td></tr>';
    }).join("");
    let listHTML = '<div class="scroll"><table id="hfsTable"><thead><tr><th>Path</th><th>Type</th><th>Creator</th><th>Flags</th><th>Data Fork</th><th>Resource Fork</th><th>Actions</th></tr></thead><tbody>' +
      (rows || '<tr><td colspan="7" class="muted">The volume is empty.</td></tr>') + '</tbody></table></div>';
    if (canEdit) {
      listHTML += '<div class="tool-group" style="margin-top:12px"><h3>Edit Classic HFS image</h3>' +
        '<p class="muted">Add or replace files from the share, or create a folder. Changes are written safely via atomic replace.</p>' +
        '<div class="row"><label>Source file on share <input type="text" id="hfsEditSrc" class="mono" placeholder="path/to/file" style="width:16em"></label>' +
        '<label>Path in image <input type="text" id="hfsEditDst" class="mono" placeholder="(optional, e.g. Apps/File)" style="width:16em"></label>' +
        '<label><input type="checkbox" id="hfsEditOverwrite"> overwrite</label>' +
        '<button type="button" class="act mini" id="hfsEditAddBtn">Add File</button></div>' +
        '<div class="row" style="margin-top:6px"><label>New folder in image <input type="text" id="hfsEditMkdir" class="mono" placeholder="Apps/NewFolder" style="width:18em"></label>' +
        '<button type="button" class="sec mini" id="hfsEditMkdirBtn">New Folder</button></div></div>';
    }
    $("#hfsList").innerHTML = listHTML;
    $("#hfsList").querySelectorAll("[data-hfs-extract]").forEach(btn => {
      btn.onclick = () => runHFSExtractSingle(btn.dataset.hfsExtract, false);
    });
    $("#hfsList").querySelectorAll("[data-hfs-rm]").forEach(btn => {
      btn.onclick = async () => {
        const target = btn.dataset.hfsRm;
        const isDir = btn.dataset.hfsDir === "1";
        if (!confirm("Remove " + target + (isDir ? " and its contents" : "") + " from " + hfsCurrent + "?")) return;
        try {
          await post("/api/hfs/rm", { path: hfsCurrent, entry: target, recursive: isDir });
          hfsMsg("Removed " + target + " from " + hfsCurrent + ".", true);
          await inspectHFS();
        } catch (err) { hfsMsg("Remove failed: " + err.message); }
      };
    });
    const addBtn = $("#hfsEditAddBtn");
    if (addBtn) addBtn.onclick = async () => {
      const src = $("#hfsEditSrc").value.trim();
      const dst = $("#hfsEditDst").value.trim();
      if (!src) { hfsMsg("Enter a source file path on the share."); return; }
      try {
        const r = await post("/api/hfs/add", { path: hfsCurrent, src, dst, overwrite: $("#hfsEditOverwrite").checked, parents: true });
        hfsMsg((r.action === "replaced" ? "Replaced " : "Added ") + r.entry + " in " + hfsCurrent + ".", true);
        await inspectHFS();
      } catch (err) { hfsMsg("Add file failed: " + err.message); }
    };
    const mkdirBtn = $("#hfsEditMkdirBtn");
    if (mkdirBtn) mkdirBtn.onclick = async () => {
      const entry = $("#hfsEditMkdir").value.trim();
      if (!entry) { hfsMsg("Enter a folder path to create inside the image."); return; }
      try {
        const r = await post("/api/hfs/mkdir", { path: hfsCurrent, entry, parents: true });
        hfsMsg("Created folder " + r.entry + "/ in " + hfsCurrent + ".", true);
        await inspectHFS();
      } catch (err) { hfsMsg("New folder failed: " + err.message); }
    };
    $("#hfsExtractCard").hidden = false;
    $("#hfsOut").value = "";
    $("#hfsOut").placeholder = defaultHFSOut(x.path) + " (default)";
  } catch (e) {
    hfsCurrent = "";
    $("#hfsVol").innerHTML = "";
    hfsMsg("Could not open " + path + " as an HFS image: " + e.message);
  }
}
function hfsExtractHTML(x) {
  let h = '<p>' + (x.dry_run ? '<b>Dry run:</b> would extract ' : '<b>Extracted</b> ') + '<b>' + x.files + '</b> file' + (x.files === 1 ? '' : 's') + ' and <b>' + x.dirs + '</b> folder' + (x.dirs === 1 ? '' : 's') +
    (x.dry_run ? ' to ' : ' to ') + '<span class="mono">' + esc(x.out || x.output || "") + '</span> <span class="pill">backend: ' + esc(x.backend) + '</span></p>';
  if (x.entries && x.entries.length) {
    h += '<div class="scroll"><table><thead><tr><th>Path in image</th><th>Output</th><th>Action</th><th>Type</th><th>Creator</th><th>Data</th><th>Resource</th></tr></thead><tbody>' +
      x.entries.map(r => '<tr><td class="mono">' + esc(r.path) + (r.is_dir ? "/" : "") + '</td><td class="mono">' + esc(r.output) + '</td><td>' + esc(r.action) + '</td>' +
        '<td class="mono code">' + (r.is_dir ? "" : esc(r.type || "")) + '</td><td class="mono code">' + (r.is_dir ? "" : esc(r.creator || "")) + '</td>' +
        '<td>' + (r.is_dir ? "" : fmtSize(r.data_size)) + '</td><td>' + (r.is_dir ? "" : fmtSize(r.rsrc_size)) + '</td></tr>').join("") + '</tbody></table></div>';
  }
  return h;
}
function hfsExtractBody(dry) {
  const body = { path: hfsCurrent, dry_run: dry };
  const out = $("#hfsOut").value.trim();
  if (out) body.out = out;
  const be = $("#hfsBackend").value;
  if (be) body.backend = be;
  return body;
}
async function runHFSExtractSingle(entryPath, overwrite) {
  if (!hfsCurrent) { hfsMsg("Inspect an HFS image first."); return; }
  try {
    const body = hfsExtractBody(false);
    body.entry = entryPath;
    if (overwrite === true) body.overwrite = true;
    const x = await post("/api/hfs/extract", body);
    $("#hfsExtractOut").innerHTML = hfsExtractHTML(x);
    hfsMsg("Extracted " + entryPath + " to " + (x.out || x.output), true);
  } catch (e) {
    $("#hfsExtractOut").innerHTML = "";
    if (isExistsConflict(e)) {
      hfsMsg("Nothing was extracted: a file in the output folder already exists.");
      offerReplace("#hfsExtractOut", existsText(e, "A file in the output folder"), () => runHFSExtractSingle(entryPath, true));
      return;
    }
    hfsMsg("Extract failed: " + e.message);
  }
}
async function runHFSExtract(dry, overwrite) {
  if (!hfsCurrent) { hfsMsg("Inspect an HFS image first."); return; }
  try {
    const body = hfsExtractBody(dry);
    if (overwrite === true) body.overwrite = true;
    const x = await post("/api/hfs/extract", body);
    $("#hfsExtractOut").innerHTML = hfsExtractHTML(x);
    if (dry) { $("#hfsExtract").disabled = isReadOnly; hfsMsg("Dry run finished. Nothing was written.", true); }
    else { $("#hfsExtract").disabled = true; hfsMsg("Extracted " + x.files + " file(s) to " + (x.out || x.output), true); }
  } catch (e) {
    $("#hfsExtractOut").innerHTML = "";
    if (!dry && isExistsConflict(e)) {
      hfsMsg("Nothing was extracted: a file in the output folder already exists.");
      offerReplace("#hfsExtractOut", existsText(e, "A file in the output folder"), () => runHFSExtract(false, true));
      return;
    }
    hfsMsg((dry ? "Preview" : "Extract") + " failed: " + e.message);
  }
}
async function findHFSImages() {
  const box = $("#hfsPicker");
  box.innerHTML = '<span class="muted">Scanning…</span>';
  const found = [];
  const queue = [""];
  let seen = 0;
  try {
    while (queue.length && seen < 500 && found.length < 200) {
      const dir = queue.shift(); seen++;
      const b = await api("/api/browse?path=" + encodeURIComponent(dir));
      for (const e of b.entries || []) {
        if (e.is_dir) { if (!e.name.startsWith(".")) queue.push(e.path); }
        else if (isHFSImageName(e.name)) found.push(e.path);
      }
    }
  } catch (e) { box.innerHTML = ""; hfsMsg("Scan failed: " + e.message); return; }
  $("#hfsImages").innerHTML = found.map(p => '<option value="' + esc(p) + '"></option>').join("");
  box.innerHTML = found.length ? '<span class="muted">Images found:</span>' + found.map(p => '<button type="button" class="mini mono" data-img="' + esc(p) + '">' + esc(p) + '</button>').join("")
    : '<span class="muted">No .dsk, .img, .dc42, .toast, or .hfs files found. You can still type any path.</span>';
  box.querySelectorAll("[data-img]").forEach(b => b.onclick = () => { $("#hfsPath").value = b.dataset.img; inspectHFS(); });
}
$("#hfsForm").onsubmit = (ev) => { ev.preventDefault(); inspectHFS(); };
$("#hfsFind").onclick = findHFSImages;
$("#hfsPreview").onclick = () => runHFSExtract(true);
$("#hfsExtract").onclick = () => { if (confirm("Extract " + hfsCurrent + " now?")) runHFSExtract(false); };
async function runHFSFixIcons(overwrite) {
  if (!hfsCurrent) { hfsMsg("Inspect an HFS image first."); return; }
  if (!confirm("Create a repaired copy of " + hfsCurrent + " with fixed icon flags and stripped Desktop DB?")) return;
  $("#hfsFixIconsBtn").disabled = true;
  try {
    const x = await post("/api/hfs/fix-icons", overwrite === true ? { path: hfsCurrent, overwrite: true } : { path: hfsCurrent });
    const outPath = x.out || x.output || "";
    hfsMsg("Created fixed image " + outPath + " (" + (x.changed || 0) + " fixed, " + (x.deleted || 0) + " deleted).", true);
    $("#hfsExtractOut").innerHTML = '<div class="row" style="margin-top:8px"><span class="mono">' + esc(outPath) + '</span>' +
      '<span class="pill">' + esc(x.volume_name || "") + '</span>' +
      '<button type="button" class="sec mini" id="hfsInspectFixed">Inspect Fixed Image</button></div>' + fixIconsHTML(x);
    $("#hfsInspectFixed").onclick = () => { $("#hfsPath").value = outPath; inspectHFS(); };
  } catch (e) {
    if (isExistsConflict(e)) {
      hfsMsg("No fixed image was written: a file with the output name already exists.");
      offerReplace("#hfsExtractOut", existsText(e, "The fixed image"), () => runHFSFixIcons(true));
    } else {
      hfsMsg("Fix icons in image failed: " + e.message);
    }
  } finally {
    $("#hfsFixIconsBtn").disabled = isReadOnly;
  }
}
$("#hfsFixIconsBtn").onclick = runHFSFixIcons;
$("#hfsOut").oninput = () => { $("#hfsExtract").disabled = true; };
$("#hfsBackend").onchange = () => { $("#hfsExtract").disabled = true; };
function hfsCreateMsg(text, ok) { const m = $("#hfsCreateMsg"); m.textContent = text; m.className = "msg show " + (ok ? "ok" : "err"); }
function fileToBase64(file) {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => {
      const bytes = new Uint8Array(r.result);
      let bin = "";
      for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
      resolve(btoa(bin));
    };
    r.onerror = () => reject(r.error || new Error("failed to read file"));
    r.readAsArrayBuffer(file);
  });
}
function syncHFSCreateControls() {
  const fs = $("#hfsCreateFS").value;
  const boot = $("#hfsCreateBootable").checked;
  const hasDriver = $("#hfsCreateDriver").files && $("#hfsCreateDriver").files.length > 0;
  const fmtEl = $("#hfsCreateFmt");
  if ((boot || hasDriver) && fmtEl.value !== "apm") {
    fmtEl.value = "apm";
  } else if (fs === "hfs+" && fmtEl.value === "dc42") {
    fmtEl.value = "raw";
  }
  const ext = fmtEl.value === "dc42" ? ".dc42" : (fmtEl.value === "apm" ? ".hda" : ".dsk");
  $("#hfsCreateOut").placeholder = "(default: <folder>" + ext + ")";
}
$("#hfsCreateFS").onchange = syncHFSCreateControls;
$("#hfsCreateFmt").onchange = syncHFSCreateControls;
$("#hfsCreateBootable").onchange = syncHFSCreateControls;
$("#hfsCreateDriver").onchange = syncHFSCreateControls;
async function runHFSCreate(ev, overwrite) {
  if (ev) ev.preventDefault();
  const src = $("#hfsCreateSrc").value.trim();
  if (!src) { hfsCreateMsg("Enter a source folder under the share root."); return; }
  const body = {
    src,
    filesystem: $("#hfsCreateFS").value,
    size: $("#hfsCreateSize").value,
    format: $("#hfsCreateFmt").value,
    backend: $("#hfsCreateBackend").value,
    bootable: $("#hfsCreateBootable").checked,
  };
  const out = $("#hfsCreateOut").value.trim();
  if (out) body.out = out;
  const name = $("#hfsCreateName").value.trim();
  if (name) body.name = name;
  const bless = $("#hfsCreateBless").value.trim();
  if (bless) body.bless = bless;
  if (overwrite === true) body.overwrite = true;
  $("#hfsCreateBtn").disabled = true;
  $("#hfsCreateOutBox").innerHTML = "";
  try {
    const drvFile = $("#hfsCreateDriver").files && $("#hfsCreateDriver").files[0];
    if (drvFile) {
      body.driver_base64 = await fileToBase64(drvFile);
    }
    const x = await post("/api/hfs/create", body);
    const createdPath = x.out || x.output || "";
    hfsCreateMsg("Created " + createdPath + " (" + fmtSize(x.image_size) + ", " + x.files + " file(s), " + x.folders + " folder(s)).", true);
    let pills = '<span class="pill">' + esc(x.volume_name) + '</span>' +
      '<span class="pill">' + esc(x.filesystem || "hfs") + '</span>' +
      '<span class="pill">' + esc(x.format) + '</span>';
    if (x.bootable) pills += '<span class="pill">bootable (' + esc(x.driver || "driver") + ')</span>';
    if (x.blessed_folder) pills += '<span class="pill">blessed: ' + esc(x.blessed_folder) + '</span>';
    $("#hfsCreateOutBox").innerHTML = '<div class="row" style="margin-top:8px"><span class="mono">' + esc(createdPath) + '</span>' +
      pills +
      '<button type="button" class="sec mini" id="hfsInspectCreated">Inspect Created Image</button></div>';
    $("#hfsInspectCreated").onclick = () => { $("#hfsPath").value = createdPath; inspectHFS(); };
  } catch (e) {
    if (isExistsConflict(e)) {
      hfsCreateMsg("No image was written: a file already exists at the output path.");
      offerReplace("#hfsCreateOutBox", existsText(e, "A file at the output path"), () => runHFSCreate(null, true));
    } else {
      hfsCreateMsg("Create failed: " + e.message);
    }
  } finally {
    $("#hfsCreateBtn").disabled = isReadOnly;
  }
}
$("#hfsCreateForm").onsubmit = runHFSCreate;

// ---------- BlueSCSI / ZuluSCSI Prep ----------
function bsMsg(text, ok) { const m = $("#bsMsg"); m.textContent = text; m.className = "msg show " + (ok ? "ok" : "err"); }
function updateBSPreview() {
  const kind = $("#bsKind").value;
  const id = $("#bsID").value;
  let raw = $("#bsLabel").value.trim();
  if (!raw) {
    const src = $("#bsSrc").value.trim().replace(/[\\/]+$/, "");
    if (src) {
      let base = src.split(/[\\/]/).pop() || "";
      if (kind === "cd" || /\.[a-z0-9]{1,5}$/i.test(base)) base = base.replace(/\.[^.]+$/, "");
      raw = base;
    }
  }
  const safe = raw.replace(/[^A-Za-z0-9_-]+/g, "_").replace(/^[_-]+|[_-]+$/g, "").slice(0, 32) || (kind === "cd" ? "MacCD" : "MacHD");
  $("#bsPreview").textContent = kind === "cd" ? ("CD" + id + "0_2048_" + safe + ".iso") : ("HD" + id + "0_512_" + safe + ".hda");
  const isCD = kind === "cd";
  $("#bsSizeWrap").hidden = isCD;
  $("#bsStripWrap").hidden = isCD;
}
$("#bsKind").onchange = () => {
  $("#bsID").value = $("#bsKind").value === "cd" ? "3" : "1";
  updateBSPreview();
};
["#bsID", "#bsLabel", "#bsSrc"].forEach(sel => { $(sel).oninput = updateBSPreview; });
updateBSPreview();

async function runBlueSCSI(ev, overwrite) {
  if (ev) ev.preventDefault();
  if (isReadOnly) return;
  const src = $("#bsSrc").value.trim();
  if (!src) { bsMsg("Enter a source folder or disk image under the share root."); return; }
  const kind = $("#bsKind").value;
  const body = {
    src,
    kind,
    id: parseInt($("#bsID").value, 10),
  };
  const outDir = $("#bsOutDir").value.trim();
  if (outDir) body.out_dir = outDir;
  const label = $("#bsLabel").value.trim();
  if (label) body.label = label;
  if (overwrite === true) body.overwrite = true;
  if (kind === "hd") {
    body.size = $("#bsSize").value;
    body.strip_desktop = $("#bsStripDesktop").checked;
  }
  $("#bsBtn").disabled = true;
  $("#bsOutBox").innerHTML = "";
  try {
    const x = await post("/api/hfs/bluescsi", body);
    const outPath = x.out || x.output || "";
    bsMsg("Prepared " + outPath + " (" + fmtSize(x.image_size) + ", SCSI ID " + x.scsi_id + ", " + x.sector_size + "B sectors).", true);
    let h = '<div class="row" style="margin-top:8px"><span class="mono">' + esc(outPath) + '</span>' +
      '<span class="pill">' + esc(x.kind.toUpperCase()) + ' ID ' + esc(x.scsi_id) + '</span>';
    if (x.volume_name) h += '<span class="pill">' + esc(x.volume_name) + '</span>';
    if (x.kind === "hd") h += '<button type="button" class="sec mini" id="bsInspectOut">Inspect Prepared Image</button>';
    h += '</div>';
    $("#bsOutBox").innerHTML = h;
    if ($("#bsInspectOut")) {
      $("#bsInspectOut").onclick = () => { $("#hfsPath").value = outPath; inspectHFS(); };
    }
    loadActivity();
  } catch (e) {
    if (isExistsConflict(e)) {
      bsMsg("No image was written: a file with the prepared name already exists.");
      offerReplace("#bsOutBox", existsText(e, "The prepared image"), () => runBlueSCSI(null, true));
    } else {
      bsMsg("BlueSCSI prep failed: " + e.message);
    }
  } finally {
    $("#bsBtn").disabled = isReadOnly;
  }
}
$("#bsForm").onsubmit = runBlueSCSI;


// ---------- Add files ----------
function updateAddDest() {
  const d = $("#addDest");
  if (d) d.textContent = curDir ? curDir : "All files (top folder)";
}
$("#addChangeDest").onclick = () => toggleDestPicker();
function inlineResult(sel, text, ok) {
  const el = $(sel);
  if (!el) return;
  el.innerHTML = text ? '<p class="note ' + (ok ? '' : '') + '" role="status" style="' + (ok ? 'background:var(--ok-soft)' : 'background:var(--err-soft);color:var(--err)') + '">' + esc(text) + '</p>' : '';
}

// ---------- Fix problems ----------
const ISSUE_GROUP = {
  missing_type_creator: ["Files a Mac may not recognize", "These files have no Type and Creator codes, so a Classic Mac may not know what they are or which app opens them. Disk images often have none, which is normal."],
  orphaned_sidecar: ["Metadata files with no matching file", "These hidden companion files hold Mac information for a file that is no longer there."],
  corrupt_appledouble: ["Damaged metadata files", "These companion files can't be read, so the Mac information in them may be lost."],
  corrupt_metadata: ["Files with damaged Mac information", "The stored Mac information for these files can't be read."],
  duplicate_metadata: ["Files with duplicate metadata", "These files have Mac information stored in more than one place."],
  zero_byte_resource_fork: ["Files with an empty resource fork", "These files have an empty resource fork. This is usually harmless."],
};
let fixReport = null;
async function loadFixPage() {
  const sum = $("#fixSummary");
  sum.textContent = "Checking your files…";
  $("#fixGroups").innerHTML = "";
  try {
    const rep = await api("/api/audit?path=&recursive=true");
    fixReport = rep;
    const issues = rep.issues || [];
    if (!issues.length) {
      sum.innerHTML = '<p><b>No problems found.</b> Checked ' + rep.files_scanned + ' files in ' + rep.dirs_scanned + ' folders.</p>';
      return;
    }
    sum.innerHTML = '<p>Checked <b>' + rep.files_scanned + '</b> files in <b>' + rep.dirs_scanned + '</b> folders and found <b>' + rep.issue_count + '</b> thing' + (rep.issue_count === 1 ? '' : 's') + ' to look at.</p>';
    const groups = {};
    issues.forEach(i => { (groups[i.kind] = groups[i.kind] || []).push(i); });
    const order = Object.keys(groups).sort((a, b) => (a === "missing_type_creator" ? -1 : b === "missing_type_creator" ? 1 : a.localeCompare(b)));
    $("#fixGroups").innerHTML = order.map(k => {
      const g = ISSUE_GROUP[k] || [k.replace(/_/g, " "), ""];
      return '<div class="issue-group"><h3><span>' + esc(g[0]) + '</span><span class="pill">' + groups[k].length + '</span></h3>' +
        (g[1] ? '<p class="muted small" style="margin:8px 12px 0">' + esc(g[1]) + '</p>' : '') +
        '<ul>' + groups[k].slice(0, 200).map(i => '<li><span class="p">' + esc(i.path || "/") + '</span>' +
          (k === "orphaned_sidecar" || k === "corrupt_appledouble" ? '' : '<button type="button" class="mini" data-open="' + esc(i.path) + '">Show file</button>') + '</li>').join("") + '</ul></div>';
    }).join("");
    $("#fixGroups").querySelectorAll("[data-open]").forEach(b => b.onclick = async () => {
      const p = b.dataset.open;
      showTab("browse");
      await browse(parentOf(p));
      await inspect(p, { fromList: true });
    });
  } catch (e) {
    if (e.auth) return;
    sum.innerHTML = '<p class="msg show err">Couldn\'t check your files: ' + esc(e.message) + '</p>';
  }
}
async function runFolderFix(dry) {
  const out = $("#fixFolderOut");
  const path = $("#fixFolderPath").value.trim();
  out.innerHTML = '<p class="muted">' + (dry ? 'Checking…' : 'Applying…') + '</p>';
  try {
    const x = await post("/api/fix-tc", { path, dry_run: dry, recursive: true, force: $("#fixFolderForce").checked });
    if (dry) {
      out.innerHTML = '<div class="preview-box"><b>Preview.</b> Nothing has changed yet.' + fixHTML(x) + '</div>';
      $("#fixFolderApply").disabled = isReadOnly || !x.changed;
    } else {
      out.innerHTML = '<div class="result-box"><b>Done.</b>' + fixHTML(x) + '</div>';
      $("#fixFolderApply").disabled = true;
      showMsg("Fixed " + x.changed + " file" + (x.changed === 1 ? "" : "s"), true);
      loadFixPage();
      loadActivity();
    }
  } catch (e) { out.innerHTML = '<p class="msg show err">' + (dry ? 'Preview' : 'Fix') + ' failed: ' + esc(e.message) + '</p>'; }
}
$("#fixFolderPrev").onclick = () => runFolderFix(true);
$("#fixFolderApply").onclick = () => { if (isReadOnly) return; if (confirm("Apply these fixes now? The preview lists every file that will change.")) runFolderFix(false); };
["#fixFolderPath", "#fixFolderForce"].forEach(s => $(s).addEventListener("change", () => { $("#fixFolderApply").disabled = true; }));

// ---------- Start ----------
function startApp() {
  if (started) return;
  started = true;
  showTab("browse");
}
(async () => {
  await loadStatus();
  if (document.body.classList.contains("locked")) return;
  loadActivity(); loadQuickAudit();
  startApp();
})();
setInterval(() => { if (document.body.classList.contains("locked")) return; loadStatus(); if (currentTab === "dash") loadActivity(); }, 5000);

// ---------- Destination folder picker for Add files ----------
let destDir = "";
async function renderDestPicker() {
  const crumbs = $("#destCrumbs"), list = $("#destList");
  list.innerHTML = '<li class="list-loading">Loading folders…</li>';
  try {
    const b = await api("/api/browse?path=" + encodeURIComponent(destDir));
    destDir = b.path;
    const parts = b.path ? b.path.split("/") : [];
    let h = '<span class="muted small">Folder:</span> ' + (parts.length ? '<a href="#" data-p="">All files</a>' : '<b>All files</b>');
    parts.forEach((p, i) => { h += ' <span class="sep">/</span> ' + (i === parts.length - 1 ? '<b>' + esc(p) + '</b>' : '<a href="#" data-p="' + esc(parts.slice(0, i + 1).join("/")) + '">' + esc(p) + '</a>'); });
    crumbs.innerHTML = h;
    crumbs.querySelectorAll("a").forEach(a => a.onclick = (ev) => { ev.preventDefault(); destDir = a.dataset.p; renderDestPicker(); });
    const dirs = (b.entries || []).filter(e => e.is_dir && e.name !== ".AppleDouble");
    list.innerHTML = dirs.length ? dirs.map(e => '<li><button type="button" class="item" data-p="' + esc(e.path) + '"><span class="ficon folder">' + ICONS.folder + '</span><span class="fmain"><span class="fname">' + esc(e.name) + '</span></span><span class="chev" aria-hidden="true">›</span></button></li>').join("") : '<li class="list-empty">No folders inside this one.</li>';
    list.querySelectorAll("[data-p]").forEach(btn => btn.onclick = () => { destDir = btn.dataset.p; renderDestPicker(); });
  } catch (e) { if (!e.auth) list.innerHTML = '<li class="list-error">Couldn\'t load folders: ' + esc(e.message) + '</li>'; }
}
function toggleDestPicker(force) {
  const box = $("#destPicker");
  const open = force !== undefined ? force : box.hidden;
  box.hidden = !open;
  $("#addChangeDest").setAttribute("aria-expanded", String(open));
  if (open) { destDir = curDir; renderDestPicker(); }
}
$("#destUse").onclick = async () => {
  toggleDestPicker(false);
  curDir = destDir;
  lastBrowse = null;
  updateAddDest();
  showMsg("New files will be saved in " + (curDir || "All files") + ".", true);
};

// ---------- Download a folder, or repack an archive, as one file ----------

async function downloadAPI(url, fallbackName) {
  const hdrs = {};
  if (authToken) hdrs["Authorization"] = "Bearer " + authToken;
  const rr = await fetch(url, { headers: hdrs });
  if (!rr.ok) {
    let msg = "HTTP " + rr.status;
    try { const j = await rr.json(); if (j && j.error) msg = j.error; } catch (e) { /* not JSON */ }
    throw new Error(msg);
  }
  let name = fallbackName;
  const cd = rr.headers.get("Content-Disposition") || "";
  const m = /filename\*=UTF-8''([^;]+)/.exec(cd);
  if (m) { try { name = decodeURIComponent(m[1]); } catch (e) { /* keep fallback */ } }
  const blob = await rr.blob();
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 5000);
  return name;
}

function updateFolderDownload() {
  const base = curDir ? baseOf(curDir) : "share";
  const z = $("#btnFolderZip"), h = $("#btnFolderHFS");
  if (z) z.onclick = async (ev) => {
    ev.preventDefault();
    try { const n = await downloadAPI("/api/bundle?format=zip&path=" + encodeURIComponent(curDir), base + ".zip"); showMsg("Downloaded " + n, true); }
    catch (e) { showMsg("Download failed: " + e.message); }
  };
  if (h) h.onclick = async (ev) => {
    ev.preventDefault();
    try { const n = await downloadAPI("/api/bundle?format=hfs&path=" + encodeURIComponent(curDir), base + ".dsk"); showMsg("Downloaded " + n, true); }
    catch (e) { showMsg("Download failed: " + e.message); }
  };
}

// Apple II Documentation Project: matching manuals on the file details page.
const APPLE2_DISK_EXTS = [".dsk", ".po", ".do", ".2mg", ".nib", ".woz", ".shk"];
let apple2DocsEnabled = null;
function isApple2DiskName(name) { return APPLE2_DISK_EXTS.includes(extOf(String(name || ""))); }
async function loadApple2Manuals(path) {
  const box = $("#a2Manuals");
  if (!box) return;
  try {
    if (apple2DocsEnabled === null) {
      const c = await api("/api/archive/connectors");
      const found = (c.connectors || []).find(x => x.id === "apple2-docs");
      apple2DocsEnabled = !!(found && found.enabled);
    }
    // Turned off: don't ask for suggestions at all.
    if (!apple2DocsEnabled || !$("#a2Manuals")) return;
    const r = await api("/api/archive/apple2-docs/suggest?path=" + encodeURIComponent(path));
    const target = $("#a2Manuals");
    if (!target || selected !== path || !r.apple2) return;
    const list = Array.isArray(r.suggestions) ? r.suggestions : [];
    let h = '<div class="tool-group" id="a2ManualsBox"><h3>Matching Apple II manuals</h3>';
    if (r.volume_name) h += '<p class="muted small">Volume name: <span class="mono">' + esc(r.volume_name) + '</span></p>';
    if (!list.length) h += '<p class="muted small">No matching manuals found in the Apple II Documentation Project.</p>';
    h += '<ul class="plain">';
    list.forEach((m, i) => {
      const rec = m.record || {};
      h += '<li><a href="' + esc(rec.source_url || "") + '" target="_blank" rel="noopener noreferrer">' + esc(rec.title || "") + '</a>' +
        (rec.rights_status === "unclear" ? ' <span class="muted small" title="' + esc(rec.license_note || "") + '">Rights unclear</span>' : '') +
        (m.folder ? ' <span class="muted small">' + esc(m.folder) + '</span>' : '') +
        (isReadOnly ? '' : ' <button type="button" class="sec mini" data-a2dl="' + i + '">Download to share</button>') +
        ' <span class="small" data-a2msg="' + i + '"></span></li>';
    });
    h += '</ul></div>';
    target.innerHTML = h;
    const dir = parentOf(path);
    target.querySelectorAll("[data-a2dl]").forEach(btn => {
      btn.onclick = async () => {
        const i = +btn.dataset.a2dl;
        const m = list[i];
        const msg = target.querySelector('[data-a2msg="' + i + '"]');
        btn.disabled = true;
        if (msg) msg.textContent = "Downloading…";
        try {
          const x = await post("/api/archive/apple2-docs/download", { id: m.folder || "", file: m.path, dir: dir || "" });
          if (msg) msg.textContent = "Saved " + (x.fetched || (m.record && m.record.title) || "") + ".";
          browse(curDir);
        } catch (e) {
          btn.disabled = false;
          if (msg) msg.textContent = "Couldn't download: " + e.message;
        }
      };
    });
  } catch (e) {
    // Suggestions are optional; leave the details page as it is.
  }
}

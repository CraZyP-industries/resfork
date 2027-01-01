// Internet Archive search in the ResFork web UI. All archive.org text is untrusted.
(() => {
  const ia = {
    enabled: false, configured: null, readOnly: true, limit: 0,
    connectors: [], active: null,
    searchSeq: 0, itemSeq: 0, statusSeq: 0, pickerSeq: 0,
    query: null, results: null, item: null, file: null,
    filePage: 1, busy: false, conflict: null, picker: null, savedDir: "", dirChosen: false
  };
  const currentID = () => (ia.active && ia.active.id) ? ia.active.id : "internet-archive";
  const baseAPI = () => "/api/archive/" + encodeURIComponent(currentID()) + "/";
  const isIA = () => currentID() === "internet-archive";
  const el = (tag, text, cls) => {
    const e = document.createElement(tag);
    if (text !== undefined && text !== null) e.textContent = String(text);
    if (cls) e.className = cls;
    return e;
  };
  const clear = (node) => node.replaceChildren();
  function button(text, cls, fn) {
    const b = el("button", text, cls);
    b.type = "button";
    b.addEventListener("click", fn);
    return b;
  }
  function note(node, text, kind) {
    node.textContent = text || "";
    node.className = text ? ("ia-note" + (kind ? " " + kind : "")) : "";
  }
  function validID(id) {
    if (typeof id !== "string") return false;
    if (isIA()) return /^[A-Za-z0-9._@-]+$/.test(id) && id !== "." && id !== "..";
    return !id.includes("\\") && !id.split("/").includes("..");
  }
  function external(text, href) {
    const a = el("a", text);
    a.href = href;
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    return a;
  }
  function itemLink(id, url) {
    if (isIA()) {
      return validID(id) ? external("View on archive.org", "https://archive.org/details/" + encodeURIComponent(id)) : el("span");
    }
    if (url && (url.startsWith("https://") || url.startsWith("http://"))) {
      return external("View on " + ((ia.active && ia.active.name) || "source"), url);
    }
    return el("span");
  }
  function bytes(n) {
    n = Number(n);
    return Number.isFinite(n) && n >= 0 ? fmtSize(n) : "Size unknown";
  }
  function joined(parts) {
    const box = el("div", "", "ia-meta");
    parts.filter(Boolean).forEach(p => box.append(typeof p === "string" || typeof p === "number" ? el("span", p) : p));
    return box;
  }
  function focused(node) {
    node.focus({preventScroll: true});
    node.scrollIntoView({block: "start", behavior: "instant"});
  }
  const folderName = (dir) => dir ? dir : "Share root";
  const disabled = () => ia.readOnly || isReadOnly;

  function refreshControls() {
    const ro = disabled();
    $("#iaReadOnly").hidden = !(ro && ia.enabled);
    const f = ia.file;
    const tooBig = !!(f && ia.limit && Number(f.size) > ia.limit);
    const anonymousBlocked = !!(f && f.status === "restricted" && $("#iaAnonymous").checked);
    ["#iaDir", "#iaChooseDir", "#iaName", "#iaUnpack", "#iaFix", "#iaAnonymous"].forEach(s => $(s).disabled = ro || ia.busy);
    $("#iaDownloadBtn").disabled = ro || ia.busy || !ia.enabled || !f || !f.available || tooBig || anonymousBlocked;
    $("#iaDownloadBtn").textContent = ia.busy ? "Downloading…" : "Download to share";
    $("#iaDownloadCancel").disabled = ia.busy;
    $("#iaBack").disabled = ia.busy;
    $("#iaDerived").disabled = ia.busy;
    $("#iaSearchBtn").disabled = ia.busy || !ia.enabled;
    document.querySelectorAll("#tab-archive [data-ia-pick]").forEach(b => {
      b.disabled = ro || ia.busy || b.dataset.iaBlocked === "1";
    });
    document.querySelectorAll("#tab-archive [data-ia-open]").forEach(b => b.disabled = ia.busy);
    $("#iaReplace").disabled = ro || ia.busy;
    $("#iaKeep").disabled = ia.busy;
    $("#iaRename").disabled = ia.busy;
    document.querySelectorAll("#iaPicker button:not(.info-btn)").forEach(b => {
      if (b.id === "iaPickerUse") b.disabled = ro || ia.busy || !ia.picker;
      else if (b.id === "iaPickerUp") b.disabled = ro || ia.busy || !ia.picker || ia.picker.at_root;
      else if (b.id !== "iaPickerClose") b.disabled = ro || ia.busy;
    });
    if (ia.results) {
      const r = ia.results;
      $("#iaPrev").disabled = ia.busy || ia.searching || r.page <= 1;
      $("#iaNext").disabled = ia.busy || ia.searching || !r.results.length ||
        r.page * r.rows >= Number(r.total) || (r.page + 1) * r.rows > 10000;
    }
  }

  function renderAccount() {
    const box = $("#iaAccount");
    clear(box);
    if (ia.configured === true) {
      box.textContent = "Signed in to Internet Archive. This server has your credentials; your account's permissions still apply.";
    } else if (ia.configured === false) {
      box.textContent = "Signed out of Internet Archive. You can download public files within the site's default limits. An administrator can set up your own account on the server.";
    } else {
      box.textContent = "Couldn't check the Internet Archive account" + (ia.accountError ? ": " + ia.accountError : ".");
    }
    $("#iaAnonymousLabel").hidden = ia.configured !== true;
    if (ia.configured !== true) $("#iaAnonymous").checked = false;
  }

  async function loadAccount() {
    try {
      const c = await api("/api/archive-credentials");
      const before = ia.configured;
      ia.configured = !!c.configured;
      ia.accountError = "";
      return before !== ia.configured;
    } catch (e) {
      ia.configured = null;
      ia.accountError = e.message;
      return false;
    } finally {
      renderAccount();
    }
  }

  function resetPage() {
    ia.searchSeq++; ia.itemSeq++; ia.pickerSeq++;
    ia.enabled = false;
    ia.results = null; ia.item = null; ia.file = null; ia.query = null; ia.searching = false;
    ia.conflict = null;
    $("#iaEnabled").hidden = true;
    $("#iaResultsCard").hidden = true;
    $("#iaItemCard").hidden = true;
    $("#iaDownloadPanel").hidden = true;
    ["#iaResults", "#iaItemDetails", "#iaFiles", "#iaDownloadMsg", "#iaConflictText"].forEach(s => clear($(s)));
  }

  async function loadArchive() {
    if (ia.busy) return;
    const seq = ++ia.statusSeq;
    try {
      const [connectors, status] = await Promise.all([api("/api/archive/connectors"), api("/api/status")]);
      if (seq !== ia.statusSeq || ia.busy) return;
      ia.readOnly = !!status.read_only;
      isReadOnly = ia.readOnly;
      applyReadOnlyUI();
      ia.limit = Number(status.max_upload_mb || 512) * 1048576;
      const all = Array.isArray(connectors.connectors) ? connectors.connectors : [];
      const enabledList = all.filter(x => x && x.enabled);
      ia.connectors = enabledList;
      let c = enabledList.find(x => ia.active && x.id === ia.active.id) ||
        enabledList.find(x => x.id === "internet-archive") ||
        enabledList[0];
      if (!c || !c.enabled) {
        resetPage();
        const box = $("#iaStateMsg");
        clear(box);
        box.className = "ia-note";
        box.append(
          el("strong", "Internet Archive search is turned off. "),
          el("span", "An administrator can turn it on by setting "),
          el("code", "archive_internet_archive_enabled: true"),
          el("span", " in the server's config file, or by starting the server with "),
          el("code", "--archive-internet-archive-enabled"),
          el("span", ". Restart the server after changing the config file.")
        );
        box.append(
          el("span", " To browse Apple II Diskware instead, start the server with "),
          el("code", "--archive-apple2-diskware-enabled"),
          el("span", " or set "),
          el("code", "archive_apple2_diskware_enabled: true"),
          el("span", ". For Apple II manuals, use "),
          el("code", "--archive-apple2-docs-enabled"),
          el("span", ".")
        );
        box.hidden = false;
        return;
      }
      ia.enabled = true;
      ia.active = c;
      const sel = $("#iaConnector");
      if (sel) {
        clear(sel);
        enabledList.forEach(x => {
          const opt = el("option", x.name || x.id);
          opt.value = x.id;
          if (x.id === c.id) opt.selected = true;
          sel.append(opt);
        });
        if ($("#iaConnectorRow")) $("#iaConnectorRow").hidden = enabledList.length <= 1 && !(c.caps && c.caps.browse);
        if ($("#iaBrowseBtn")) $("#iaBrowseBtn").hidden = !(c.caps && c.caps.browse);
      }
      const connectorNote = $("#iaConnectorNote");
      if (connectorNote) {
        connectorNote.textContent = c.id === "apple2-diskware"
          ? "Apple II Diskware: browse DOS, Manzanita Software Systems, Pascal and ProDOS disks from mirrors.apple2.org.za, or search the collection. Files are saved as-is."
          : c.id === "apple2-docs"
            ? "Apple II Documentation Project: browse, search and download manuals and other Apple II documentation from mirrors.apple2.org.za."
            : "";
        connectorNote.hidden = !connectorNote.textContent;
      }
      const keepAsIs = c.id === "apple2-diskware" || c.id === "apple2-docs";
      if ($("#iaUnpackLabel")) $("#iaUnpackLabel").hidden = keepAsIs;
      if ($("#iaAccountRow")) $("#iaAccountRow").hidden = !isIA();
      if ($("#iaScope") && $("#iaScope").parentElement) $("#iaScope").parentElement.hidden = !isIA();
      $("#iaStateMsg").hidden = true;
      $("#iaEnabled").hidden = false;
      await loadAccount();
      if (!ia.dirChosen) $("#iaDir").value = curDir || "";
      refreshControls();
    } catch (e) {
      if (seq !== ia.statusSeq) return;
      const box = $("#iaStateMsg");
      note(box, "Couldn't load Internet Archive search: " + e.message + " ", "err");
      box.append(button("Try again", "mini", () => loadArchive()));
      box.hidden = false;
    }
  }

  function handleDisabled(e) {
    if (e.status === 403 && /turned off/i.test(e.message || "")) {
      loadArchive();
      return true;
    }
    return false;
  }

  async function search(query, page) {
    if (!ia.enabled || ia.busy) return;
    const seq = ++ia.searchSeq;
    ia.searching = true;
    const p = new URLSearchParams({q: query.q, page: String(page), rows: "25"});
    if (query.all) p.set("all_media", "true");
    closeItem(false);
    $("#iaResultsCard").hidden = false;
    $("#iaResults").replaceChildren();
    $("#iaPaging").hidden = true;
    clear($("#iaSearchLink"));
      note($("#iaResultsMsg"), isIA() ? "Searching Internet Archive…" : "Searching " + ((ia.active && ia.active.name) || "archive") + "…");
    refreshControls();
    try {
      const r = await api(baseAPI() + "search?" + p.toString());
      if (seq !== ia.searchSeq) return;
      r.results = Array.isArray(r.results) ? r.results : [];
      ia.results = r;
      ia.query = query;
      const list = el("ul", "", "ia-list");
      r.results.forEach(hit => {
        const li = el("li", "", "ia-entry");
        const text = el("div", "", "ia-entry-text");
        text.append(el("div", hit.title || hit.identifier || "Untitled", "ia-title"));
        const count = Number(hit.downloads);
        text.append(joined([
          hit.creator ? String(hit.creator) : "",
          hit.year ? String(hit.year) : "",
          hit.mediatype ? String(hit.mediatype) : "",
          count > 0 ? count.toLocaleString() + " downloads" : "",
          itemLink(hit.identifier, hit.item_url)
        ]));
        const open = button("View files", "sec", () => openItem(hit.identifier, false));
        open.dataset.iaOpen = "1";
        open.disabled = !validID(hit.identifier);
        li.append(text, open);
        list.append(li);
      });
      $("#iaResults").append(list);
      const total = Number(r.total) || 0;
      if (!r.results.length) {
        note($("#iaResultsMsg"), page === 1
          ? "No results found for “" + query.q + "”. Try other words" + (query.all ? "." : " or search in All media.")
          : "There are no results on this page.");
      } else {
        note($("#iaResultsMsg"), "");
        $("#iaResultsMsg").append(el("span", total.toLocaleString() + (total === 1 ? " result" : " results") +
          " for “" + query.q + "”" + (r.cached ? " · saved search results" : ""), "muted"));
      }
      if (r.partial) {
        $("#iaResultsMsg").append(el("span", " The search reached its folder limit; these results cover only part of the collection.", "muted"));
      }
      const pages = Math.max(1, Math.ceil(Math.min(total, 10000) / r.rows));
      $("#iaPage").textContent = "Page " + r.page + " of " + pages;
      $("#iaPaging").hidden = !(r.results.length || page > 1);
      const link = el("div", "", "ia-meta");
      try {
        const u = new URL(r.search_url);
        if (u.protocol === "https:" && u.hostname === "archive.org" && !u.port && !u.username && !u.password) {
          link.append(external("See this search on archive.org", u.href));
        }
      } catch (_) { /* Omit a missing or invalid link. */ }
      if (total > 10000 && (r.page + 1) * r.rows > 10000) {
        link.append(el("span", "ResFork shows up to 10,000 results. Use more specific search text."));
      }
      $("#iaSearchLink").append(link);
    } catch (e) {
      if (seq !== ia.searchSeq) return;
      note($("#iaResultsMsg"), "Search failed: " + e.message + " ", "err");
      const retry = button("Try again", "mini", () => search(query, page));
      $("#iaResultsMsg").append(retry);
      if (ia.results && ia.query && ia.query === query) {
        const back = button("Show page " + ia.results.page, "mini", () => search(query, ia.results.page));
        $("#iaResultsMsg").append(back);
      }
      handleDisabled(e);
    } finally {
      if (seq === ia.searchSeq) {
        ia.searching = false;
        refreshControls();
      }
    }
  }

  function clearConflict() {
    ia.conflict = null;
    $("#iaConflict").hidden = true;
  }
  function closePicker() {
    ia.pickerSeq++;
    ia.picker = null;
    $("#iaPicker").hidden = true;
  }
  function closeItem(restore) {
    ia.itemSeq++;
    ia.item = null;
    ia.file = null;
    clearConflict();
    closePicker();
    $("#iaItemCard").hidden = true;
    $("#iaDownloadPanel").hidden = true;
    $("#iaResultsCard").hidden = !(ia.enabled && ia.query);
    if (restore) {
      const target = document.querySelector("#iaResults h2") || $("#iaQuery");
      if (target) {
        if (target.tagName === "H2") target.tabIndex = -1;
        focused(target);
      }
    }
  }

  async function openItem(id, derived, keepFilter) {
    if (!ia.enabled || ia.busy || !validID(id)) return;
    const seq = ++ia.itemSeq;
    $("#iaResultsCard").hidden = true;
    $("#iaItemCard").hidden = false;
    $("#iaItemBody").hidden = true;
    clearConflict();
    closePicker();
    ia.file = null;
    ia.item = null;
    $("#iaDownloadPanel").hidden = true;
    if (!keepFilter) {
      $("#iaFilter").value = "";
      ia.filePage = 1;
    }
    $("#iaDerived").checked = !!derived;
    setItemTitle("Item details");
    note($("#iaItemMsg"), "Loading item…");
    if (!keepFilter) focused($("#iaItemTitle"));
    try {
      const p = new URLSearchParams({id: id});
      if (derived) p.set("show_derived", "true");
      const item = await api(baseAPI() + "item?" + p.toString());
      if (seq !== ia.itemSeq) return;
      item.files = Array.isArray(item.files) ? item.files : [];
      ia.item = item;
      ia.itemID = id;
      setItemTitle(item.title || item.identifier || id);
      note($("#iaItemMsg"), "");
      const details = $("#iaItemDetails");
      clear(details);
      const dl = el("dl");
      const add = (k, v) => {
        if (v === undefined || v === null || v === "") return;
        const dd = el("dd");
        dd.append(typeof v === "object" ? v : document.createTextNode(String(v)));
        dl.append(el("dt", k), dd);
      };
      add("Identifier", item.identifier || id);
      add("Creator", item.creator);
      add("Year", item.year);
      add("Media", item.mediatype);
      if (item.license_url) {
        let license = String(item.license_url);
        try {
          const u = new URL(license);
          if (u.protocol === "https:" || u.protocol === "http:") license = external(String(item.license_url), u.href);
        } catch (_) { /* Show non-URL license text as plain text. */ }
        add("License", license);
      }
      add("Original item", itemLink(id, item.item_url));
      details.append(dl);
      if (item.note) details.append(el("div", item.note, "ia-note"));
      $("#iaItemBody").hidden = false;
      renderFiles();
    } catch (e) {
      if (seq !== ia.itemSeq) return;
      note($("#iaItemMsg"), "Couldn't load this item: " + e.message + " ", "err");
      $("#iaItemMsg").append(button("Try again", "mini", () => openItem(id, derived, keepFilter)));
      handleDisabled(e);
    }
    refreshControls();
  }

  function setItemTitle(title) {
    // Keep the heading's info button when changing its text.
    const h = $("#iaItemTitle");
    Array.from(h.childNodes).forEach(n => {
      if (!(n.nodeType === 1 && n.classList.contains("info-btn"))) n.remove();
    });
    h.prepend(document.createTextNode(title));
  }

  function renderFiles() {
    const item = ia.item;
    if (!item) return;
    const box = $("#iaFiles");
    clear(box);
    const filter = $("#iaFilter").value.trim().toLowerCase();
    const files = item.files.filter(f => !filter ||
      (String(f.name || "") + " " + String(f.format || "")).toLowerCase().includes(filter));
    const per = 50;
    const pages = Math.max(1, Math.ceil(files.length / per));
    ia.filePage = Math.min(Math.max(1, ia.filePage), pages);
    let summary = files.length.toLocaleString() + (files.length === 1 ? " file" : " files");
    if (filter) summary += " matching the filter";
    if (Number(item.hidden_files) > 0) {
      summary += " · " + Number(item.hidden_files).toLocaleString() + " derived or metadata " +
        (Number(item.hidden_files) === 1 ? "file" : "files") + " hidden";
    }
    box.append(el("div", summary, "muted"));
    if (!files.length) {
      box.append(el("p", filter ? "No files match this filter." : "This item has no files to show.", "muted"));
    }
    const list = el("ul", "", "ia-list");
    files.slice((ia.filePage - 1) * per, ia.filePage * per).forEach(f => {
      const li = el("li", "", "ia-entry");
      const text = el("div", "", "ia-entry-text");
      text.append(el("div", f.name, "mono ia-title"));
      const tooBig = !!(ia.limit && Number(f.size) > ia.limit);
      let state = "";
      if (f.status === "dark") state = "Removed";
      else if (f.status === "nodownload") state = "Not downloadable";
      else if (f.status === "restricted") state = f.available ? "Restricted: uses your account" : "Restricted: needs your Internet Archive account";
      else if (!f.available) state = "Not available";
      if (tooBig) state = "Larger than this server's download limit";
      text.append(joined([
        f.format ? String(f.format) : "",
        bytes(f.size),
        f.derived ? "Derived or metadata file" : "",
        state ? el("span", state, "pill pill-warn") : ""
      ]));
      if (f.is_dir) {
        const nextID = currentID() === "hotline" && ia.itemID ? (ia.itemID + "/" + f.name) : f.name;
        const openDir = button("Open", "sec", () => openItem(nextID, false));
        openDir.dataset.iaOpen = "1";
        li.append(text, openDir);
        if (ia.active && ia.active.caps && ia.active.caps.supports_folder_download && f.available) {
          const dlDir = button("Download folder", "sec", () => chooseFile(f));
          dlDir.dataset.iaPick = "1";
          dlDir.dataset.iaBlocked = "0";
          li.append(dlDir);
        }
      } else {
        const pick = button("Choose", "sec", () => chooseFile(f));
        pick.dataset.iaPick = "1";
        pick.dataset.iaBlocked = !f.available || tooBig ? "1" : "0";
        li.append(text, pick);
      }
      list.append(li);
    });
    box.append(list);
    $("#iaFilePaging").hidden = pages <= 1;
    $("#iaFilesPage").textContent = "Page " + ia.filePage + " of " + pages;
    $("#iaFilesPrev").disabled = ia.filePage <= 1;
    $("#iaFilesNext").disabled = ia.filePage >= pages;
    refreshControls();
  }

  function defaultName(name) {
    const parts = String(name || "").split("/");
    return Array.from(parts[parts.length - 1].trim())
      .filter(c => c.codePointAt(0) >= 32 && c.codePointAt(0) !== 127 && c !== "\\")
      .join("").trim();
  }

  function chooseFile(f) {
    if (disabled() || ia.busy || !f.available) return;
    ia.file = f;
    clearConflict();
    closePicker();
    $("#iaDownloadSource").textContent = f.name;
    $("#iaName").value = defaultName(f.name);
    note($("#iaDownloadMsg"), "");
    $("#iaDownloadActions").hidden = true;
    $("#iaProgressBox").hidden = true;
    $("#iaDownloadPanel").hidden = false;
    refreshControls();
    focused($("#iaDownloadPanel"));
  }

  function checkedDir() {
    const dir = $("#iaDir").value.trim();
    if (dir === "" || dir === "." || dir === "/") return "";
    if (dir.startsWith("/")) throw new Error("Enter a folder path relative to the share root, such as Games, or use Choose folder.");
    if (dir.replace(/\\/g, "/").split("/").includes("..")) throw new Error("The destination folder must stay inside the share. Don't use .. in its path.");
    return dir;
  }

  async function pickerLoad(dir) {
    const seq = ++ia.pickerSeq;
    ia.picker = null;
    refreshControls();
    note($("#iaPickerMsg"), "Loading folders…");
    clear($("#iaPickerList"));
    try {
      const b = await api("/api/browse?path=" + encodeURIComponent(dir));
      if (seq !== ia.pickerSeq) return;
      ia.picker = b;
      $("#iaPickerPath").textContent = folderName(b.path);
      const folders = (b.entries || []).filter(e => e.is_dir);
      const list = el("ul", "", "ia-list");
      folders.forEach(e => {
        const li = el("li", "", "ia-entry");
        li.append(button("📁 " + e.name, "mini", () => pickerLoad(e.path)));
        list.append(li);
      });
      $("#iaPickerList").append(list);
      note($("#iaPickerMsg"), "");
      if (!folders.length) $("#iaPickerMsg").append(el("span", "No folders here.", "muted"));
    } catch (e) {
      if (seq !== ia.pickerSeq) return;
      note($("#iaPickerMsg"), "Couldn't open this folder: " + e.message, "err");
      $("#iaPickerMsg").append(button("Open share root", "mini", () => pickerLoad("")));
    }
    refreshControls();
  }

  function showConflict(request, existing) {
    ia.conflict = request;
    const dest = (request.dir ? request.dir + "/" : "") + request.filename;
    let text = "“" + dest + "” already exists. Nothing was changed. Keep the existing file, use another name, or replace it.";
    if (existing && existing.is_dir) {
      text = "A folder named “" + dest + "” already exists. Choose another folder or use another name.";
    } else if (request.unpack) {
      text += " Replacing it can also replace files created when this download is unpacked.";
    }
    $("#iaConflictText").textContent = text;
    $("#iaConflict").hidden = false;
    $("#iaReplace").hidden = !!(existing && existing.is_dir);
    note($("#iaDownloadMsg"), "");
    refreshControls();
    $("#iaKeep").focus({preventScroll: true});
    $("#iaConflict").scrollIntoView({block: "nearest", behavior: "instant"});
  }

  async function download(replace) {
    if (ia.busy || disabled() || !ia.enabled || !ia.file || !ia.item) return;
    let request;
    if (replace) {
      if (!ia.conflict) return;
      request = Object.assign({}, ia.conflict, {force: true});
    } else {
      try {
        const dir = checkedDir();
        const filename = $("#iaName").value.trim() || defaultName(ia.file.name);
        if (!filename || filename === "." || filename === ".." || filename.includes("/") || filename.includes("\\") ||
            Array.from(filename).some(c => c.codePointAt(0) < 32 || c.codePointAt(0) === 127)) {
          throw new Error("Enter a file name without slashes.");
        }
        request = {
          id: ia.itemID, file: ia.file.name, dir: dir, filename: filename,
          unpack: currentID() !== "apple2-diskware" && currentID() !== "apple2-docs" && $("#iaUnpack").checked, auto_fix: $("#iaFix").checked,
          anonymous: ia.configured === true && $("#iaAnonymous").checked, force: false
        };
      } catch (e) {
        note($("#iaDownloadMsg"), e.message, "err");
        return;
      }
    }
    clearConflict();
    closePicker();
    ia.busy = true;
    $("#iaDownloadActions").hidden = true;
    $("#iaProgressBox").hidden = false;
    note($("#iaDownloadMsg"), "Downloading to " + folderName(request.dir) + "… Keep this page open until it finishes.");
    refreshControls();
    let sent = false;
    try {
      // Check the local folder first so an existing file doesn't cause another download.
      if (!replace) {
        const b = await api("/api/browse?path=" + encodeURIComponent(request.dir));
        request.dir = b.path;
        const existing = (b.entries || []).find(e => e.name === request.filename);
        if (existing) {
          showConflict(request, existing);
          return;
        }
      }
      sent = true;
      const x = await post(baseAPI() + "download", request);
      let msg = "Saved " + x.fetched + " (" + bytes(x.size) + ").";
      if (x.is_folder) {
        msg = "Saved folder " + x.fetched + " (" + Number(x.folder_files || 0) + " files, " + bytes(x.size) + ").";
      } else if (isIA()) {
        msg += x.checksum_verified ? " Checksum matches Internet Archive." : " Internet Archive didn't list a checksum for this file.";
      }
      if (x.unpack_note) msg += " " + x.unpack_note + ".";
      if (x.unpack) msg += " Unpacked" + (x.unpack.output ? " to " + x.unpack.output : "") + ".";
      if (x.fixed) msg += " Fixed metadata for " + x.fixed + (x.fixed === 1 ? " file." : " files.");
      note($("#iaDownloadMsg"), msg, "ok");
      if (currentID() === "apple2-diskware" && x.manuals_url) {
        const saved = x.fetched;
        const link = button("Find matching manuals", "mini", () => {
          curDir = ia.savedDir;
          showTab("browse");
          inspect(saved, { fromList: true });
        });
        $("#iaDownloadMsg").append(" ", link);
      }
      ia.savedDir = request.dir;
      $("#iaDownloadActions").hidden = false;
      loadActivity();
    } catch (e) {
      if (sent && e.status === 409) {
        showConflict(Object.assign({}, request, {force: false}), null);
      } else if (sent && e.status === 422 && e.body && e.body.fetched) {
        note($("#iaDownloadMsg"), "Saved " + e.body.fetched + ", but couldn't unpack it: " + e.message +
          ". The downloaded file is still there.", "err");
        ia.savedDir = request.dir;
        $("#iaDownloadActions").hidden = false;
        loadActivity();
      } else {
        note($("#iaDownloadMsg"), "Download failed: " + e.message, "err");
        if (e.status === 403 && /read-only/i.test(e.message || "")) {
          ia.readOnly = true;
          isReadOnly = true;
          applyReadOnlyUI();
        }
      }
    } finally {
      ia.busy = false;
      $("#iaProgressBox").hidden = true;
      refreshControls();
    }
  }

  $("#iaSearchForm").addEventListener("submit", ev => {
    ev.preventDefault();
    const q = $("#iaQuery").value.trim();
    if (!q) {
      $("#iaQuery").focus();
      return;
    }
    if (new TextEncoder().encode(q).length > 300) {
      $("#iaResultsCard").hidden = false;
      note($("#iaResultsMsg"), "Search text is too long. Use fewer characters.", "err");
      return;
    }
    search({q: q, all: $("#iaScope").value === "all"}, 1);
  });
  $("#iaPrev").onclick = () => { if (ia.results && ia.query) search(ia.query, ia.results.page - 1); };
  $("#iaNext").onclick = () => { if (ia.results && ia.query) search(ia.query, ia.results.page + 1); };
  $("#iaBack").onclick = () => { if (!ia.busy) closeItem(true); };
  $("#iaDerived").onchange = () => {
    if (ia.item) { ia.filePage = 1; openItem(ia.itemID, $("#iaDerived").checked, true); }
  };
  $("#iaFilter").oninput = () => { ia.filePage = 1; renderFiles(); };
  $("#iaFilesPrev").onclick = () => { ia.filePage--; renderFiles(); };
  $("#iaFilesNext").onclick = () => { ia.filePage++; renderFiles(); };
  $("#iaRefresh").onclick = async () => {
    if (ia.busy) return;
    const changed = await loadAccount();
    if (changed && ia.item) await openItem(ia.itemID, $("#iaDerived").checked, true);
    refreshControls();
  };
  $("#iaChooseDir").onclick = () => {
    if (disabled() || ia.busy) return;
    $("#iaPicker").hidden = false;
    let dir = "";
    try { dir = checkedDir(); } catch (_) { dir = ""; }
    pickerLoad(dir);
  };
  $("#iaPickerUp").onclick = () => { if (ia.picker) pickerLoad(ia.picker.parent || ""); };
  $("#iaPickerRoot").onclick = () => pickerLoad("");
  $("#iaPickerClose").onclick = closePicker;
  $("#iaPickerUse").onclick = () => {
    if (!ia.picker) return;
    $("#iaDir").value = ia.picker.path || "";
    ia.dirChosen = true;
    clearConflict();
    closePicker();
  };
  ["#iaDir", "#iaName", "#iaUnpack", "#iaFix", "#iaAnonymous"].forEach(s => {
    $(s).addEventListener("input", () => { if (!ia.busy) clearConflict(); });
    $(s).addEventListener("change", () => { if (!ia.busy) clearConflict(); refreshControls(); });
  });
  $("#iaDir").addEventListener("input", () => { ia.dirChosen = true; });
  $("#iaDownloadForm").addEventListener("submit", ev => { ev.preventDefault(); download(false); });
  $("#iaDownloadCancel").onclick = () => {
    if (ia.busy) return;
    ia.file = null;
    clearConflict();
    closePicker();
    $("#iaDownloadPanel").hidden = true;
  };
  $("#iaKeep").onclick = () => {
    clearConflict();
    note($("#iaDownloadMsg"), "The existing file was kept. Nothing was downloaded.");
  };
  $("#iaRename").onclick = () => {
    clearConflict();
    $("#iaName").focus();
    $("#iaName").select();
  };
  $("#iaReplace").onclick = () => download(true);
  $("#iaOpenSaved").onclick = () => { curDir = ia.savedDir; showTab("browse"); };

  if ($("#iaConnector")) {
    $("#iaConnector").onchange = async () => {
      const sel = $("#iaConnector");
      if (ia.busy) { sel.value = currentID(); return; }
      const next = ia.connectors.find(x => x.id === sel.value && x.enabled);
      if (!next || next.id === currentID()) return;
      closeItem(false);
      ia.searchSeq++;
      ia.results = null; ia.query = null; ia.searching = false;
      ["#iaResults", "#iaSearchLink", "#iaResultsMsg", "#iaDownloadMsg"].forEach(s => {
        if ($(s)) clear($(s));
      });
      $("#iaResultsCard").hidden = true;
      $("#iaDownloadActions").hidden = true;
      ia.active = next;
      await loadArchive();
    };
  }
  if ($("#iaBrowseBtn")) {
    $("#iaBrowseBtn").onclick = () => {
      if (!ia.enabled || ia.busy || !ia.active || !ia.active.caps || !ia.active.caps.browse) return;
      ia.searchSeq++;
      ia.searching = false;
      openItem("", false);
    };
  }

  window.loadArchiveUI = loadArchive;
  window.refreshArchiveUI = refreshControls;
})();

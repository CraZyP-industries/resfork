// Apple II disk images, ProDOS metadata, text previews, and file type catalog UI.
(function () {
  "use strict";
  const $ = (s, r = document) => r.querySelector(s);
  const el = (tag, attrs, ...children) => {
    const n = document.createElement(tag);
    if (attrs) {
      for (const [k, v] of Object.entries(attrs)) {
        if (k === "class") n.className = v;
        else if (k.startsWith("on") && typeof v === "function") n.addEventListener(k.slice(2), v);
        else if (v !== null && v !== undefined) n.setAttribute(k, String(v));
      }
    }
    for (const c of children) {
      if (c === null || c === undefined) continue;
      n.append(typeof c === "string" ? document.createTextNode(c) : c);
    }
    return n;
  };

  async function req(url, opts) {
    const r = await fetch(url, opts);
    const data = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(data.error || ("HTTP " + r.status));
    return data;
  }

  function isApple2DiskName(p) {
    return /\.(po|do|dsk|2mg|2img)$/i.test(p || "");
  }

  // 1. Apple II File Type Catalog search (inside More/Lookup)
  function initCatalogUI() {
    const form = $("#a2LookupForm");
    if (!form) return;
    const out = $("#a2LookupOut");
    const run = async (ev) => {
      if (ev) ev.preventDefault();
      const q = ($("#a2LookupQ")?.value || "").trim();
      const plat = $("#a2LookupPlat")?.value || "";
      out.textContent = "Searching…";
      try {
        const res = await req("/api/apple2/lookup?q=" + encodeURIComponent(q) + "&platform=" + encodeURIComponent(plat));
        out.textContent = "";
        const rows = res.results || [];
        if (!rows.length) {
          out.append(el("p", { class: "muted" }, "No matching Apple II file types."));
          return;
        }
        const tbl = el("table", { class: "tbl" },
          el("thead", null, el("tr", null,
            el("th", null, "Platform"), el("th", null, "Type"), el("th", null, "Code"),
            el("th", null, "Name"), el("th", null, "Description")
          ))
        );
        const tb = el("tbody");
        for (const m of rows.slice(0, 120)) {
          const codeCell = m.aux_type_hex ? (m.file_type_hex + "/" + m.aux_type_hex) : m.file_type_hex;
          tb.append(el("tr", null,
            el("td", { class: "mono" }, m.platform),
            el("td", { class: "mono" }, codeCell),
            el("td", { class: "mono" }, m.code || ""),
            el("td", null, m.name + (m.source === "user" ? " (user)" : "")),
            el("td", { class: "muted" }, m.description || "")
          ));
        }
        tbl.append(tb);
        out.append(tbl);
      } catch (e) {
        out.textContent = "Error: " + e.message;
      }
    };
    form.addEventListener("submit", run);
  }

  // 2. Enhance file inspector for Apple II disks and ProDOS files
  let lastInspectedPath = "";
  async function enhanceInspector(path) {
    const box = $("#inspector");
    if (!box || !path) return;
    if (box.querySelector(".a2-panel[data-path=" + JSON.stringify(path) + "]")) return;

    // Remove previous panel
    box.querySelectorAll(".a2-panel").forEach(n => n.remove());

    if (isApple2DiskName(path)) {
      const panel = el("div", { class: "a2-panel card", "data-path": path, style: "margin-top:12px" },
        el("h3", null, "Apple II Disk Image"),
        el("p", { class: "muted" }, "Inspecting Apple II disk…")
      );
      box.append(panel);
      try {
        const d = await req("/api/apple2/ls?path=" + encodeURIComponent(path));
        panel.textContent = "";
        panel.append(el("h3", null, "Apple II Disk Image: " + (d.volume_name || path)));
        panel.append(el("p", { class: "muted small" },
          "Filesystem: " + d.filesystem + " · Order: " + (d.sector_order || "n/a") +
          " · Container: " + d.container + " · Entries: " + (d.entries ? d.entries.length : 0)
        ));

        const status = el("div", { class: "msg" });
        const napsChk = el("input", { type: "checkbox" });
        const actions = el("div", { class: "row" },
          el("button", {
            type: "button", class: "act", onclick: async () => {
              status.textContent = "Extracting…";
              try {
                const r = await req("/api/apple2/extract", {
                  method: "POST",
                  headers: { "Content-Type": "application/json" },
                  body: JSON.stringify({ path, naps: napsChk.checked })
                });
                status.textContent = "Extracted " + (r.files ? r.files.length : 0) + " file(s) to " + r.dest_dir;
              } catch (e) { status.textContent = "Error: " + e.message; }
            }
          }, "Extract All"),
          el("label", { class: "small" }, napsChk, " NAPS names (#TTAAAA)"),
          el("button", {
            type: "button", class: "sec", onclick: async () => {
              const fmt = d.container === "2mg" ? "po" : "2mg";
              status.textContent = "Converting to ." + fmt + "…";
              try {
                const r = await req("/api/apple2/convert", {
                  method: "POST",
                  headers: { "Content-Type": "application/json" },
                  body: JSON.stringify({ path, format: fmt })
                });
                status.textContent = "Saved " + r.output + " (" + r.to_order + " order)";
              } catch (e) { status.textContent = "Error: " + e.message; }
            }
          }, d.container === "2mg" ? "Convert to .po" : "Convert to .2mg")
        );
        panel.append(actions, status);

        const previewBox = el("pre", { class: "mono small", style: "max-height:220px;overflow:auto;white-space:pre-wrap", hidden: "" });
        panel.append(previewBox);

        if (d.entries && d.entries.length) {
          const ul = el("ul", { class: "list", style: "max-height:240px;overflow:auto" });
          for (const e of d.entries) {
            const li = el("li", null,
              el("span", { class: "mono small" }, (e.is_dir ? "DIR " : ((e.file_type_code || e.file_type_hex) + " "))),
              el("span", null, e.path),
              el("span", { class: "muted small" }, e.is_dir ? "" : (" (" + e.data_size + " B" + (e.resource_size ? ", +" + e.resource_size + " rsrc" : "") + ")"))
            );
            if (!e.is_dir && (e.file_type === 4 || e.dos_file_type === "T")) {
              li.append(" ", el("button", {
                type: "button", class: "mini", onclick: async () => {
                  try {
                    const pr = await req("/api/apple2/preview?path=" + encodeURIComponent(path) + "&entry=" + encodeURIComponent(e.path));
                    previewBox.hidden = false;
                    previewBox.textContent = pr.text || "(empty)";
                  } catch (err) {
                    status.textContent = "Preview error: " + err.message;
                  }
                }
              }, "Preview text"));
            }
            ul.append(li);
          }
          panel.append(ul);
        }
      } catch (_) {
        // Not a ProDOS/DOS 3.3 image (e.g. Classic Mac .dsk HFS image); remove panel quietly.
        panel.remove();
      }
      return;
    }

    // For regular files, check if it has ProDOS metadata and show dates/warnings/text preview.
    try {
      const pv = await req("/api/prodos?path=" + encodeURIComponent(path));
      if (!pv.apple_ii) return;
      const panel = el("div", { class: "a2-panel card", "data-path": path, style: "margin-top:12px" });
      panel.append(el("h3", null, "Apple II ProDOS Info"));
      const desc = (pv.prodos_file_type || "") + (pv.prodos_type_code ? " (" + pv.prodos_type_code + " — " + pv.prodos_type_name + ")" : "") +
        " · Aux " + (pv.prodos_aux_type || "$0000") + " · Access " + (pv.prodos_access || "$00C3");
      panel.append(el("p", { class: "mono small" }, desc));
      if (pv.created || pv.modified) {
        panel.append(el("p", { class: "muted small" },
          (pv.created ? "Created: " + pv.created + "  " : "") + (pv.modified ? "Modified: " + pv.modified : "")
        ));
      }
      if (pv.warnings && pv.warnings.length) {
        for (const w of pv.warnings) {
          panel.append(el("p", { class: "small", style: "color:var(--warn,#b45309)" }, "Warning: " + w));
        }
      }
      const pre = el("pre", { class: "mono small", style: "max-height:220px;overflow:auto;white-space:pre-wrap", hidden: "" });
      const btn = el("button", {
        type: "button", class: "sec", onclick: async () => {
          try {
            const pr = await req("/api/apple2/preview?path=" + encodeURIComponent(path));
            pre.hidden = false;
            pre.textContent = pr.text || "(empty)";
          } catch (err) {
            pre.hidden = false;
            pre.textContent = "Preview error: " + err.message;
          }
        }
      }, "Preview as Apple II text (read-only)");
      panel.append(el("div", { class: "row" }, btn), pre);
      box.append(panel);
    } catch (_) {
      // Ignore non-file or error.
    }
  }

  // Watch clicks on #fileList to detect inspected file path cleanly.
  document.addEventListener("DOMContentLoaded", () => {
    initCatalogUI();
    const list = $("#fileList");
    if (list) {
      list.addEventListener("click", (ev) => {
        const li = ev.target.closest("[data-path]");
        if (!li) return;
        const p = li.getAttribute("data-path");
        if (p && p !== lastInspectedPath) {
          lastInspectedPath = p;
          setTimeout(() => enhanceInspector(p), 250);
        }
      });
    }
  });
})();

// Runs the archive page script with a small fake DOM; no network is used.
const assert = require("assert");
const fs = require("fs");
const vm = require("vm");
const dir = process.argv[2];
const html = fs.readFileSync(dir + "/index.html", "utf8");
const script = fs.readFileSync(dir + "/archive.js", "utf8");

class Node {
  constructor(tag) {
    this.tagName = tag.toUpperCase(); this.nodeType = tag === "#text" ? 3 : 1;
    this.children = []; this.dataset = {}; this.events = {}; this.hidden = false;
    this.disabled = false; this.value = ""; this.checked = false; this.className = ""; this.id = "";
    this._text = "";
    const self = this;
    this.classList = { contains: c => self.className.split(/\s+/).includes(c) };
  }
  get childNodes() { return Array.from({length:this.children.length},(_,i)=>{
    const n=this.children[i];
    n.remove=()=>{this.children=this.children.filter(c=>c!==n);};
    return n;
  }); }
  get textContent() { return this._text + this.children.map(c => c.textContent).join(""); }
  set textContent(v) { this.children = []; this._text = v == null ? "" : String(v); }
  set innerHTML(_) { throw new Error("archive UI must not use innerHTML"); }
  append(...ns) { for (const n of ns) this.children.push(typeof n === "string" ? Object.assign(new Node("#text"), {_text:n}) : n); }
  prepend(...ns) { this.children.unshift(...ns); }
  replaceChildren(...ns) { this._text = ""; this.children = []; this.append(...ns); }
  remove() {}
  focus() {} select() {} scrollIntoView() {}
  addEventListener(k, f) { (this.events[k] ||= []).push(f); }
  querySelectorAll(sel) {
    const out = [];
    const walk = n => { for (const c of n.children) { if (match(c, sel)) out.push(c); walk(c); } };
    walk(this); return out;
  }
}
function match(n, sel) {
  if (n.tagName !== "BUTTON" && sel.includes("button")) return false;
  if (sel.includes("[data-ia-pick]")) return n.dataset.iaPick !== undefined;
  if (sel.includes("[data-ia-open]")) return n.dataset.iaOpen !== undefined;
  return n.tagName === "BUTTON";
}
async function scenario(options = {}) {
  const nodes = new Map();
  for (const m of html.matchAll(/id="([^"]+)"/g)) {
    assert(!nodes.has(m[1]), "duplicate id " + m[1]);
    const n = new Node("div"); n.id = m[1]; nodes.set(m[1], n);
  }
  const $ = s => {
    if (!s.startsWith("#") || !nodes.has(s.slice(1))) return null;
    return nodes.get(s.slice(1));
  };
  $("#iaScope").value = "software";
  const attack = '<img src=x onerror="alert(1)">';
  const calls = [];
  const state = Object.assign({enabled:true, configured:false, readOnly:false, existing:false, conflict:false, fail:false}, options);
  async function api(url, opts) {
    const body = opts && opts.body ? JSON.parse(opts.body) : null;
    calls.push({url, body, headers:opts && opts.headers});
    const u = new URL(url, "http://localhost");
    const fail = (status, message, extra={}) => { const e = new Error(message); e.status=status; e.body=Object.assign({error:message},extra); throw e; };
    if (u.pathname === "/api/archive/connectors") return {connectors:[{id:"internet-archive",enabled:state.enabled}]};
    if (u.pathname === "/api/status") return {read_only:state.readOnly,max_upload_mb:512};
    if (u.pathname === "/api/archive-credentials") return {configured:state.configured};
    if (u.pathname === "/api/browse") {
      const p = u.searchParams.get("path");
      return {path:p,parent:"",at_root:p==="",entries:p==="" ? [{name:"Games",path:"Games",is_dir:true}] :
        (state.existing ? [{name:"Paint 2.dsk",path:"Games/Paint 2.dsk",is_dir:false}] : [])};
    }
    if (u.pathname.endsWith("/search")) {
      if (state.fail) fail(503, "Internet Archive asked clients to slow down");
      const q=u.searchParams.get("q"), page=Number(u.searchParams.get("page"));
      return {page,rows:25,total:q==="none"?0:26,search_url:"javascript:alert(1)",
        results:q==="none"?[]:[{identifier:"mac_Paint_2",title:attack,creator:attack,item_url:"javascript:alert(1)"}]};
    }
    if (u.pathname.endsWith("/item")) return {identifier:"mac_Paint_2",title:attack,creator:attack,
      license_url:"javascript:alert(1)",hidden_files:1,files:[
        {name:"folder/Paint 2.dsk",size:10,format:attack,available:true,status:"available"},
        {name:"private.sit",size:10,available:false,status:"restricted"}]};
    if (u.pathname.endsWith("/download")) {
      if (state.conflict && !body.force) fail(409,"destination file already exists");
      if (state.unpackFail) fail(422,"unpack failed",{fetched:"Games/"+body.filename});
      return {ok:true,fetched:body.dir+"/"+body.filename,size:10,checksum_verified:true};
    }
    throw new Error("unexpected request "+url);
  }
  const document = {
    querySelector:s => $(s),
    querySelectorAll:s => {
      if (s.startsWith("#tab-archive ")) {
        return [...nodes.values(), ...nodes.values().flatMap(n=>all(n))].filter(n=>match(n,s.slice(12)));
      }
      return [];
    },
    createElement:t=>new Node(t),
    createTextNode:t=>{const n=new Node("#text");n._text=String(t);return n;}
  };
  function all(n){return n.children.flatMap(c=>[c,...all(c)]);}
  const ctx={document,window:{},$,api,post:(u,d)=>api(u,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(d)}),
    fmtSize:n=>n+" B",curDir:"",isReadOnly:false,URL,URLSearchParams,TextEncoder,loadActivity(){},showTab(){},applyReadOnlyUI(){}};
  vm.createContext(ctx); vm.runInContext(script,ctx);
  await ctx.window.loadArchiveUI();
  const tick=()=>new Promise(r=>setImmediate(r));
  async function emit(id,event="click") {
    const n=$(id);
    if(event==="click" && n.onclick) await n.onclick({preventDefault(){}});
    for(const f of n.events[event]||[]) await f({preventDefault(){}});
    await tick(); await tick();
  }
  async function search(q){$("#iaQuery").value=q;await emit("#iaSearchForm","submit");}
  const downloads=()=>calls.filter(c=>c.url.endsWith("/download"));
  return {$,calls,state,all,emit,search,downloads,ctx,attack};
}
(async()=>{
  let t=await scenario({enabled:false});
  assert(!t.$("#iaStateMsg").hidden);
  assert(t.$("#iaStateMsg").textContent.includes("archive_internet_archive_enabled: true"));
  assert(t.$("#iaStateMsg").textContent.includes("--archive-internet-archive-enabled"));
  assert(t.$("#iaEnabled").hidden);
  assert(!t.calls.some(c=>c.url.includes("/internet-archive/")));

  t=await scenario();
  assert(t.$("#iaAccount").textContent.startsWith("Signed out"));
  assert(!t.calls.some(c=>c.url.includes("/internet-archive/")));
  await t.search("MacPaint");
  assert(t.$("#iaResults").textContent.includes(t.attack));
  assert.equal(t.$("#iaPrev").disabled,true);
  assert.equal(t.$("#iaNext").disabled,false);
  t.$("#iaQuery").value="edited but not submitted";
  await t.emit("#iaNext");
  let last=new URL(t.calls.at(-1).url,"http://localhost");
  assert.equal(last.searchParams.get("page"),"2");
  assert.equal(last.searchParams.get("q"),"MacPaint");
  assert.equal(t.$("#iaNext").disabled,true);
  await t.all(t.$("#iaResults")).find(n=>n.dataset.iaOpen).events.click[0]();
  assert(t.$("#iaItemTitle").textContent.includes(t.attack));
  const links=[...t.all(t.$("#iaItemDetails")),...t.all(t.$("#iaSearchLink")),...t.all(t.$("#iaResults"))].filter(n=>n.tagName==="A");
  assert(links.length>0);
  for(const l of links) assert(l.href.startsWith("https://archive.org/"));
  let picks=t.all(t.$("#iaFiles")).filter(n=>n.dataset.iaPick);
  assert.equal(picks[1].disabled,true);
  await picks[0].events.click[0]();
  assert.equal(t.$("#iaName").value,"Paint 2.dsk");
  await t.emit("#iaChooseDir");
  await t.all(t.$("#iaPickerList")).find(n=>n.tagName==="BUTTON").events.click[0]();
  await t.emit("#iaPickerUse");
  assert.equal(t.$("#iaDir").value,"Games");

  t.$("#iaDir").value="../outside";
  await t.emit("#iaDownloadForm","submit");
  assert.equal(t.downloads().length,0);
  assert(t.$("#iaDownloadMsg").textContent.includes("inside the share"));
  t.$("#iaDir").value="Games";

  t.state.existing=true;
  await t.emit("#iaDownloadForm","submit");
  assert.equal(t.$("#iaConflict").hidden,false);
  assert.equal(t.downloads().length,0);
  await t.emit("#iaKeep");
  assert.equal(t.downloads().length,0);

  t.state.existing=false; t.state.conflict=true;
  await t.emit("#iaDownloadForm","submit");
  assert.equal(t.downloads().length,1);
  assert.equal(t.downloads()[0].body.force,false);
  assert.equal(t.$("#iaConflict").hidden,false);
  await t.emit("#iaReplace");
  assert.equal(t.downloads().length,2);
  assert.equal(t.downloads()[1].body.force,true);
  assert.equal(t.downloads()[1].body.dir,"Games");
  assert(t.$("#iaDownloadMsg").textContent.includes("Checksum matches"));

  t.state.conflict=false; t.state.unpackFail=true;
  await t.emit("#iaDownloadForm","submit");
  assert.equal(t.downloads().at(-1).body.force,false);
  assert(t.$("#iaDownloadMsg").textContent.includes("couldn't unpack"));

  await t.search("none");
  assert(t.$("#iaResultsMsg").textContent.includes("No results"));
  t.state.fail=true;
  await t.search("error");
  assert(t.$("#iaResultsMsg").textContent.includes("slow down"));

  t=await scenario({configured:true,readOnly:true});
  assert(t.$("#iaAccount").textContent.startsWith("Signed in"));
  assert.equal(t.$("#iaReadOnly").hidden,false);
  await t.search("MacPaint");
  await t.all(t.$("#iaResults")).find(n=>n.dataset.iaOpen).events.click[0]();
  picks=t.all(t.$("#iaFiles")).filter(n=>n.dataset.iaPick);
  assert(picks.every(p=>p.disabled));
  await picks[0].events.click[0]();
  await t.emit("#iaDownloadForm","submit");
  assert.equal(t.downloads().length,0);
  console.log("archive UI tests passed");
})().catch(e=>{console.error(e);process.exit(1);});

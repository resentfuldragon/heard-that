"use strict";
let KEY = "";
const $ = (s, el = document) => el.querySelector(s);
const app = $("#app");
let env = null;      // what doesn't change while the app runs
let st = null;       // the state of things, sent by the engine
let view = "";       // setup | home | settings | broken
let words = "";      // what is being searched for
let ans = null;      // and what was found
let files = [];      // every recording
let filesV = -1;     // the version of that list
let sort = "new";
let shown = 60;      // recordings listed so far
let odd = false;     // also list the ones without sound
let turn = 0;        // counts searches, so a late answer can't replace a newer one
let pane = null;     // the open recording

// ---- helpers ----
function h(tag, attrs, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "class") el.className = v;
    else if (k === "style") el.style.cssText = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const c of kids.flat()) if (c != null && c !== false) el.append(c);
  return el;
}
const NS = "http://www.w3.org/2000/svg";
function icon(name) {
  const s = document.createElementNS(NS, "svg"), u = document.createElementNS(NS, "use");
  s.setAttribute("class", "i"); s.setAttribute("aria-hidden", "true");
  u.setAttribute("href", "#i-" + name); s.append(u);
  return s;
}
async function api(path, body) {
  try {
    const r = await fetch("/api/" + path, {
      method: body ? "POST" : "GET", headers: { "X-Key": KEY }, body: body ? JSON.stringify(body) : undefined });
    if (!r.ok) return { error: "Something went wrong." };
    return await r.json();
  } catch { return { error: "Heard That has stopped. Close this window and start it again." }; }
}
// act sends something and shows what went wrong, if anything.
async function act(path, body) {
  const r = await api(path, body || {});
  if (r.error) toast(r.error);
  return r;
}
const url = (path, q) => `/api/${path}?` + new URLSearchParams({ k: KEY, ...q });
const num = (n) => n.toLocaleString();
const many = (n, one, more) => num(n) + "\u00a0" + (n === 1 ? one : more || one + "s");
function size(n) {
  const b = env.os === "windows" ? 1024 : 1000, u = ["bytes", "KB", "MB", "GB"];
  let i = 0; while (n >= b && i < 3) { n /= b; i++; }
  return n.toLocaleString(undefined, { maximumFractionDigits: i === 3 && n < 10 ? 1 : 0 }) + "\u00a0" + u[i];
}
function clock(s) {
  s = Math.max(0, Math.floor(s));
  const p = (n) => String(n).padStart(2, "0"), m = Math.floor(s / 60);
  return m >= 60 ? `${Math.floor(m / 60)}:${p(m % 60)}:${p(s % 60)}` : `${m}:${p(s % 60)}`;
}
function span(s) {
  if (s < 90) return "a minute";
  if (s < 5400) return many(Math.round(s / 60), "minute");
  const hrs = s / 3600;
  return hrs < 48 ? many(hrs < 10 ? Math.round(hrs * 2) / 2 : Math.round(hrs), "hour") : many(Math.round(hrs / 24), "day");
}
const heardFor = (s) => (s < 5400 ? span(Math.max(s, 60)) : many(Math.round(s / 3600), "hour"));
const day = (ms) => new Date(ms).toLocaleDateString(undefined, { year: "numeric", month: "short", day: "numeric" });
let toastT;
function toast(text, label, does) {
  const el = $("#toast");
  el.replaceChildren(text, label ? h("button", { onclick() { el.classList.remove("on"); does(); } }, label) : "");
  el.classList.add("on"); clearTimeout(toastT); toastT = setTimeout(() => el.classList.remove("on"), label ? 8000 : 4500);
}
// last folder names are enough to recognise a place; the whole path is in the tooltip
function shortPath(p) {
  const s = env.os === "windows" ? "\\" : "/", a = p.split(s).filter(Boolean);
  return a.length > 3 ? "…" + s + a.slice(-2).join(s) : p;
}
const typing = () => /^(INPUT|SELECT|TEXTAREA)$/.test(document.activeElement?.tagName) && document.activeElement.type !== "range";

// ---- the strip: how much is said along the way, and where the matches are ----
function strip(f, marks, seek) {
  const el = h("div", { class: "strip" + (f.talk ? "" : " flat") }, h("i", { class: "base" }));
  const draw = (talk) => {
    el.querySelector("svg")?.remove();
    if (!talk) return;
    const s = document.createElementNS(NS, "svg"), p = document.createElementNS(NS, "path"), n = talk.length;
    s.setAttribute("viewBox", `0 0 ${n * 4} 20`); s.setAttribute("preserveAspectRatio", "none"); s.setAttribute("aria-hidden", "true");
    let d = "";
    for (let i = 0; i < n; i++) { const v = +talk[i]; if (v) d += `M${i * 4 + .5} ${10 - v}h3v${v * 2}h-3z`; }
    p.setAttribute("d", d); s.append(p); el.children[0].after(s);
  };
  draw(f.talk);
  el.draw = draw;
  el.marks = (m) => { el.querySelectorAll(".hit").forEach((x) => x.remove()); for (const x of m || []) el.append(h("i", { class: "hit", style: `left:${x * 100}%` })); };
  el.marks(marks);
  if (f.seconds > 0 && seek) {
    const aim = h("span", { class: "aim" }); el.append(aim);
    const at = (e) => { const r = el.getBoundingClientRect(); return Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)); };
    let held = false;
    el.addEventListener("pointermove", (e) => { const x = at(e); aim.style.left = x * 100 + "%"; aim.textContent = clock(x * f.seconds); if (held) seek(x * f.seconds, true); });
    el.addEventListener("pointerdown", (e) => { if (e.button) return; held = true; el.setPointerCapture(e.pointerId); seek(at(e) * f.seconds); });
    el.addEventListener("pointerup", () => { held = false; });
    el.addEventListener("pointercancel", () => { held = false; });
  }
  return el;
}
const parts = (list) => list.map((p) => (p.m ? h("mark", null, p.t) : p.t));

// ---- frame ----
const main = h("main", { tabindex: "-1" });
const foot = h("footer", { "aria-live": "off" });
const shell = h("div", { class: "shell" }, main, foot);

function route() {
  if (!st || !st.loaded) return;
  const want = env.broken ? "broken" : view === "settings" ? "settings" : (!st.model && !st.fetch) || !st.folders?.length ? "setup" : "home";
  if (want !== view || want === "setup") go(want);
}
function go(to) {
  const was = view;
  view = to;
  ({ setup, home, settings, broken })[to](was !== to);
  foot.hidden = to === "broken" || (to === "setup" && !st.fetch && !st.failed);
}

function broken() {
  app.replaceChildren(h("div", { class: "page" }, h("h1", null, "Some files are missing"),
    h("p", null, env.os === "windows"
      ? "Heard That can't find its engine folder. This happens when it is started from inside the zip file. Right-click the zip, choose Extract All, and start Heard That from the new folder."
      : "Heard That can't find its engine folder. Unpack the whole download and keep the engine folder next to the program.")));
}

// ---- setting up ----
const MODELS = {
  english: ["English", "Quickest. About 2 minutes for an hour of sound on an ordinary PC."],
  european: ["English and 24 other European languages", "About 5 minutes for an hour of sound. Bulgarian, Croatian, Czech, Danish, Dutch, Estonian, Finnish, French, German, Greek, Hungarian, Italian, Latvian, Lithuanian, Maltese, Polish, Portuguese, Romanian, Russian, Slovak, Slovenian, Spanish, Swedish and Ukrainian."],
  any: ["Almost any language", "Slowest. About half an hour for an hour of sound. Knows 99 languages, among them Arabic, Turkish, Urdu, Hindi, Chinese and Japanese, and works out which one is spoken."],
};
const step = { at: "", model: "english", folders: new Map() };

function setup(fresh) {
  const at = !st.model && !st.fetch ? "model" : "folders";
  if (!fresh && step.at === at) return footer();
  step.at = at;
  const brand = h("div", { class: "brand" }, h("img", { src: "icon.svg", alt: "" }), "Heard That");
  const page = h("div", { class: "page" }, brand);
  if (at === "model") {
    page.append(h("h1", null, "What do people speak in your recordings?"),
      h("p", null, "Heard That listens to your videos and recordings once and writes down what is said. Then you can search for any phrase and play it from that second. It all happens on this PC: only the speech model has to be downloaded, once."),
      h("div", { class: "opts", role: "radiogroup" }, env.models.map((m) => h("label", { class: "opt" },
        h("input", { type: "radio", name: "m", value: m.id, checked: m.id === step.model, onchange() { step.model = m.id; label(); } }),
        h("b", null, MODELS[m.id][0]), h("p", null, MODELS[m.id][1]), h("span", { class: "side" }, st.models.includes(m.id) ? "Already here" : size(m.size))))));
    const go = h("button", { class: "btn main", async onclick() { go.disabled = true; await act("model", { id: step.model, do: "use" }); go.disabled = false; } });
    const label = () => { go.textContent = st.models.includes(step.model) ? "Use this one" : "Download and continue"; };
    label();
    page.append(h("div", { class: "go" }, go, h("span", { class: "soft" }, "You can change this later.")));
  } else {
    page.append(h("h1", null, "Where are your recordings?"),
      h("p", null, "Everything inside these folders is included, and new recordings are picked up by themselves. Nothing in them is changed or moved."));
    const opts = h("div", { class: "opts" }), start = h("button", { class: "btn main", async onclick() {
      const add = [...step.folders].filter(([, on]) => on).map(([p]) => p);
      start.disabled = true; await act("folders", { add }); start.disabled = false;
    } }, "Start listening");
    const count = () => { start.disabled = ![...step.folders.values()].some(Boolean); };
    const row = (name, path, on) => {
      const side = h("span", { class: "side" }, "Looking…");
      const box = h("input", { type: "checkbox", checked: on, onchange() { step.folders.set(path, box.checked); count(); } });
      opts.append(h("label", { class: "opt" }, box, h("b", null, name), h("p", { class: "path" }, path), side));
      api("count?" + new URLSearchParams({ dir: path })).then((c) => {
        side.textContent = !c.n ? "Nothing to listen to" : c.more ? "More than " + many(c.n, "file") : many(c.n, "file") + ", " + size(c.size);
        if (name === "Videos" && c.n && !step.touched) { box.checked = true; step.folders.set(path, true); count(); }
      });
      step.folders.set(path, on);
    };
    for (const s of env.spots) row(s.name, s.path, step.folders.get(s.path) || false);
    page.append(opts, picker((p) => {
      step.touched = true;
      if (step.folders.has(p)) return toast("That folder is already listed.");
      row(p.split(/[\\/]/).filter(Boolean).pop() || p, p, true); count();
    }), h("p", { class: "soft", style: "margin-top:18px" }, "Songs are listened to as well, but sung words often come out wrong. Leave your music out unless you want lyrics."),
      h("div", { class: "go" }, start));
    count();
  }
  app.replaceChildren(shell); shell.classList.remove("with"); main.replaceChildren(page); main.scrollTop = 0;
  footer();
}

// picker is a button for the system's folder dialog, or a field where there is none.
function picker(add) {
  if (env.picker) {
    const b = h("button", { class: "btn", style: "margin-top:12px", async onclick() {
      b.disabled = true; const r = await act("pick"); b.disabled = false; if (r.path) add(r.path);
    } }, "Choose another folder…");
    return b;
  }
  const i = h("input", { placeholder: "Type or paste the path of a folder", "aria-label": "Folder" });
  return h("form", { class: "typed", onsubmit(e) { e.preventDefault(); if (i.value.trim()) add(i.value.trim()); i.value = ""; } }, i, h("button", { class: "btn" }, "Add"));
}

// ---- searching ----
const input = h("input", { type: "search", placeholder: "What did somebody say?", "aria-label": "Search for something that was said", spellcheck: "false", autocomplete: "off",
  oninput() { clearTimeout(input.t); input.t = setTimeout(() => { search(true); input.t = setTimeout(() => search(false), 650); }, 110); },
  onkeydown(e) {
    if (e.key === "Enter") { clearTimeout(input.t); search(false).then(() => { const p = ans?.results[0]?.places[0]; if (p) play(ans.results[0].file, p.at); }); }
    if (e.key === "Escape" && input.value) { e.stopPropagation(); input.value = ""; search(false); }
  } });
const wipe = h("button", { class: "ib", "aria-label": "Clear the search", onclick() { input.value = ""; search(false); input.focus(); } }, icon("x"));
const sub = h("div", { class: "sub" });
const list = h("div");
const top_ = h("div", { class: "top" }, h("div", null, h("div", { class: "ask" }, icon("find"), input, wipe,
  h("button", { class: "ib", title: "Settings", "aria-label": "Settings", onclick: () => go("settings") }, icon("gear"))), sub));

function home(fresh) {
  if (fresh) {
    app.replaceChildren(shell); main.replaceChildren(top_, h("div", { class: "wrap" }, list)); main.scrollTop = 0;
    shell.classList.toggle("with", !!pane); if (pane) shell.append(pane.el);
    results(); input.focus();
    if (words) search(false);
  }
  footer();
}

async function search(soon) {
  const mine = ++turn, q = input.value.trim();
  const changed = q !== words;
  words = q;
  wipe.style.visibility = q ? "" : "hidden";
  if (!q) { ans = null; results(); if (changed) { main.scrollTop = 0; if (pane) read(); } return; }
  // A space after the last word means it is finished.
  const a = await api("search?" + new URLSearchParams({ q, ...(soon && !/\s$/.test(input.value) ? { typing: 1 } : {}) }));
  if (mine !== turn) return;
  if (a.error) return toast(a.error);
  if (!changed && ans && JSON.stringify(a) === JSON.stringify(ans)) return; // nothing new, so nothing moves
  ans = a; results();
  if (changed) { main.scrollTop = 0; if (pane && pane.q !== q) read(); }
}

// A drive came or went: what is on the page has to say so, and an open recording
// becomes playable or stops being so.
async function drives() {
  search(false);
  const p = pane;
  if (!p) return;
  const r = await api("text?" + new URLSearchParams({ file: p.f.id, q: words, from: 1e9 }));
  if (pane === p && r.file && !r.file.away !== !p.f.away) open_(r.file, p.media.currentTime || 0, false);
}

// later looks whether matches have come in while listening. They are offered, not
// put in, so that nothing moves while somebody is reading.
async function later() {
  const mine = turn, q = words, a = await api("search?" + new URLSearchParams({ q }));
  if (mine !== turn || q !== words || view !== "home" || !ans || a.error) return;
  if (!ans.count || !a.count) { if (a.count !== ans.count) { ans = a; results(); } return; }
  const n = a.count - ans.count;
  sub.querySelector(".link")?.remove();
  if (n > 0) sub.append(h("button", { class: "link", onclick() { ans = a; results(); main.scrollTop = 0; } }, `${num(n)} more since`));
}

function results() {
  if (view !== "home") return;
  wipe.style.visibility = words ? "" : "hidden";
  if (words) return found();
  listing();
}

function found() {
  if (!ans) return;
  if (!ans.count) {
    const left = st.waiting;
    sub.replaceChildren("");
    list.replaceChildren(h("div", { class: "none" },
      ans.words ? h("h2", null, "Nobody said “", words, "”") : h("h2", null, "Type a word or a phrase"),
      h("p", null, !ans.words ? "Search for something you remember being said, such as “send the invoice”." : left
        ? `Not in what was listened to so far. ${many(left, "recording is", "recordings are")} still to come.`
        : "Try fewer words, or another word you remember. The exact wording isn't needed.")));
    return;
  }
  sub.replaceChildren(h("span", null, ans.close ? "Nobody said exactly that. The closest: " : "", h("b", null, many(ans.count, "time")), " in ", many(ans.files, "recording"),
    ans.files > ans.results.length ? `. Showing the best ${ans.results.length}` : ""));
  list.replaceChildren(...ans.results.map(card));
}

function card(r) {
  const f = r.file;
  const el = head(f, h("span", { class: "count" }, r.count > 1 ? many(r.count, "time") : ""), r.places[0].at);
  el.append(strip(f, r.marks, (t, drag) => { if (!drag) play(f, t); }));
  const said = (p) => h("button", { class: "said", dir: "auto", title: "Play from here", onclick: () => play(f, p.at) },
    h("span", { class: "clock", dir: "ltr" }, clock(p.at)), h("span", { dir: "auto" }, parts(p.parts), r.places.length === 1 && p.after ? h("span", { class: "around" }, " " + p.after) : ""));
  const box = h("div", null, r.places.map(said));
  el.append(box);
  if (r.count > r.places.length) {
    const b = h("button", { class: "more link", async onclick() {
      b.disabled = true;
      const a = await api("search?" + new URLSearchParams({ q: words, file: f.id }));
      if (a.results?.[0]) { box.replaceChildren(...a.results[0].places.map(said)); b.remove(); }
    } }, `Show all ${num(r.count)}`);
    el.append(b);
  }
  return el;
}

function head(f, side, at) {
  const pic = f.video && !f.away;
  const meta = [shortPath(f.folder), day(f.date), f.seconds ? clock(f.seconds) : ""].filter(Boolean).join("  ·  ");
  return h("article", { class: "rec" + (pic ? " pic" : "") }, h("div", { class: "head" },
    pic ? h("img", { class: "thumb", alt: "", loading: "lazy", src: url("frame", { file: f.id, at: Math.floor(at ?? Math.min(f.seconds * .1, 20)) }), onerror(e) { e.target.replaceWith(h("span", { class: "thumb" })); } }) : null,
    h("div", { style: "min-width:0" }, h("button", { class: "name", onclick: () => open_(f, at ?? 0) }, f.name),
      h("div", { class: "meta", title: f.folder }, meta, f.copies ? `  ·  ${many(f.copies, "copy", "copies")} elsewhere` : "", f.away ? "  ·  its drive isn't connected" : "")), side));
}

// ---- all recordings ----
const NOTE = { silent: "No sound in it", broken: "Can't be read", busy: "Couldn't be opened" };
const ORDER = { new: (a, b) => b.date - a.date, name: (a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }), long: (a, b) => b.seconds - a.seconds };
let loadingFiles = false;
async function loadFiles() {
  if (loadingFiles) return;
  loadingFiles = true;
  const v = st.v, r = await api("files");
  loadingFiles = false;
  if (r.files) { files = r.files; filesV = v; if (view === "home" && !words) listing(); }
}

function listing() {
  if (filesV < 0) return;
  const good = files.filter((f) => !NOTE[f.state] && f.state !== "short"), none = files.filter((f) => NOTE[f.state]);
  const all = (odd ? good.concat(none) : good).sort(ORDER[sort]);
  if (!files.length || !all.length && !none.length) {
    sub.replaceChildren("");
    list.replaceChildren(h("div", { class: "none" }, h("h2", null, st.scan ? "Looking through your folders…" : st.away?.length ? "The folder isn't there right now" : "No recordings in your folders yet"),
      h("p", null, st.scan ? "" : st.away?.length ? st.away.join(", ") + " can't be reached. Connect the drive and they will show up." : "Add a folder with videos, voice notes or podcasts, or put some in the ones you chose."),
      st.scan ? null : h("button", { class: "btn", onclick: () => go("settings") }, "Choose folders")));
    return;
  }
  if (!sub.sorts) {
    sub.sorts = h("select", { "aria-label": "Order", onchange() { sort = sub.sorts.value; listing(); } }, h("option", { value: "new" }, "Newest first"), h("option", { value: "name" }, "By name"), h("option", { value: "long" }, "Longest first"));
    sub.says = h("span");
  }
  sub.says.replaceChildren(h("b", null, many(st.all, "recording")), st.heard > 0 ? ` · ${heardFor(st.heard)} heard and searchable` : "");
  if (sub.firstChild !== sub.says) sub.replaceChildren(sub.says, sub.sorts);
  // Only rows that changed are replaced, so nothing moves under the pointer.
  const old = new Map([...list.children].filter((x) => x.sig).map((x) => [x.key, x]));
  const rows = all.slice(0, shown).map((f) => {
    const now = st.now?.id === f.id, sig = JSON.stringify(f) + now;
    const was = old.get(f.id);
    if (was?.sig === sig) return was;
    if (was && was.same === same(f, now)) { was.strip?.draw(f.talk); was.pct && (was.pct.textContent = percent(f)); was.sig = sig; return was; }
    const el = row(f, now); el.key = f.id; el.sig = sig; el.same = same(f, now);
    return el;
  });
  if (all.length > shown) rows.push(more);
  if (none.length && all.length <= shown) rows.push(h("p", { class: "soft", style: "padding:14px 0;border-top:1px solid var(--rule)" },
    `${many(none.length, "file has", "files have")} no sound or can't be read. `, h("button", { class: "link", onclick() { odd = !odd; listing(); } }, odd ? "Hide" : "Show")));
  const same_ = rows.length === list.children.length && rows.every((r, i) => r === list.children[i]);
  if (!same_) list.replaceChildren(...rows);
}
const more = h("div", { style: "height:60px" });
new IntersectionObserver((e) => { if (e[0].isIntersecting) { shown += 60; listing(); } }, { rootMargin: "600px" }).observe(more);
const percent = (f) => `Listening, ${Math.round(f.done * 100)}%`;
const same = (f, now) => [f.name, f.folder, f.state, f.away, f.why, f.old, f.text, now, f.seconds].join("|");

function row(f, now) {
  const listen = (label, path) => h("button", { class: "btn", async onclick(e) { e.target.disabled = true; await act(path, { file: f.id }); e.target.disabled = false; } }, label);
  let side = null, pct = null;
  if (now) side = pct = h("span", { class: "count" }, percent(f));
  else if (f.state === "failed" || f.state === "broken" || f.state === "busy") side = h("span", { class: "act" }, h("span", { class: "count bad", title: f.why }, NOTE[f.state] || "Didn't work"), listen("Try again", "again"));
  else if (NOTE[f.state]) side = h("span", { class: "count" }, NOTE[f.state]);
  else if (f.away) side = h("span", { class: "count" }, "Not connected");
  else if (f.state === "waiting" && !f.old) side = h("span", { class: "act" }, h("span", { class: "count" }, f.done ? `${Math.round(f.done * 100)}% heard` : "Not heard yet"), st.model ? listen("Listen now", "first") : null);
  else if (f.state === "done" && !f.text) side = h("span", { class: "count" }, "Nobody speaks in it");
  const el = head(f, side || h("span"));
  if (!NOTE[f.state]) { const s = strip(f, null, f.away ? null : (t, drag) => { if (!drag) play(f, t); }); el.append(s); el.strip = s; }
  el.pct = pct;
  return el;
}

// ---- the open recording ----
const play = (f, at) => open_(f, Math.max(0, at - 1.2), true);

function open_(f, at, start) {
  if (pane?.f.id === f.id && !pane.f.away === !f.away) { if (pane.q !== words) read(); if (start || at) { pane.seek(at); if (start) pane.go(); } return; }
  shut(true);
  const p = pane = { f, q: null, lines: [], hits: [], at: -1, follow: true, mode: f.plays ? "file" : "sound", el: h("aside", { class: "pane", "aria-label": f.name }) };
  p.media = document.createElement(f.video && f.plays ? "video" : "audio");
  p.media.preload = "metadata"; p.media.playsInline = true;
  const m = p.media, screen = f.video && !f.away ? h("div", { class: "screen" }) : null;
  const still = () => { if (screen && p.mode === "sound") p.img.src = url("frame", { file: f.id, at: Math.floor(m.currentTime || at || 0), big: 1 }); };
  if (screen) { p.img = h("img", { alt: "", onload() { p.img.hidden = false; }, onerror() { p.img.hidden = true; }, hidden: true }); screen.append(p.img); if (m.tagName === "VIDEO") screen.append(m); screen.addEventListener("click", () => p.toggle()); }
  const btn = h("button", { class: "play", "aria-label": "Play", onclick: () => p.toggle() }, icon("play"));
  const time = h("span", { class: "clock" });
  const bar = strip(f, null, (t) => p.seek(t)), dot = h("i", { class: "head", style: "left:0" });
  bar.append(dot); bar.tabIndex = 0; bar.setAttribute("role", "slider"); bar.setAttribute("aria-label", "Position"); bar.setAttribute("aria-valuemin", 0); bar.setAttribute("aria-valuemax", Math.round(f.seconds));
  const note = h("div", { class: "note", hidden: true });
  const steps = h("div", { class: "steps", hidden: true });
  const text = h("div", { class: "read", tabindex: "-1" });
  const back = h("button", { class: "btn main follow", hidden: true, onclick() { p.follow = true; back.hidden = true; p.tick(true); } }, "Back to where it's playing");
  const unfollow = () => { if (p.follow && !m.paused) { p.follow = false; back.hidden = false; } };
  for (const e of ["wheel", "touchmove"]) text.addEventListener(e, unfollow, { passive: true });
  text.addEventListener("pointerdown", (e) => { if (e.target === text) unfollow(); }); // the scroll bar
  Object.assign(p, { bar, text, back, note, steps, still });

  // Setting the position before the file is open does not stick everywhere, so check again once it is.
  let goal = at;
  const src = () => { m.src = url(p.mode === "file" ? "media" : "sound", { file: f.id }); try { m.currentTime = goal; } catch { } };
  p.seek = (t) => {
    t = Math.min(Math.max(0, t), f.seconds ? f.seconds - .2 : t); goal = t;
    if (m.readyState > 0) m.currentTime = t;
    p.follow = true; back.hidden = true; p.tick(true); still();
  };
  p.go = () => { if (f.away) return; m.play().catch((e) => { if (e.name === "NotAllowedError") toast("Press play to start"); }); };
  p.toggle = () => (m.paused ? p.go() : m.pause());
  p.pos = () => (m.readyState > 0 && !p.opening ? m.currentTime : goal);
  p.opening = true;
  m.addEventListener("loadedmetadata", () => { if (Math.abs(m.currentTime - goal) > .5) m.currentTime = goal; p.opening = false; p.tick(true); still(); });
  m.addEventListener("error", () => {
    if (!m.src || pane !== p) return;
    const going = p.wants;
    if (p.mode === "file" && f.seconds > 0) { goal = p.pos(); p.mode = "sound"; p.opening = true; if (m.tagName === "VIDEO") m.hidden = true; src(); if (going) p.go(); return; }
    note.replaceChildren("This can't be played here. ", h("button", { class: "link", onclick: () => act("show", { file: f.id, play: true }) }, "Open it in your player")); note.hidden = false;
  });
  // A film whose picture this window can't show still has its sound.
  m.addEventListener("playing", () => { if (f.video && p.mode === "file" && !m.videoWidth) { note.replaceChildren("The picture can't be shown here. ", h("button", { class: "link", onclick: () => act("show", { file: f.id, play: true }) }, "Open it in your player")); note.hidden = false; } });
  const face = () => { p.wants = !m.paused; btn.replaceChildren(icon(m.paused ? "play" : "pause")); btn.setAttribute("aria-label", m.paused ? "Play" : "Pause"); };
  m.addEventListener("play", face); m.addEventListener("pause", face);
  let lastStill = 0;
  p.tick = (jump) => {
    const t = p.pos();
    time.textContent = clock(t) + " / " + clock(f.seconds || m.duration || 0);
    const len = f.seconds || m.duration;
    if (len) { dot.style.left = Math.min(100, t / len * 100) + "%"; bar.setAttribute("aria-valuenow", Math.round(t)); bar.setAttribute("aria-valuetext", clock(t)); }
    if (p.mode === "sound" && screen && !m.paused && Math.abs(t - lastStill) > 8) { lastStill = t; still(); }
    let lo = 0, hi = p.lines.length - 1, n = -1;
    while (lo <= hi) { const mid = (lo + hi) >> 1; if (p.lines[mid].s <= t + .15) { n = mid; lo = mid + 1; } else hi = mid - 1; }
    if (n !== p.at || jump) {
      text.querySelector(".ln.on")?.classList.remove("on");
      p.at = n; const el = p.rows?.[n];
      if (el) { el.classList.add("on"); if (p.follow) center(text, el, jump); }
    }
  };
  m.addEventListener("timeupdate", () => { if (!p.opening) p.tick(); });
  bar.addEventListener("keydown", (e) => { const d = { ArrowLeft: -5, ArrowRight: 5, PageUp: 60, PageDown: -60 }[e.key]; if (d) { e.preventDefault(); e.stopPropagation(); p.seek(p.pos() + d); } });

  const save = async (kind) => {
    const r = await act("export", { file: f.id, kind });
    if (r.path) toast(`Saved as ${r.name} ${r.beside ? "next to the recording" : "in your Documents folder"}`, "Show", () => act("show", { path: r.path }));
  };
  p.tools = h("div", { class: "tools" });
  p.toolbox = () => {
    const has = p.lines.length > 0;
    p.tools.replaceChildren(...[
      has && h("button", { class: "link", title: "A file that video players show as subtitles", onclick: () => save("srt") }, "Save subtitles"),
      has && h("button", { class: "link", onclick: () => save("txt") }, "Save as text"),
      has && h("button", { class: "link", onclick: () => navigator.clipboard.writeText(p.lines.map((l) => l.t).join("\n")).then(() => toast("Copied"), () => toast("Couldn't copy it")) }, "Copy text"),
      !f.away && h("button", { class: "link", onclick: () => act("show", { file: f.id }) }, "Show in folder"),
      !f.away && h("button", { class: "link", onclick() { m.pause(); act("show", { file: f.id, play: true }); } }, "Open in your player"),
      has && p.f.state === "done" && !f.away && h("button", { class: "link", title: "With the speech model you use now", async onclick() { const r = await act("again", { file: f.id }); if (r.n) toast("It will be listened to again"); } }, "Listen again"),
    ].filter(Boolean));
  };
  p.el.append(h("header", null, h("div", null, h("h3", { class: "name", style: "font-size:18px" }, f.name), h("div", { class: "meta", title: f.folder }, shortPath(f.folder) + "  ·  " + day(f.date))),
    h("button", { class: "ib", "aria-label": "Close", title: "Close (Esc)", onclick: () => shut() }, icon("x"))));
  if (screen) p.el.append(screen);
  if (f.away) { note.append("The drive with this recording isn't connected. You can still read it."); note.hidden = false; }
  p.el.append(note, h("div", { class: "controls" }, bar, h("div", { class: "row" }, btn,
    h("button", { class: "ib", title: "Back 10 seconds", "aria-label": "Back 10 seconds", onclick: () => p.seek(p.pos() - 10) }, icon("back")),
    h("button", { class: "ib", title: "Forward 10 seconds", "aria-label": "Forward 10 seconds", onclick: () => p.seek(p.pos() + 10) }, icon("fwd")), time,
    h("select", { "aria-label": "Speed", title: "Speed", onchange(e) { rate = +e.target.value; m.playbackRate = rate; } }, [.75, 1, 1.25, 1.5, 1.75, 2].map((r) => h("option", { value: r, selected: r === rate }, r + "×"))),
    icon("loud"), h("input", { type: "range", min: 0, max: 1, step: .05, value: loud, "aria-label": "Volume", oninput(e) { loud = +e.target.value; m.volume = loud; } }))), steps, text, p.tools);
  m.volume = loud; m.defaultPlaybackRate = rate; m.playbackRate = rate;
  shell.append(p.el); shell.classList.add("with");
  if (!f.away) { src(); if (start) p.go(); }
  p.tick(true); still(); p.toolbox(); read();
}
let rate = 1, loud = 1;

function center(box, el, jump) {
  const y = el.offsetTop - box.clientHeight * .38, far = Math.abs(box.scrollTop - y) > box.clientHeight;
  box.scrollTo({ top: y, behavior: jump || far ? "auto" : "smooth" });
}

// read loads the transcript and marks what is searched for in it.
async function read() {
  const p = pane, q = p.q = words;
  const r = await api("text?" + new URLSearchParams({ file: p.f.id, q }));
  if (pane !== p || p.q !== q) return;
  if (r.error) return toast(r.error);
  p.f.state = r.file.state; p.lines = r.lines; p.hits = r.hits; p.v = st.v; p.partly = r.file.state === "waiting";
  p.rows = r.lines.map(ln);
  const empty = r.lines.length ? null : h("p", { class: "soft", style: "padding:20px 10px" }, r.file.state === "done" ? "Nobody speaks in this recording." : p.f.why || "It hasn't been listened to yet. The text will appear here.");
  p.text.replaceChildren(...(empty ? [empty] : p.rows), p.back);
  p.bar.draw(r.file.talk); p.bar.classList.toggle("flat", false);
  marksIn(p); p.toolbox(); p.tick(true);
}
function ln(l, i, all) {
  const gap = i === 0 || l.s - all[i - 1].e > 2;
  return h("button", { class: "ln" + (gap && i ? " para" : ""), onclick() { if (String(getSelection())) return; pane.seek(l.s); pane.go(); } },
    h("span", { class: "clock" }, clock(l.s)), h("span", { dir: "auto" }, l.p ? parts(l.p) : l.t));
}
function marksIn(p) {
  const len = p.f.seconds || p.lines.at(-1)?.e || 1;
  p.bar.marks(p.hits.map((x) => Math.min(1, x.at / len)));
  p.steps.hidden = !p.hits.length;
  if (!p.hits.length) return;
  const says = h("span");
  const near = () => { const t = p.pos() + 1.3; let n = 0; p.hits.forEach((x, i) => { if (x.at <= t) n = i; }); return n; };
  const label = (n) => { says.replaceChildren(`Match ${n + 1} of ${num(p.hits.length)} for “${p.q}”`); };
  const jump = (d) => { const n = (p.cur + d + p.hits.length) % p.hits.length; p.cur = n; label(n); p.seek(Math.max(0, p.hits[n].at - 1.2)); p.go(); };
  p.cur = near(); label(p.cur);
  p.jump = p.hits.length > 1 ? jump : null;
  p.steps.replaceChildren(says, ...(p.hits.length > 1 ? [h("button", { class: "ib", title: "Previous match", "aria-label": "Previous match", onclick: () => jump(-1) }, icon("prev")), h("button", { class: "ib", title: "Next match", "aria-label": "Next match", onclick: () => jump(1) }, icon("next"))] : []));
}
// grow adds what was heard since, while the open recording is being listened to.
async function grow() {
  const p = pane;
  if (p.busy) return;
  p.busy = true;
  const r = await api("text?" + new URLSearchParams({ file: p.f.id, q: p.q, from: p.lines.length }));
  p.busy = false;
  if (pane !== p || r.error || !p.rows) return;
  p.v = st.v;
  if (r.file.state !== "waiting" || !p.partly) { if (r.file.state !== p.f.state) read(); return; }
  if (!r.lines.length) return;
  if (!p.lines.length) return read();
  const from = p.lines.length;
  p.lines.push(...r.lines); p.hits.push(...r.hits);
  const add = r.lines.map((l, i) => ln(l, from + i, p.lines)); p.rows.push(...add); p.back.before(...add);
  p.bar.draw(r.file.talk); marksIn(p);
}
function shut(quiet) {
  if (!pane) return;
  const m = pane.media; m.pause(); m.removeAttribute("src"); m.load(); // lets go of the file
  pane.el.remove(); pane = null; if (!quiet) shell.classList.remove("with");
}

// ---- the line at the bottom ----
function footer() {
  const s = st, btn = (label, does, cls = "") => h("button", { class: "btn " + cls, async onclick(e) { e.currentTarget.disabled = true; await does(); footer.sig = ""; footer(); } }, label);
  let says, more_ = "", part = -1, b = [];
  if (s.fetch) {
    const f = s.fetch;
    says = f.unpack ? "Unpacking the speech model" : f.lost ? "No internet, trying again" : "Downloading the speech model"; part = f.have / f.size;
    more_ = f.unpack ? "Almost there" : `${size(f.have)} of ${size(f.size)}`;
    b = [["Stop", () => act("model", { id: f.id, do: "stop" })]];
  } else if (s.failed) {
    says = "The speech model couldn't be downloaded"; more_ = s.failed; b = [["Try again", () => act("model", { id: lastFetch || step.model, do: "use" }), "main"]];
  } else if (!s.model) {
    says = "No speech model yet"; more_ = "Nothing can be listened to without one"; b = [["Choose one", () => go("settings"), "main"]];
  } else if (s.trouble) {
    says = "The speech engine didn't start"; more_ = s.trouble; b = [["Try again", () => act("pause", { on: false }), "main"]];
  } else if (s.waiting && s.paused) {
    says = "Paused"; more_ = many(s.waiting, "recording") + " to go"; part = s.heard / (s.heard + s.left || 1); b = [["Carry on", () => act("pause", { on: false }), "main"]];
  } else if (s.now) {
    says = (s.now.loading ? "Getting ready for " : "Listening to ") + s.now.name;
    more_ = many(s.waiting, "recording") + " to go" + (s.eta ? `, about ${span(s.eta)}. You can close the app and it carries on next time.` : "");
    part = s.heard / (s.heard + s.left || 1); b = [["Pause", () => act("pause", { on: true })]];
  } else if (s.scan) {
    says = "Looking through your folders"; more_ = s.scan.of ? `${num(s.scan.n)} of ${num(s.scan.of)} new files` : ""; if (s.scan.of) part = s.scan.n / s.scan.of;
  } else {
    says = s.all ? "Everything has been heard" : "Nothing to listen to"; more_ = [s.all && `${many(s.all, "recording")}, ${heardFor(s.heard)}`, s.failedFiles && `${many(s.failedFiles, "recording")} didn't work`, s.away?.length && `${s.away.map(shortPath).join(", ")} isn't connected`].filter(Boolean).join(" · ");
    b = [["Look for new ones", () => act("look")]];
  }
  if (s.fetch) lastFetch = s.fetch.id;
  // The buttons stay in place while the numbers change, or a click could miss.
  const sig = b.map((x) => x[0]).join() + (part >= 0);
  if (footer.sig !== sig) {
    footer.sig = sig; footer.a = h("div"); footer.b = h("span", { class: "soft" }); footer.i = h("i");
    foot.replaceChildren(h("div", { class: "what" }, footer.a, part >= 0 ? h("div", { class: "bar" }, footer.i) : null), ...b.map((x) => btn(...x)));
  }
  footer.a.replaceChildren(h("b", null, says), "  ", footer.b); footer.a.title = says + (more_ ? ". " + more_ : ""); footer.b.textContent = more_; footer.i.style.width = Math.max(0, part) * 100 + "%";
}
let lastFetch = "";

// ---- settings ----
const LANGS = { ar: "Arabic", az: "Azerbaijani", bn: "Bengali", bs: "Bosnian", bg: "Bulgarian", ca: "Catalan", zh: "Chinese", hr: "Croatian", cs: "Czech", da: "Danish", nl: "Dutch", en: "English", et: "Estonian", fi: "Finnish", fr: "French", de: "German", el: "Greek", gu: "Gujarati", he: "Hebrew", hi: "Hindi", hu: "Hungarian", id: "Indonesian", it: "Italian", ja: "Japanese", kk: "Kazakh", ko: "Korean", lv: "Latvian", lt: "Lithuanian", mk: "Macedonian", ms: "Malay", no: "Norwegian", fa: "Persian", pl: "Polish", pt: "Portuguese", pa: "Punjabi", ro: "Romanian", ru: "Russian", sr: "Serbian", sk: "Slovak", sl: "Slovenian", so: "Somali", es: "Spanish", sw: "Swahili", sv: "Swedish", tl: "Tagalog", ta: "Tamil", th: "Thai", tr: "Turkish", uk: "Ukrainian", ur: "Urdu", uz: "Uzbek", vi: "Vietnamese" };
let settingsSig = "";
function settings(fresh) {
  footer();
  const sig = JSON.stringify([st.folders, st.model, st.models, st.fetch?.id, st.language, st.look, st.old, st.away]);
  if (!fresh && sig === settingsSig) return;
  settingsSig = sig;
  const y = fresh ? 0 : main.scrollTop;
  if (fresh) shut();
  const model = (m) => {
    const here = st.models.includes(m.id), used = st.model === m.id, coming = st.fetch?.id === m.id;
    return h("div", { class: "opt" }, h("span", null, used ? icon("ok") : ""), h("b", null, MODELS[m.id][0]), h("p", null, MODELS[m.id][1]),
      h("span", { class: "side" }, used ? "In use" : coming ? "On its way" : h("button", { class: "btn", async onclick(e) { e.target.disabled = true; await act("model", { id: m.id, do: "use" }); e.target.disabled = false; } }, here ? "Use" : "Download, " + size(m.size)),
        here && !used && !coming ? h("div", { style: "margin-top:8px" }, h("button", { class: "link", onclick: () => act("model", { id: m.id, do: "delete" }) }, "Delete, frees " + size(m.disk))) : null));
  };
  const look = (v, label) => h("button", { "aria-pressed": String((st.look || "") === v), onclick: () => act("appearance", { look: v }) }, label);
  app.replaceChildren(shell); shell.classList.remove("with");
  main.replaceChildren(h("div", { class: "page" },
    h("div", { class: "go", style: "margin:0 0 26px" }, h("button", { class: "btn", onclick() { view = ""; route(); } }, "Back to your recordings")),
    h("h1", null, "Settings"),
    h("section", null, h("h2", null, "Folders"), h("p", null, "Recordings in these folders, and in the folders inside them, are listened to. Taking one off the list deletes nothing."),
      h("div", { class: "opts" }, (st.folders || []).map((f) => h("div", { class: "opt wide" }, h("b", { class: "path" }, f.split(/[\\/]/).filter(Boolean).pop() || f), h("p", { class: "path" }, f, st.away?.includes(f) ? ". Can't be reached right now." : ""),
        h("span", { class: "side" }, h("button", { class: "link", onclick: () => act("folders", { remove: f }) }, "Take off the list"))))),
      picker((p) => act("folders", { add: [p] }))),
    h("section", null, h("h2", null, "Speech model"), h("p", null, "Bigger ones know more languages but take longer. What was heard with one stays searchable when you switch."),
      h("div", { class: "opts" }, env.models.map(model)),
      st.model === "any" ? h("div", { class: "go", style: "margin-top:14px" }, h("label", { for: "lang" }, "Language spoken"), h("select", { id: "lang", class: "field", onchange(e) { act("language", { code: e.target.value }); } },
        h("option", { value: "" }, "Find out by itself"), Object.entries(LANGS).map(([k, v]) => h("option", { value: k, selected: st.language === k }, v)))) : null,
      st.old ? h("div", { class: "go", style: "margin-top:14px" }, h("span", null, `${many(st.old, "recording was", "recordings were")} heard with another model.`), h("button", { class: "btn", onclick: () => act("again", { old: true }) }, "Listen again with this one")) : null),
    h("section", null, h("h2", null, "Appearance"), h("div", { class: "seg", style: "margin-top:8px" }, look("", "Like this PC"), look("light", "Light"), look("dark", "Dark"))),
    h("section", null, h("h2", null, "Privacy"), h("p", null, "Your recordings and what is said in them stay on this PC. The internet is only used to download a speech model when you ask for one. What was heard is kept in ", h("span", { class: "path" }, env.data), "."),
      h("p", null, "Heard That " + env.version))));
  main.scrollTop = y;
}

// ---- keys ----
addEventListener("keydown", (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f" || e.key === "/" && !typing()) {
    if (view !== "home") return;
    e.preventDefault(); if (getComputedStyle(main).visibility === "hidden") shut(); input.focus(); input.select(); return;
  }
  if (e.ctrlKey || e.metaKey || e.altKey || typing()) return;
  if (e.key === "Escape") { if (view === "settings") { view = ""; route(); } else if (pane) shut(); return; }
  if (!pane || view !== "home") return;
  const on = document.activeElement?.tagName === "BUTTON" && document.activeElement.matches(":focus-visible");
  if (e.key === " " && !on) { e.preventDefault(); pane.toggle(); }
  else if (e.key === "ArrowLeft") { e.preventDefault(); pane.seek(pane.pos() - 5); }
  else if (e.key === "ArrowRight") { e.preventDefault(); pane.seek(pane.pos() + 5); }
  else if (e.key === "n" || e.key === "p") pane.jump?.(e.key === "n" ? 1 : -1);
});
addEventListener("focus", () => { if (st?.loaded && Date.now() - lookedAt > 60000) { lookedAt = Date.now(); api("look", {}); } });
let lookedAt = Date.now();

// ---- start ----
const dark = matchMedia("(prefers-color-scheme: dark)");
const dress = () => { document.documentElement.dataset.look = st?.look || (dark.matches ? "dark" : "light"); };
dark.addEventListener("change", dress);

let searchedV = 0, searchedAt = 0, awayWas = null;
function news(s) {
  st = s;
  dress(); route();
  if (view === "settings") return settings(false);
  if (view !== "home") return;
  footer();
  if (s.v !== filesV) { if (!words) { if (!loadFiles.t) loadFiles.t = setTimeout(() => { loadFiles.t = 0; loadFiles(); }, filesV < 0 ? 0 : 900); } }
  else if (!words) listing();
  if (pane && pane.v !== s.v && s.now?.id === pane.f.id || pane?.partly && pane.v !== s.v && s.now?.id !== pane.f.id) grow();
  const away = JSON.stringify(s.away || []);
  if (awayWas !== away) { const first = awayWas === null; awayWas = away; if (!first && view === "home") drives(); }
  if (words && ans && s.v !== searchedV && Date.now() - searchedAt > 3000) { searchedV = s.v; searchedAt = Date.now(); later(); }
}

async function begin() {
  dress();
  const t = new URLSearchParams(location.search).get("t");
  KEY = sessionStorage.getItem("key") || "";
  if (t) {
    const r = await fetch("/api/open", { method: "POST", headers: { "X-Ticket": t } });
    if (r.ok) { KEY = (await r.json()).key; sessionStorage.setItem("key", KEY); }
    history.replaceState(null, "", "/");
  }
  env = await api("start");
  if (env.error) { app.replaceChildren(h("div", { class: "page" }, h("h1", null, "This page is no longer connected"), h("p", null, "Start Heard That again from your apps."))); return; }
  const live = new EventSource("/api/live?k=" + encodeURIComponent(KEY));
  live.onmessage = (e) => news(JSON.parse(e.data));
  live.onerror = () => { if (live.readyState === 2) toast("Heard That has stopped. Close this window and start it again."); };
}
begin();

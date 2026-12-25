type Values = Record<string, string>;
type Issue = { id: number; label: string; values: Values };
type Entry = { id: number; title: string; values: Values; issues: Issue[]; chosen: number };
type Found = { id: number; title: string; country: string; years: string; obverse: string; reverse: string };

const $ = <T extends HTMLElement>(q: string, from: ParentNode = document) => from.querySelector<T>(q);
const $$ = <T extends HTMLElement>(q: string, from: ParentNode = document) => [...from.querySelectorAll<T>(q)];
const home = document.body.dataset.home ?? "";
const wait = <A extends unknown[]>(f: (...a: A) => void, ms: number) => {
  let t = 0;
  return (...a: A) => { clearTimeout(t); t = window.setTimeout(() => f(...a), ms); };
};
const make = <K extends keyof HTMLElementTagNameMap>(tag: K, props: Partial<HTMLElementTagNameMap[K]> = {}, ...kids: (Node | string)[]) => {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...kids);
  return e;
};
async function ask<T>(url: string, init: RequestInit = {}): Promise<T> {
  const r = await fetch(url, { ...init, headers: { Accept: "application/json" } });
  if (r.redirected) { location.href = r.url; throw new Error("Sign in again"); }
  const body = await r.json();
  if (!r.ok) throw new Error(body.error ?? "Something went wrong");
  return body;
}

document.documentElement.classList.add("js");
for (const e of $$("[data-look],[data-add-trade],[data-add-piece],.zoom")) e.hidden = false;
if (matchMedia("(max-width:60em)").matches) $("details.filters")?.removeAttribute("open");

document.addEventListener("change", e => {
  const t = e.target as HTMLElement;
  if (!t.matches("[data-go]")) return;
  const i = t as HTMLInputElement;
  sessionStorage.setItem("focus", JSON.stringify([i.name, i.type === "checkbox" ? i.value : null]));
  i.form?.requestSubmit();
});
// The page that comes back starts where the person was.
const back = JSON.parse(sessionStorage.getItem("focus") ?? "null") as [string, string | null] | null;
sessionStorage.removeItem("focus");
if (back) $$<HTMLInputElement>(`[data-go][name="${CSS.escape(back[0])}"]`).find(i => back[1] === null || i.value === back[1])?.focus();
// Blank fields would only make the address longer.
$<HTMLFormElement>("#browse")?.addEventListener("submit", e => {
  for (const i of $$<HTMLInputElement>("input,select", e.target as HTMLElement)) if (!i.value && i.type !== "checkbox") i.disabled = true;
});
addEventListener("pageshow", () => { for (const i of $$<HTMLInputElement>("#browse :disabled")) i.disabled = false; });
$("[data-back]")?.addEventListener("click", e => { if (history.length > 1) { e.preventDefault(); history.back(); } });
$("[data-print]")?.addEventListener("click", () => print());
for (const i of $$("[data-optional]")) i.addEventListener("error", () => i.closest("figure")!.remove());

let changed = false;
for (const f of $$<HTMLFormElement>("form[data-warn]")) f.addEventListener("input", () => { changed = true; });
document.addEventListener("submit", e => {
  const f = e.target as HTMLFormElement;
  if (f.dataset.sure && !confirm(f.dataset.sure)) { e.preventDefault(); return; }
  if (f.method === "dialog") return;
  changed = false;
  if (f.dataset.busy) {
    const b = $<HTMLButtonElement>("button", f)!;
    const said = make("p", { className: "status" }, f.dataset.busy);
    said.setAttribute("role", "status");
    b.after(said);
    setTimeout(() => { b.disabled = true; });
  }
});
addEventListener("beforeunload", e => { if (changed) e.preventDefault(); });

// Shortcuts
const keys = new Map<string, string>();
for (const [k, v] of Object.entries(document.body.dataset)) if (k.startsWith("key") && v) keys.set(v, k.slice(3).toLowerCase());
const short = (name: string) => $<HTMLElement>(`[data-short=${name}]`);
document.addEventListener("keydown", e => {
  const t = e.target as HTMLElement;
  if (e.ctrlKey || e.metaKey || e.altKey || t.matches("input:not([type=checkbox]):not([type=radio]),select,textarea") || $("dialog[open]")) return;
  const name = keys.get(e.key);
  if (!name) return;
  e.preventDefault();
  if (name === "help") {
    const words: Record<string, string> = { search: "Search", collection: "Collection", add: "Add a coin", set: "New set", camera: "Camera", edit: "Edit", next: "Next coin", previous: "Previous coin", view: "Tray or table", help: "This list" };
    const d = $<HTMLDialogElement>("#keys")!;
    $("dl", d)!.replaceChildren(...[...keys].map(([k, n]) => make("div", {}, make("dt", {}, make("kbd", {}, k)), make("dd", {}, words[n] ?? n))));
    d.showModal();
    return;
  }
  const on = short(name);
  if (on) { if (on.matches("input")) on.focus(); else on.click(); return; }
  const to = { collection: "", add: "/coins/new", set: "/sets/new", camera: "/identify", search: "" }[name];
  if (to !== undefined) location.href = home + to;
});

// Suggestions from what has been typed before
const known = wait(async (i: HTMLInputElement) => {
  let list = i.list;
  if (!list) {
    list = make("datalist", { id: `known-${i.id || i.name}` });
    i.after(list);
    i.setAttribute("list", list.id);
  }
  try {
    const words = await ask<string[]>(`${home}/known?field=${i.dataset.known}&q=${encodeURIComponent(i.value)}`);
    list.replaceChildren(...words.map(w => make("option", { value: w })));
  } catch { /* Typing goes on without suggestions. */ }
}, 180);
document.addEventListener("input", e => { const i = e.target as HTMLInputElement; if (i.dataset?.known) known(i); });
document.addEventListener("focusin", e => { const i = e.target as HTMLInputElement; if (i.dataset?.known && !i.list) known(i); });

// Forms that grow
$("[data-add-trade]")?.addEventListener("click", () => {
  const all = $$(".trade");
  const copy = all.at(-1)!.cloneNode(true) as HTMLElement;
  for (const i of $$<HTMLInputElement>("input", copy)) if (i.name !== "trade_currency") i.value = "";
  $("[data-trades]")!.append(copy);
  $("select", copy)!.focus();
});
$("[data-add-piece]")?.addEventListener("click", () => {
  const list = $("[data-pieces]")!;
  const n = Math.max(-1, ...$$<HTMLInputElement>("[name=piece]", list).map(i => +i.value)) + 1;
  const li = ($<HTMLTemplateElement>("template")!.content.cloneNode(true) as DocumentFragment).firstElementChild as HTMLElement;
  for (const e of $$("*", li)) for (const a of ["id", "name", "for", "aria-describedby"]) {
    const v = e.getAttribute(a);
    if (v) e.setAttribute(a, v.replace(/p0\./, `p${n}.`));
  }
  $<HTMLInputElement>("[name=piece]", li)!.value = String(n);
  const look = $("[data-look]", li);
  if (look) look.hidden = false;
  list.append(li);
  $("input:not([type=hidden])", li)!.focus();
});

// Looking a coin up
const look = $<HTMLDialogElement>("#look");
if (look) {
  const said = $(".status", look)!, list = $("ul", look)!, issues = $(".issues", look)!, pick = $<HTMLSelectElement>("select", issues)!;
  const find = $<HTMLFormElement>("form", look)!;
  let into: { scope: HTMLElement; prefix: string }, entry: Entry;
  const box = (key: string) => into.scope.querySelector<HTMLInputElement>(`[name="${CSS.escape(into.prefix + key)}"]`);
  const setBox = (key: string) => document.querySelector<HTMLInputElement>(`#set-form [name="${key}"]`);
  const text = (key: string) => box(key)?.value || (into.prefix ? setBox(key)?.value : "") || "";
  const fill = (v: Values) => {
    const taken: string[] = [];
    for (const [k, x] of Object.entries(v)) {
      let b = box(k);
      const group = into.prefix ? setBox(k) : null;
      if (into.prefix && group) {
        // What the set says already is not repeated, and an empty shared box takes the first piece's.
        if (!group.value && k !== "title") group.value = x;
        if (group.value === x) continue;
      }
      if (into.prefix && k === "title" && b?.value) continue;
      if (!b) { b = make("input", { type: "hidden", name: into.prefix + k }); into.scope.append(b); }
      if (b.value !== x) { b.value = x; if (b.labels?.[0]) taken.push(b.labels[0].textContent!); }
      b.closest("details")?.setAttribute("open", "");
    }
    changed = true;
    look.close();
    $("#said")!.replaceChildren(make("p", { className: "flash" }, `Filled in ${Object.keys(v).length} details from ${entry.title}. Check them before you save.`));
  };
  const choose = async (id: number) => {
    said.textContent = "Reading the entry";
    try {
      entry = await ask<Entry>(`${home}/look-up?id=${id}&year=${encodeURIComponent(text("year"))}&mint_mark=${encodeURIComponent(text("mint_mark"))}`);
    } catch (e) { said.textContent = (e as Error).message; return; }
    if (entry.chosen >= 0 || !entry.issues.length) { fill(entry.issues[entry.chosen]?.values ?? entry.values); return; }
    said.textContent = `Which issue of ${entry.title}?`;
    list.replaceChildren();
    pick.replaceChildren(make("option", { value: "-1" }, "I do not know"), ...entry.issues.map((x, i) => make("option", { value: String(i) }, x.label)));
    issues.hidden = false;
    pick.focus();
  };
  $("button", issues)!.addEventListener("click", () => fill(entry.issues[+pick.value]?.values ?? entry.values));
  find.addEventListener("submit", async e => {
    e.preventDefault();
    e.stopPropagation();
    issues.hidden = true;
    list.replaceChildren();
    said.textContent = "Searching";
    const d = new FormData(find);
    try {
      const r = await ask<{ results: Found[]; total: number }>(`${home}/look-up?q=${encodeURIComponent(String(d.get("q")))}&year=${encodeURIComponent(String(d.get("year")))}`);
      said.textContent = r.results.length ? `${r.total} ${r.total === 1 ? "match" : "matches"}` : "Nothing matches";
      list.replaceChildren(...r.results.map(x => {
        const pics = make("span", { className: "row" });
        for (const p of [x.obverse, x.reverse]) if (p) pics.append(make("img", { className: "coin mm-26", src: `/picture?of=${encodeURIComponent(p)}`, alt: "", loading: "lazy" }));
        const b = make("button", { type: "button", className: "cand" }, pics, make("span", { className: "text" }, make("strong", {}, x.title), make("span", {}, `${x.country}, ${x.years}`), make("span", {}, `N# ${x.id}`)));
        b.addEventListener("click", () => choose(x.id));
        return make("li", {}, b);
      }));
    } catch (e) { said.textContent = (e as Error).message; }
  });
  document.addEventListener("click", e => {
    const b = (e.target as HTMLElement).closest<HTMLElement>("[data-look]");
    if (!b) return;
    const li = b.closest<HTMLElement>("[data-piece]");
    into = li ? { scope: li, prefix: `p${$<HTMLInputElement>("[name=piece]", li)!.value}.` } : { scope: $("#coin-form")!, prefix: "" };
    const words = [text("country"), text("ruler"), li || !text("value") ? text("title") : `${text("value")} ${text("unit")}`].filter(Boolean).join(" ") || text("title");
    find.q.value = words;
    find.year.value = text("year");
    list.replaceChildren();
    said.textContent = "";
    issues.hidden = true;
    look.showModal();
    find.q.focus();
  });
  $("[data-close]", look)!.addEventListener("click", () => look.close());
}

// Choosing another issue on the form for a new coin
$<HTMLSelectElement>("[data-issues] select")?.addEventListener("change", e => { changed = false; (e.target as HTMLSelectElement).form!.requestSubmit(); });

// Settings: show a change to the look at once, and let lists be put in order
const settings = $<HTMLFormElement>("#settings-form");
if (settings) {
  const preview = wait(() => {
    const d = new URLSearchParams();
    const boxes = new Map<string, string[]>();
    for (const [k, v] of new FormData(settings)) if (typeof v === "string" && !["setting", "advanced.css"].includes(k)) boxes.set(k, [...(boxes.get(k) ?? []), v]);
    for (const k of new FormData(settings).getAll("setting") as string[]) d.set(k, (boxes.get(k) ?? ["false"]).join(","));
    for (const k of boxes.keys()) if (k.startsWith("auto.")) d.set(k, "1");
    $<HTMLLinkElement>("#theme")!.href = `/theme.css?preview=1&${d}`;
  }, 150);
  settings.addEventListener("input", e => {
    const t = e.target as HTMLInputElement;
    if (t.type === "color") $<HTMLInputElement>(`[name="auto.${t.name}"]`, settings)!.checked = false;
    preview();
  });
}
for (const f of $$("[data-order]")) {
  const draw = () => {
    const rows = $$("label", f).filter(l => l.parentElement === f);
    rows.forEach((l, i) => {
      $$("button", l).forEach(b => b.remove());
      for (const [way, sign, to] of [["earlier", "↑", i - 1], ["later", "↓", i + 1]] as const) {
        if (!rows[to]) continue;
        const b = make("button", { type: "button" }, sign);
        b.setAttribute("aria-label", `Move ${$("span", l)!.textContent} ${way}`);
        b.addEventListener("click", e => {
          e.preventDefault();
          if (to < i) rows[to].before(l); else rows[to].after(l);
          draw();
          ($$("button", l).find(x => x.textContent === sign) ?? $("button", l))?.focus();
          changed = true;
        });
        l.append(b);
      }
    });
  };
  draw();
}

// Large photographs
const large = $("[data-zoom]");
if (large) {
  const img = $<HTMLImageElement>("img", large)!;
  let scale = 0;
  const zoom = (by: number) => {
    const fit = img.clientWidth;
    scale = by === 0 ? 0 : Math.min(img.naturalWidth * 3, Math.max(large.clientWidth / 2, (scale || fit) * by));
    large.classList.toggle("zoomed", scale > 0);
    img.width = scale || img.naturalWidth;
  };
  large.addEventListener("keydown", e => {
    if (e.key === "+" || e.key === "=") zoom(1.25);
    else if (e.key === "-") zoom(0.8);
    else if (e.key === "0") zoom(0);
    else return;
    e.preventDefault();
  });
  img.addEventListener("click", () => zoom(scale ? 0 : 2.5));
  for (const b of $$("[data-zoom-by]")) b.addEventListener("click", () => zoom(+b.dataset.zoomBy!));
}

// An import that is still running
const job = $("[data-job]");
if (job) {
  const bar = $<HTMLProgressElement>("progress", job)!, said = $("p", job)!;
  let quarter = 0;
  const poll = async () => {
    const s = await ask<{ state: string; done: number; total: number }>(location.href).catch(() => null);
    if (s && s.state !== "running") { location.reload(); return; }
    if (s) {
      bar.max = s.total; bar.value = s.done;
      const q = Math.floor(4 * s.done / Math.max(1, s.total));
      if (q > quarter) { quarter = q; said.textContent = `${s.done} of ${s.total} coins`; }
    }
    setTimeout(poll, 700);
  };
  poll();
}

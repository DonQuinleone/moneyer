import { type Circle, findCircle, grey, judge } from "./find";

const id = <T extends HTMLElement>(x: string) => document.getElementById(x) as T;

function speaker(on: () => boolean, speed: number, live: HTMLElement) {
  let last = "", at = 0;
  const show = (text: string) => { live.textContent = ""; setTimeout(() => { live.textContent = text; }, 60); };
  return (text: string, again = 6000) => {
    if (text === last && performance.now() - at < again) return;
    last = text; at = performance.now();
    if (!on() || !("speechSynthesis" in window)) { show(text); return; }
    live.textContent = "";
    speechSynthesis.cancel();
    const u = new SpeechSynthesisUtterance(text);
    u.lang = "en-GB";
    u.rate = Math.min(3, speed / 100);
    // A browser that will not speak yet leaves it to the screen reader.
    u.onerror = e => { if (e.error !== "interrupted" && e.error !== "canceled") show(text); };
    speechSynthesis.speak(u);
  };
}

const results = document.getElementById("results");
if (results) {
  const outcome = id("outcome");
  const best = document.querySelector(".cands input:checked + .cand strong")?.textContent;
  const text = `${outcome.textContent}. ${best ? `Best match: ${best}` : ""}`;
  const on = (sessionStorage.getItem("speak") ?? results.dataset.speak) === "true";
  speaker(() => on, Number(results.dataset.speed), outcome)(text);
  if (on) outcome.textContent = text;
}

const root = document.getElementById("camera");
if (root) start(root);

async function start(root: HTMLElement) {
  const video = root.querySelector("video")!, over = root.querySelector("canvas")!;
  const state = id("state"), take = id<HTMLButtonElement>("take"), skip = id("skip"), again = id("again");
  const which = id<HTMLSelectElement>("which"), speakBox = id<HTMLInputElement>("speak"), auto = id<HTMLInputElement>("auto");
  const say = speaker(() => speakBox.checked, Number(root.dataset.speed), id("live"));
  speakBox.checked = (sessionStorage.getItem("speak") ?? String(speakBox.checked)) === "true";
  speakBox.addEventListener("change", () => sessionStorage.setItem("speak", String(speakBox.checked)));
  const steady = Number(root.dataset.steady) * 100;
  const tell = (text: string, repeat?: number) => { if (state.textContent !== text) state.textContent = text; say(text, repeat); };

  let audio: AudioContext | undefined;
  const tone = (notes: number[]) => {
    if (root.dataset.sounds !== "true") return;
    try {
      audio ??= new AudioContext();
      notes.forEach((hz, i) => {
        const o = audio!.createOscillator(), v = audio!.createGain(), t = audio!.currentTime + i * 0.11;
        o.frequency.value = hz;
        v.gain.setValueAtTime(0.12, t);
        v.gain.exponentialRampToValueAtTime(0.001, t + 0.1);
        o.connect(v).connect(audio!.destination);
        o.start(t); o.stop(t + 0.1);
      });
    } catch { /* Sound is an extra. */ }
  };

  let stream: MediaStream | undefined;
  const open = async (device?: string) => {
    stream?.getTracks().forEach(t => t.stop());
    stream = await navigator.mediaDevices.getUserMedia({ audio: false, video: { width: { ideal: 1920 }, height: { ideal: 1080 }, ...(device ? { deviceId: { exact: device } } : { facingMode: { ideal: "environment" } }) } });
    video.srcObject = stream;
    await video.play();
    const back = stream.getVideoTracks()[0].getSettings().facingMode === "environment";
    root.classList.toggle("mirror", root.dataset.mirror === "true" && !back);
    const now = stream.getVideoTracks()[0].getSettings().deviceId;
    const list = (await navigator.mediaDevices.enumerateDevices()).filter(d => d.kind === "videoinput");
    which.replaceChildren(...list.map((d, i) => new Option(d.label || `Camera ${i + 1}`, d.deviceId, false, d.deviceId === now)));
  };
  const failed = (e: unknown) => {
    root.hidden = true;
    const p = id("no-camera"), name = (e as DOMException)?.name;
    p.textContent = !navigator.mediaDevices ? "The camera needs a secure address (https)." : name === "NotAllowedError" ? "The browser is not allowed to use the camera." : name === "NotFoundError" ? "No camera was found." : "The camera could not be started.";
    p.hidden = false;
    id<HTMLDetailsElement>("photos").open = true;
  };
  root.hidden = false;
  id<HTMLDetailsElement>("photos").open = false;
  try {
    if (!navigator.mediaDevices) throw new Error("not secure");
    await open();
  } catch (e) { failed(e); return; }
  which.addEventListener("change", () => open(which.value).catch(failed));
  addEventListener("pagehide", () => { stream?.getTracks().forEach(t => t.stop()); speechSynthesis?.cancel(); });

  type Face = "obverse" | "reverse";
  const taken: Partial<Record<Face, Blob>> = {};
  let face: Face = "obverse", busy = false, turned = true, since = 0, last: Circle | null = null, held = 0, gone = 0, takenAt = 0, round: Circle | null = null, message = "", messageAt = 0;

  const small = document.createElement("canvas"), sc = small.getContext("2d", { willReadFrequently: true })!;
  const close = document.createElement("canvas"), cc = close.getContext("2d", { willReadFrequently: true })!;

  const step = () => {
    for (const f of ["obverse", "reverse"] as const) {
      const li = id(`step-${f}`), now = f === face && !busy;
      li.toggleAttribute("aria-current", now);
      if (now) li.setAttribute("aria-current", "step");
      li.querySelector("span")!.textContent = taken[f] ? "Done" : now ? "Now" : "Next";
    }
    skip.hidden = !taken.obverse || busy;
    again.hidden = !taken.obverse || busy;
    take.disabled = busy;
  };

  // The words change only when the reason has lasted, so that they do not chatter.
  const hint = (text: string, now: number) => {
    if (text !== message) { message = text; messageAt = now; }
    if (now - messageAt > 450) tell(text);
  };

  const draw = (c: Circle | null, good: boolean, scale: number) => {
    over.width = over.clientWidth * devicePixelRatio;
    over.height = over.clientHeight * devicePixelRatio;
    const g = over.getContext("2d")!, k = over.width / video.videoWidth;
    g.lineWidth = over.width / 110;
    if (c) {
      g.strokeStyle = good ? "#3ddc84" : "#ffd23d";
      g.beginPath(); g.arc(c.x * scale * k, c.y * scale * k, c.r * scale * k, 0, 7); g.stroke();
    } else {
      g.strokeStyle = "#fff"; g.setLineDash([over.width / 50, over.width / 60]);
      g.beginPath(); g.arc(over.width / 2, over.height / 2, over.height * 0.36, 0, 7); g.stroke();
    }
  };

  const watch = () => {
    setTimeout(watch, 70);
    if (busy || !video.videoWidth || document.hidden) return;
    const now = performance.now(), h = 132, w = Math.round(h * video.videoWidth / video.videoHeight), scale = video.videoHeight / h;
    if (small.width !== w) { small.width = w; small.height = h; }
    sc.drawImage(video, 0, 0, w, h);
    const g = new Float32Array(w * h);
    grey(sc.getImageData(0, 0, w, h).data, g);
    const c = findCircle(g, w, h);
    round = c;
    if (!c) {
      held = 0; last = null; gone ||= now;
      if (now - gone > 350) turned = true;
      draw(null, false, scale);
      if (now - takenAt > 2500) hint(face === "obverse" ? "Show the coin to the camera" : "Turn the coin over and show it again", now);
      return;
    }
    gone = 0;
    const moved = last ? Math.hypot(c.x - last.x, c.y - last.y) + Math.abs(c.r - last.r) : 99;
    last = c;
    const side = 256, d = 2.1 * c.r * scale;
    close.width = close.height = side;
    cc.drawImage(video, (c.x * scale) - d / 2, (c.y * scale) - d / 2, d, d, 0, 0, side, side);
    const look = judge(cc.getImageData(0, 0, side, side).data, side, side, { x: side / 2, y: side / 2, r: side / 2.1 });
    root.dataset.look = `${c.score.toFixed(2)} ${look.glare.toFixed(3)} ${look.light.toFixed(0)} ${look.sharp.toFixed(2)}`;
    let wrong = "";
    if (!turned) wrong = "Turn the coin over";
    else if (c.r < h * 0.17) wrong = "Move closer";
    else if (c.x - c.r < 1 || c.y - c.r < 1 || c.x + c.r > w - 1 || c.y + c.r > h - 1) wrong = "Move back a little";
    else if (look.light < 40) wrong = "Too dark";
    else if (look.glare > 0.035) wrong = "Glare. Tilt the coin";
    else if (moved > 5) wrong = "Hold still";
    else if (look.sharp < 0.35) wrong = "Blurred. Move back a little";
    draw(c, !wrong, scale);
    if (wrong) {
      held = 0;
      if (turned || now - takenAt > 2500) hint(wrong, now);
      return;
    }
    if (!held) { held = now; if (now - since > 2000) { since = now; tone([660]); } }
    hint("Hold still", now);
    if (auto.checked && now - held >= steady) capture();
  };

  const picture = () => new Promise<Blob>((ok, no) => {
    const c = document.createElement("canvas"), g = c.getContext("2d")!, k = video.videoHeight / 132;
    if (round && root.dataset.cut === "true") {
      const r = round.r * k * 1.05, size = Math.min(1600, Math.round(2 * r));
      c.width = c.height = size;
      g.beginPath(); g.arc(size / 2, size / 2, size / 2, 0, 7); g.clip();
      g.drawImage(video, round.x * k - r, round.y * k - r, 2 * r, 2 * r, 0, 0, size, size);
      c.toBlob(b => b ? ok(b) : no(new Error("no picture")), "image/webp", 0.93);
      return;
    }
    c.width = video.videoWidth; c.height = video.videoHeight;
    g.drawImage(video, 0, 0);
    c.toBlob(b => b ? ok(b) : no(new Error("no picture")), "image/jpeg", 0.92);
  });

  const capture = async () => {
    if (busy) return;
    busy = true;
    taken[face] = await picture();
    takenAt = performance.now();
    held = 0; message = "";
    tone([880, 1175]);
    navigator.vibrate?.(80);
    if (face === "obverse") {
      face = "reverse"; turned = false; busy = false;
      step();
      tell("Got the obverse. Turn the coin over");
      return;
    }
    send();
  };

  const reset = () => {
    delete taken.obverse; delete taken.reverse;
    face = "obverse"; busy = false; turned = true; message = "";
    step();
  };

  const send = async () => {
    busy = true;
    step();
    tell(taken.reverse ? "Got the reverse. Reading the coin" : "Reading the coin");
    const still = setInterval(() => tell("Still reading the coin", 0), 9000);
    const d = new FormData();
    for (const f of ["obverse", "reverse"] as const) if (taken[f]) d.set(f, taken[f]!, f);
    try {
      const r = await fetch(root.dataset.post!, { method: "POST", body: d, headers: { Accept: "application/json" } });
      const body = await r.json();
      if (!r.ok) throw new Error(body.error);
      tone([880, 1175, 1568]);
      location.href = body.next;
    } catch (e) {
      tone([330, 262]);
      again.hidden = false;
      tell((e as Error).message || "The coin could not be read. Try again", 0);
      take.disabled = true;
    } finally { clearInterval(still); }
  };

  take.addEventListener("click", capture);
  skip.addEventListener("click", send);
  again.addEventListener("click", () => { reset(); tell("Show the coin to the camera", 0); take.focus(); });
  document.addEventListener("keydown", e => {
    if (e.code !== "Space" || (e.target as HTMLElement).closest("button,input,select,summary,a,textarea")) return;
    e.preventDefault();
    if (!take.disabled) capture();
  });
  step();
  tell("Show the coin to the camera");
  watch();
}

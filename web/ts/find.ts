// Finds one round coin in a small grey picture, and judges whether it is fit to capture.

export type Circle = { x: number; y: number; r: number; score: number };

export function grey(rgba: Uint8ClampedArray, out: Float32Array) {
  for (let i = 0, j = 0; i < out.length; i++, j += 4) out[i] = 0.299 * rgba[j] + 0.587 * rgba[j + 1] + 0.114 * rgba[j + 2];
}

const rays = 72, LEAST = 0.68, DROP = 0.14, SLACK = 0.03;

// Every edge votes for the centres it could belong to; the best centre then picks the
// largest radius that has an edge most of the way round.
export function findCircle(g: Float32Array, w: number, h: number): Circle | null {
  const low = Math.round(h * 0.12), high = Math.round(h * 0.5);
  const gx = new Float32Array(w * h), gy = new Float32Array(w * h), m = new Float32Array(w * h);
  let sum = 0;
  for (let y = 1; y < h - 1; y++) for (let x = 1; x < w - 1; x++) {
    const i = y * w + x;
    const a = g[i - w - 1], b = g[i - w], c = g[i - w + 1], d = g[i - 1], e = g[i + 1], f = g[i + w - 1], k = g[i + w], l = g[i + w + 1];
    gx[i] = c + 2 * e + l - a - 2 * d - f;
    gy[i] = f + 2 * k + l - a - 2 * b - c;
    sum += m[i] = Math.hypot(gx[i], gy[i]);
  }
  const edge = Math.max(40, 1.6 * sum / (w * h));
  const cell = 3, cw = Math.ceil(w / cell), ch = Math.ceil(h / cell), votes = new Float32Array(cw * ch);
  for (let i = 0; i < m.length; i++) {
    if (m[i] < edge) continue;
    const x = i % w, y = (i - x) / w, dx = gx[i] / m[i], dy = gy[i] / m[i];
    for (const way of [-1, 1]) for (let r = low; r <= high; r += 2) {
      const cx = x + way * dx * r, cy = y + way * dy * r;
      if (cx < 0 || cy < 0 || cx >= w || cy >= h) break;
      votes[((cy / cell) | 0) * cw + ((cx / cell) | 0)] += 1 / r;
    }
  }
  const smooth = new Float32Array(votes.length);
  for (let y = 1; y < ch - 1; y++) for (let x = 1; x < cw - 1; x++) {
    let s = 0;
    for (let j = -1; j <= 1; j++) for (let i = -1; i <= 1; i++) s += votes[(y + j) * cw + x + i];
    smooth[y * cw + x] = s;
  }
  let best: Circle | null = null;
  for (let tries = 0; tries < 5; tries++) {
    let at = 0;
    for (let i = 1; i < smooth.length; i++) if (smooth[i] > smooth[at]) at = i;
    if (!smooth[at]) break;
    const cx = ((at % cw) + 0.5) * cell, cy = (Math.floor(at / cw) + 0.5) * cell;
    for (let y = -3; y <= 3; y++) for (let x = -3; x <= 3; x++) {
      const i = at + y * cw + x;
      if (i >= 0 && i < smooth.length) smooth[i] = 0;
    }
    for (let oy = -6; oy <= 6; oy += 2) for (let ox = -6; ox <= 6; ox += 2) {
      const c = around(m, gx, gy, w, h, cx + ox, cy + oy, low, high, edge);
      if (c && (!best || worth(c, h) > worth(best, h))) best = c;
    }
  }
  if (!best) return null;
  const c = settle(best, m, gx, gy, w, h, edge);
  // Pixels are counted from their corners outside this file.
  return { ...c, x: c.x + 0.5, y: c.y + 0.5 };
}

// Rings of beads and legends lie inside the rim, so a larger circle counts for more.
const worth = (c: Circle, h: number) => c.score * (0.6 + c.r / h);

// Moves a circle on to the outermost edge near it, and lets it take in a rim that is not round.
function settle(c: Circle, m: Float32Array, gx: Float32Array, gy: Float32Array, w: number, h: number, edge: number): Circle {
  for (let pass = 0; pass < 4; pass++) {
    const pts: [number, number, number][] = [];
    for (let k = 0; k < rays; k++) {
      const ux = Math.cos(2 * Math.PI * k / rays), uy = Math.sin(2 * Math.PI * k / rays);
      for (let r = c.r * (pass ? 1.08 : 1.13); r > c.r * 0.88; r -= 0.5) {
        const x = Math.round(c.x + ux * r), y = Math.round(c.y + uy * r);
        if (x < 1 || y < 1 || x >= w - 1 || y >= h - 1) continue;
        const i = y * w + x;
        if (m[i] >= edge && Math.abs(gx[i] * ux + gy[i] * uy) > 0.8 * m[i]) { pts.push([c.x + ux * r, c.y + uy * r, r]); break; }
      }
    }
    if (pts.length < rays * 0.5) break;
    const mid = pts.map(p => p[2]).sort((a, b) => a - b)[pts.length >> 1];
    // Least squares for x² + y² = ax + by + d, about the present centre.
    let sx = 0, sy = 0, sxx = 0, syy = 0, sxy = 0, sz = 0, sxz = 0, syz = 0, n = 0;
    for (const [px, py, r] of pts) {
      if (Math.abs(r - mid) > c.r * (pass ? 0.05 : 0.1)) continue;
      const x = px - c.x, y = py - c.y, z = x * x + y * y;
      n++; sx += x; sy += y; sxx += x * x; syy += y * y; sxy += x * y; sz += z; sxz += x * z; syz += y * z;
    }
    const a = sxx - sx * sx / n, b = sxy - sx * sy / n, d = syy - sy * sy / n, e = sxz - sx * sz / n, f = syz - sy * sz / n, det = a * d - b * b;
    if (n < rays * 0.4 || Math.abs(det) < 1e-6) break;
    const dx = (e * d - f * b) / det / 2, dy = (f * a - e * b) / det / 2;
    if (Math.hypot(dx, dy) > c.r * 0.2) break;
    const far = pts.map(p => Math.hypot(p[0] - c.x - dx, p[1] - c.y - dy)).sort((p, q) => p - q);
    c = { x: c.x + dx, y: c.y + dy, r: far[Math.floor(far.length * 0.8)], score: c.score };
  }
  return c;
}

function around(m: Float32Array, gx: Float32Array, gy: Float32Array, w: number, h: number, cx: number, cy: number, low: number, high: number, edge: number): Circle | null {
  const hits = new Uint8Array(high + 8), seen = new Uint8Array(high + 8);
  for (let k = 0; k < rays; k++) {
    const ux = Math.cos(2 * Math.PI * k / rays), uy = Math.sin(2 * Math.PI * k / rays);
    let last = 0;
    for (let r = low; r <= high; r++) {
      const x = Math.round(cx + ux * r), y = Math.round(cy + uy * r);
      if (x < 1 || y < 1 || x >= w - 1 || y >= h - 1) break;
      seen[r]++;
      const i = y * w + x;
      if (m[i] < edge || Math.abs(gx[i] * ux + gy[i] * uy) < 0.85 * m[i]) continue;
      // Hammered coins are not quite round, so an edge counts for the radii near it too.
      const slack = Math.max(1, Math.round(r * SLACK));
      for (let j = Math.max(last + 1, r - slack); j <= r + slack; j++) hits[j]++;
      last = r + slack;
    }
  }
  let best: Circle | null = null;
  for (let r = low; r <= high; r++) {
    const score = hits[r] / rays;
    if (seen[r] >= rays * 0.7 && score >= LEAST && (!best || score > best.score - DROP)) best = { x: cx, y: cy, r, score };
  }
  return best;
}

export type Look = { glare: number; light: number; sharp: number };

// Judges the part of an RGBA picture inside a circle.
export function judge(p: Uint8ClampedArray, w: number, h: number, c: { x: number; y: number; r: number }): Look {
  let n = 0, bright = 0, light = 0, lap = 0, lap2 = 0;
  const l = (x: number, y: number) => { const i = 4 * (y * w + x); return 0.299 * p[i] + 0.587 * p[i + 1] + 0.114 * p[i + 2]; };
  const r = c.r * 0.92;
  for (let y = Math.max(1, Math.ceil(c.y - r)); y < Math.min(h - 1, c.y + r); y++) for (let x = Math.max(1, Math.ceil(c.x - r)); x < Math.min(w - 1, c.x + r); x++) {
    if ((x - c.x) ** 2 + (y - c.y) ** 2 > r * r) continue;
    const v = l(x, y), d = 4 * v - l(x - 1, y) - l(x + 1, y) - l(x, y - 1) - l(x, y + 1);
    n++; light += v; lap += d; lap2 += d * d;
    if (v > 249) bright++;
  }
  if (!n) return { glare: 0, light: 0, sharp: 0 };
  light /= n;
  return { glare: bright / n, light, sharp: (lap2 / n - (lap / n) ** 2) / Math.max(20, light) };
}

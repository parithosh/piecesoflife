// Copied unchanged from https://github.com/parithosh/design-language-collection
// (lib/micrographics.mjs, MIT). Change it there, then copy it back.
//
// Micrographics shared by every theme: small technical marks, each drawn from a
// real value. Every function takes plain data and returns an SVG string, so it
// works in the browser, on a server and in a script that writes .svg files.
//
// Marks draw in currentColor, with type in the theme's mono, and are one ink
// until these are set:
//   --mg-hi            the one emphasised part
//   --mg-2, --mg-3     second and third threads through ticks, bars, petals and cloth
//   --mg-fill          solid areas: the globe's sea, the moon's lit side, under a trace
//   --mg-ground        what a lockup's chip is knocked out to, when not --bg
// Stone sets --mg-hi to its signal red. Pallu sets them all with data-mg="ivory|rani|peacock|marigold" (motifs.css).
//
//   globe     a place, on a graticule turned to face it
//   dial      a share of a whole, as a ring of ticks
//   scale     a value between two limits, on a ruler
//   bars      a cycle such as the 24 hours of a day, with its low and peak named
//   trace     a series, ending in its latest point
//   moon      the moon's phase on a date
//   barcode   a short code, as scannable Code 39
//   hash      any text, as a mirrored matrix that is always the same for that text
//   seal      a line of text set in a circle, around another mark if given
//   strip     a line of text run out with hatching, for edges and dividers
//   strata    parts of a whole, as a core sample (Stone)
//   weave     any text, as a weaving draft (Pallu)
//   rosette   a cycle such as twelve months, as petals (Pallu)
//   cloth     who gave what to each question, as woven lozenges (Pallu)
//   kolam     a number of people, as one line drawn round them all (Pallu)
//   lamps     how many of a group are in, as lit lamps (Pallu)
//   lockup    a mark beside lines of type

const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);
const n = (x) => +x.toFixed(2);
const rad = (deg) => (deg * Math.PI) / 180;
const range = (k) => Array.from({ length: k }, (_, i) => i);
const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

const INK = "currentColor";
const HI = "var(--mg-hi, currentColor)";
const THREADS = [INK, "var(--mg-2, currentColor)", "var(--mg-3, currentColor)"];
// Areas that stay empty in a one-ink mark.
const FILL = "var(--mg-fill, none)";
// Shows the cloth through a solid shape.
const GROUND = "var(--mg-ground, var(--bg, #fff))";
const UNDER = ["var(--mg-2, none)", "var(--mg-3, none)"];
const ADVANCE = 0.6; // width of one Commit Mono character, in ems

const mark = (w, h, label, body) =>
  `<svg xmlns="http://www.w3.org/2000/svg" width="${n(w)}" height="${n(h)}" viewBox="0 0 ${n(w)} ${n(h)}" role="img" aria-label="${esc(label)}">${body}</svg>`;
const line = (d, { w = 1.2, color = INK } = {}) =>
  `<path d="${d}" fill="none" stroke-width="${w}" style="stroke:${color}"/>`;
const shape = (d, color = INK) => `<path d="${d}" style="fill:${color}"/>`;
/** One path per thread: item i goes to thread pick(i). */
const threads = (items, pick, draw) => THREADS.map((color, t) => {
  const d = items.filter((_, i) => pick(i) === t).join("");
  return d && draw(d, color);
}).join("");
const ring = (cx, cy, r, w = 1.2, fill = "none") => `<circle cx="${cx}" cy="${cy}" r="${r}" stroke="currentColor" stroke-width="${w}" style="fill:${fill}"/>`;
const dot = (cx, cy, r, color = INK) => `<circle cx="${n(cx)}" cy="${n(cy)}" r="${r}" style="fill:${color}"/>`;
const rect = (x, y, w, h) => `M${n(x)} ${n(y)}h${n(w)}v${n(h)}h${n(-w)}z`;
const type = (x, y, s, { size = 9, anchor = "start", fill = "currentColor", extra = "" } = {}) =>
  `<text x="${n(x)}" y="${n(y)}" font-size="${size}" text-anchor="${anchor}" style="font-family:var(--font-mono, monospace);fill:${fill}"${extra}>${esc(s)}</text>`;
const polar = (cx, cy, r, deg) => [n(cx + r * Math.cos(rad(deg))), n(cy + r * Math.sin(rad(deg)))];

/** Pseudo-random bits seeded by text (FNV-1a, then xorshift32): the same text always gives the same bits. */
function bits(text) {
  let h = 0x811c9dc5;
  for (const b of new TextEncoder().encode(String(text))) h = Math.imul(h ^ b, 0x01000193);
  h = h || 1;
  return () => {
    h ^= h << 13;
    h ^= h >>> 17;
    h ^= h << 5;
    return (h >>> 16) & 1;
  };
}

/** @param {{lat: number, lon: number}} d degrees, north and east positive */
export function globe({ lat, lon }) {
  const c = 48, R = 44, lat0 = rad(lat * 0.6), lon0 = rad(lon - 18);
  const project = (la, lo) => {
    const p = rad(la), l = rad(lo) - lon0;
    return {
      x: c + R * Math.cos(p) * Math.sin(l),
      y: c - R * (Math.cos(lat0) * Math.sin(p) - Math.sin(lat0) * Math.cos(p) * Math.cos(l)),
      front: Math.sin(lat0) * Math.sin(p) + Math.cos(lat0) * Math.cos(p) * Math.cos(l) >= 0,
    };
  };
  const here = project(lat, lon);
  // The graticule stops short of the dot, so the place reads at small sizes.
  const path = (points) => {
    let d = "", pen = false;
    for (const [la, lo] of points) {
      const p = project(la, lo);
      const show = p.front && Math.hypot(p.x - here.x, p.y - here.y) > 8;
      if (show) d += `${pen ? "L" : "M"}${n(p.x)} ${n(p.y)}`;
      pen = show;
    }
    return d;
  };
  const meridians = range(12).map((i) => path(range(61).map((k) => [k * 3 - 90, i * 30])));
  const parallels = [-60, -30, 0, 30, 60].map((la) => path(range(121).map((k) => [la, k * 3])));
  return mark(96, 96, `Globe marking ${coords(lat, lon).join(", ")}`,
    ring(c, c, R, 1.6, FILL) + line([...meridians, ...parallels].join(""), { w: 1 }) + dot(here.x, here.y, 4.5, HI));
}

/** Coordinates as type: coords(52.52, 13.405) → ["52.5200° N", "13.4050° E"]. */
export const coords = (lat, lon) => [
  `${Math.abs(lat).toFixed(4)}° ${lat < 0 ? "S" : "N"}`,
  `${Math.abs(lon).toFixed(4)}° ${lon < 0 ? "W" : "E"}`,
];

/** @param {{value: number, max?: number, text?: string}} d `text` replaces the percentage in the middle */
export function dial({ value, max = 100, text }) {
  const share = clamp(value / max, 0, 1), steps = 54, at = Math.round(share * steps);
  const tick = (i, r0, r1) => {
    const deg = 135 + (i * 270) / steps;
    return `M${polar(48, 48, r0, deg).join(" ")}L${polar(48, 48, r1, deg).join(" ")}`;
  };
  const on = threads(range(at).map((i) => tick(i, 32, 44)), (i) => [1, 2, 0][Math.floor((i * 3) / steps)], (d, color) => line(d, { w: 1.6, color }));
  const off = range(steps + 1).filter((i) => i > at).map((i) => tick(i, 41, 44)).join("");
  const label = text ?? `${Math.round(share * 100)}%`;
  return mark(96, 96, `Dial at ${label}`,
    on + line(off, { w: 1 }) + line(tick(at, 26, 46), { w: 3, color: HI }) + type(48, 53, label, { size: 14, anchor: "middle" }));
}

/** @param {{from: number, to: number, value: number, unit?: string}} d */
export function scale({ from, to, value, unit = "" }) {
  const x0 = 10, W = 140, x = x0 + clamp((value - from) / (to - from), 0, 1) * W;
  const ticks = range(41).map((i) => `M${n(x0 + (i * W) / 40)} 34v${i % 10 === 0 ? 12 : i % 5 === 0 ? 8 : 5}`);
  const shown = `${value}${unit}`;
  const half = (shown.length * 10 * ADVANCE) / 2;
  return mark(160, 64, `Scale from ${from} to ${to}${unit}, at ${shown}`,
    line(`M${x0} 34h${W}`, { w: 1 }) + threads(ticks, (i) => (x0 + (i * W) / 40 <= x ? 1 : 0), (d, color) => line(d, { w: 1, color })) + shape(`M${n(x)} 32l-4.5 -9h9z`, HI)
    + type(clamp(x, half, 160 - half), 17, shown, { size: 10, anchor: "middle" })
    + type(x0, 58, from) + type(x0 + W, 58, to, { anchor: "end" }));
}

/** @param {{values: number[], labels?: string[]}} d the lowest and highest bars print their label */
export function bars({ values, labels }) {
  const W = 160, base = 48, step = W / values.length, max = Math.max(...values);
  const peak = values.indexOf(max), low = values.indexOf(Math.min(...values));
  const bar = (i) => {
    const h = Math.max(1, (values[i] / max) * 44);
    return rect(i * step + step * 0.12, base - h, step * 0.76, h);
  };
  const half = (i) => (labels[i].length * 9 * ADVANCE) / 2;
  const at = (i) => clamp((i + 0.5) * step, half(i), W - half(i));
  let names = "";
  if (labels) {
    names = type(at(peak), 60, labels[peak], { anchor: "middle" });
    if (Math.abs(at(peak) - at(low)) > half(peak) + half(low) + 6) names += type(at(low), 60, labels[low], { anchor: "middle" });
  }
  return mark(W, 64, `${values.length} bars${labels ? `, lowest at ${labels[low]}, highest at ${labels[peak]}` : ""}`,
    threads(values.map((_, i) => (i === peak ? "" : bar(i))), (i) => (values[i] < max / 3 ? 2 : values[i] < (max * 2) / 3 ? 1 : 0), shape) + shape(bar(peak), HI) + names);
}

/** @param {{values: number[]}} d */
export function trace({ values }) {
  const x0 = 4, x1 = 152, lo = Math.min(...values), hi = Math.max(...values);
  const x = (i) => x0 + (i * (x1 - x0)) / (values.length - 1);
  const y = (v) => 48 - ((v - lo) / (hi - lo || 1)) * 40;
  const ticks = values.map((_, i) => `M${n(x(i))} 56v${i % 5 === 0 ? 6 : 3}`).join("");
  const points = values.map((v, i) => `${n(x(i))} ${n(y(v))}`).join("L");
  return mark(160, 64, `Trace of ${values.length} points, ending at ${values.at(-1)}`,
    shape(`M${x0} 56L${points}L${x1} 56z`, FILL) + line(`M${x0} 56H${x1}${ticks}`, { w: 1 }) + line(`M${points}`, { w: 1.6 })
    + dot(x1, y(values.at(-1)), 4, HI));
}

/** The moon's age as a share of its cycle: 0 new, 0.5 full. Uses the mean cycle, so it can be up to a day out. */
export function moonPhase(date) {
  const days = (new Date(date) - Date.UTC(2000, 0, 6, 18, 14)) / 86400000;
  return (((days / 29.530588853) % 1) + 1) % 1;
}

/** @param {{date: Date | string | number}} d drawn as seen from the northern hemisphere, with the dark side ruled */
export function moon({ date }) {
  const p = moonPhase(date), R = 44, k = Math.cos(2 * Math.PI * p);
  const lit = `M48 ${48 - R}A${R} ${R} 0 0 ${p < 0.5 ? 1 : 0} 48 ${48 + R}A${n(Math.abs(k) * R)} ${R} 0 0 ${(p < 0.5) === (k > 0) ? 0 : 1} 48 ${48 - R}z`;
  const rows = range(29).map((i) => {
    const y = (i - 14) * 3, w = Math.sqrt(R * R - y * y);
    const [a, b] = p < 0.5 ? [-w, w * k] : [-w * k, w];
    return b - a > 0.5 ? `M${n(48 + a)} ${48 + y}H${n(48 + b)}` : "";
  });
  const names = ["New moon", "Waxing crescent", "First quarter", "Waxing gibbous", "Full moon", "Waning gibbous", "Last quarter", "Waning crescent"];
  return mark(96, 96, names[Math.round(p * 8) % 8], shape(lit, FILL) + ring(48, 48, R, 1.6) + line(rows.join(""), { w: 1.4 }));
}

// Code 39: nine elements per character, bar first, n(arrow) or w(ide). It also has
// $ / + %, left out because many readers take them as the start of an escape.
const CODE39 = Object.fromEntries(
  ("0nnnwwnwnn 1wnnwnnnnw 2nnwwnnnnw 3wnwwnnnnn 4nnnwwnnnw 5wnnwwnnnn 6nnwwwnnnn 7nnnwnnwnw 8wnnwnnwnn 9nnwwnnwnn "
  + "Awnnnnwnnw Bnnwnnwnnw Cwnwnnwnnn Dnnnnwwnnw Ewnnnwwnnn Fnnwnwwnnn Gnnnnnwwnw Hwnnnnwwnn Innwnnwwnn Jnnnnwwwnn "
  + "Kwnnnnnnww Lnnwnnnnww Mwnwnnnnwn Nnnnnwnnww Ownnnwnnwn Pnnwnwnnwn Qnnnnnnwww Rwnnnnnwwn Snnwnnnwwn Tnnnnwnwwn "
  + "Uwwnnnnnnw Vnwwnnnnnw Wwwwnnnnnn Xnwnnwnnnw Ywwnnwnnnn Znwwnwnnnn -nwnnnnwnw .wwnnnnwnn _nwwnnnwnn *nwnnwnwnn").split(" ").map((s) => [s[0] === "_" ? " " : s[0], s.slice(1)]),
);

/** @param {{text: string}} d A–Z, 0–9, space, dot and hyphen; the ten clear units at each end are part of the code */
export function barcode({ text }) {
  const code = String(text).toUpperCase();
  if (!/^[0-9A-Z .-]+$/.test(code)) throw new Error(`barcode: Code 39 cannot encode "${text}"`);
  let x = 10, d = "";
  for (const ch of `*${code}*`) {
    [...CODE39[ch]].forEach((e, i) => {
      const w = e === "w" ? 3 : 1;
      if (i % 2 === 0) d += rect(x, 4, w, 42);
      x += w;
    });
    x += 1;
  }
  const W = x - 1 + 10;
  return mark(W, 64, `Barcode: ${code}`, shape(d) + type(W / 2, 59, code, { size: 10, anchor: "middle", extra: ' letter-spacing="2"' }));
}

/** @param {{text: string}} d */
export function hash({ text }) {
  const bit = bits(text), N = 9, s = 9, o = (96 - N * s) / 2;
  const cells = [], rings = [];
  for (let r = 0; r < N; r++) {
    for (let c = 0; c <= N >> 1; c++) {
      if (!bit()) continue;
      for (const k of new Set([c, N - 1 - c])) {
        cells.push(rect(o + k * s + 0.6, o + r * s + 0.6, s - 1.2, s - 1.2));
        rings.push(Math.max(Math.abs(r - 4), Math.abs(k - 4)) % 3);
      }
    }
  }
  const corners = "M2 10V2H10M86 2H94V10M94 86V94H86M10 94H2V86";
  return mark(96, 96, `Hash of ${text}`, line(corners, { color: HI }) + threads(cells, (i) => rings[i], shape));
}

/** @param {{text: string, mark?: string}} d `mark` is another micrographic for the centre */
export function seal({ text, mark: inner }) {
  const chars = [...String(text).toUpperCase(), " ", "·", " "];
  const size = clamp((2 * Math.PI * 39) / chars.length / 0.72, 5, 11);
  const letters = chars.map((ch, i) =>
    ch === " " ? "" : type(48, 9 + size * 0.36, ch, { size: n(size), anchor: "middle", extra: ` transform="rotate(${n((i * 360) / chars.length)} 48 48)"` }));
  const rays = range(36).map((i) => `M${polar(48, 48, 10, i * 10).join(" ")}L${polar(48, 48, 26, i * 10).join(" ")}`);
  return mark(96, 96, text, letters.join("") + (inner ? place(inner, 24, 24, 48, 48) : threads(rays, (i) => i % 3, (d, color) => line(d, { color })) + dot(48, 48, 4, HI)));
}

/** @param {{text: string, width?: number}} d grows past `width` when the text needs it */
export function strip({ text, width: min = 320 }) {
  const s = String(text).toUpperCase(), x0 = 22 + s.length * (9 * ADVANCE + 1) + 8, width = Math.max(min, x0);
  const slashes = range(Math.max(0, Math.floor((width - x0 - 8) / 6))).map((i) => `M${n(x0 + i * 6)} 18l5 -12h2.6l-5 12z`);
  return mark(width, 24, text,
    line(`M0 .5H${width}M0 23.5H${width}`, { w: 1 }) + shape("M4 6l9 6l-9 6z", HI)
    + type(22, 15.2, s, { extra: ' letter-spacing="1"' }) + threads(slashes, (i) => i % 3, shape));
}

/** @param {{parts: {label: string, value: number}[]}} d top layer first, the largest emphasised; layers too thin for type go unnamed */
export function strata({ parts }) {
  const total = parts.reduce((s, p) => s + p.value, 0), X = 2, W = 44, H = 92;
  const main = parts.reduce((m, p, i) => (p.value > parts[m].value ? i : m), 0);
  // Each texture fills a layer from y to y + h, evenly from its own top edge.
  const textures = [
    (y, h, color) => shape(rect(X, y, W, h), color),
    (y, h, color) => line(range(Math.floor((h - 1) / 4)).map((i) => `M${X} ${n(y + 4 * (i + 1))}h${W}`).join(""), { w: 1, color }),
    (y, h, color) => range(Math.floor((h - 2) / 5)).flatMap((r) => range(r % 2 ? 7 : 8).map((c) => dot(X + 4.5 + c * 5 + (r % 2 ? 2.5 : 0), y + 4 + r * 5, 0.9, color))).join(""),
    (y, h, color) => line(range(Math.ceil((W + h) / 5)).map((i) => {
      const k = (i + 1) * 5, a = Math.max(0, k - h), b = Math.min(W, k);
      return a < b ? `M${n(X + a)} ${n(y + k - a)}L${n(X + b)} ${n(y + k - b)}` : "";
    }).join(""), { w: 1, color }),
    () => "",
  ];
  let y = 2, body = "";
  parts.forEach((p, i) => {
    const h = (p.value / total) * H;
    body += textures[i % textures.length](y, h, i === main ? HI : INK) + (i ? line(`M${X} ${n(y)}h${W}`) : "");
    if (h >= 10) body += line(`M${X + W + 3} ${n(y + h / 2)}h8`, { w: 1 }) + type(X + W + 16, y + h / 2 + 3, `${p.label} ${Math.round((p.value / total) * 100)}%`);
    y += h;
  });
  return mark(160, 96, `Core sample: ${parts.map((p) => `${p.label} ${Math.round((p.value / total) * 100)}%`).join(", ")}`,
    body + `<rect x="${X}" y="2" width="${W}" height="${H}" fill="none" stroke="currentColor" stroke-width="1.6"/>`);
}

/** @param {{text: string}} d a four-shaft 2/2 twill whose threading and treadling follow the text, mirrored */
export function weave({ text }) {
  const bit = bits(text), N = 25, s = 3, gap = 4;
  const walk = () => {
    let at = bit() * 2 + bit(), dir = 1, run = 0;
    const half = range((N + 1) / 2).map(() => {
      // Turn only after two steps the same way, so the cloth keeps its diagonals.
      if (run++ > 1 && bit()) { dir = -dir; run = 1; }
      const v = at;
      at = (at + dir + 4) % 4;
      return v;
    });
    return [...half, ...half.slice(0, -1).reverse()];
  };
  const threading = walk(), treadling = walk();
  const lifts = (shaft, treadle) => (shaft - treadle + 4) % 4 < 2;
  const cell = (x, y) => rect(x + 0.2, y + 0.2, s - 0.4, s - 0.4);
  const top = 4 * s + gap, side = N * s + gap;
  // Raised warp shows as ink with a coloured stripe; the weft between it only shows once --mg-2 is set.
  const warp = [], stripe = [];
  let weft = "", draft = "", tie = "";
  threading.forEach((sh, c) => (draft += cell(c * s, (3 - sh) * s)));
  treadling.forEach((tr, r) => {
    draft += cell(side + tr * s, top + r * s);
    threading.forEach((sh, c) => {
      const at = cell(c * s, top + r * s);
      if (!lifts(sh, tr)) return void (weft += at);
      warp.push(at);
      stripe.push(Math.floor((Math.abs(c - (N >> 1)) + 1) / 3) % 2 ? 2 : 0);
    });
  });
  for (const sh of range(4)) for (const tr of range(4)) if (lifts(sh, tr)) tie += cell(side + tr * s, (3 - sh) * s);
  const size = side + 4 * s;
  return mark(size, size, `Weaving draft of ${text}`, shape(weft, UNDER[0]) + threads(warp, (i) => stripe[i], shape) + shape(draft) + shape(tie, HI));
}

/** @param {{values: number[]}} d clockwise from the top; the longest petal is filled */
export function rosette({ values }) {
  const max = Math.max(...values), peak = values.indexOf(max), step = 360 / values.length;
  const half = Math.min(7, 26 * Math.tan(rad(step / 2)) * 0.86);
  const petal = (v, i) => {
    const len = 12 + (v / max) * 24, mid = 10 + len * 0.6, tip = 10 + len;
    const d = `M48 38C${n(48 - half)} ${n(48 - 10 - len * 0.25)} ${n(48 - half)} ${n(48 - mid)} 48 ${n(48 - tip)}C${n(48 + half)} ${n(48 - mid)} ${n(48 + half)} ${n(48 - 10 - len * 0.25)} 48 38z`;
    return `<g transform="rotate(${n(i * step)} 48 48)">${i === peak ? shape(d, HI) : shape(d, UNDER[i % 2]) + line(d)}</g>`;
  };
  return mark(96, 96, `Rosette of ${values.length} petals, longest at ${peak + 1}`, values.map(petal).join("") + ring(48, 48, 6, 1.2, FILL) + dot(48, 48, 2));
}

/**
 * @param {{answers: number[][]}} d one row per person, one number per question: 0 nothing, 1 words, 2 a picture, 3 a recording.
 * The first person and question sit in the centre. Up to eight of either are mirrored into a medallion. Rows carry no
 * names, but their order is visible: sort them by what they hold, not by who they are.
 */
export function cloth({ answers }) {
  // Which row or question each column or line of the cloth shows, centre first.
  const spread = (k) => (k > 8
    ? range(k).map((i) => i - ((k - 1) >> 1)).map((d) => (d > 0 ? 2 * d - 1 : -2 * d))
    : range(2 * k - 1).map((i) => Math.abs(i - k + 1)));
  const across = spread(answers.length), down = spread(answers[0].length);
  const s = Math.min(19, 96 / Math.max(across.length, down.length));
  const x0 = 48 - (across.length * s) / 2, y0 = 48 - (down.length * s) / 2;
  const lozenge = (x, y, r) => `M${n(x)} ${n(y - r)}L${n(x + r)} ${n(y)}L${n(x)} ${n(y + r)}L${n(x - r)} ${n(y)}z`;
  let ink = "", ground = "", picture = "", recording = "";
  across.forEach((p, i) => down.forEach((q, j) => {
    const x = x0 + (i + 0.5) * s, y = y0 + (j + 0.5) * s, kind = answers[p][q];
    if (kind === 3) recording += lozenge(x, y, s / 2);
    else ink += lozenge(x, y, kind ? s / 2 : s * 0.12);
    if (kind === 1) ground += lozenge(x, y, s * 0.24);
    if (kind === 2) picture += lozenge(x, y, s * 0.3);
    if (kind === 3) ground += lozenge(x, y, s * 0.14);
  }));
  return mark(96, 96, `Cloth of ${answers.length} by ${answers[0].length} answers`,
    shape(ink) + shape(recording, HI) + shape(picture, THREADS[1]) + shape(ground, GROUND));
}

/** @param {{people: number}} d one dot each; an even number takes two interlaced lines */
export function kolam({ people }) {
  const odd = people % 2 === 1;
  const swing = people < 5 ? 13 : people < 9 ? 11 : Math.max(4, 70 / people), R = people < 9 ? 29 : 44 - swing;
  const curve = (side) => `M${range(361).map((k) => {
    const deg = k * (odd ? 2 : 1);
    return polar(48, 48, R + side * swing * Math.cos(rad((deg * people) / 2)), deg - 90).join(" ");
  }).join("L")}z`;
  const r = n(Math.min(3.2, (Math.PI * R * 0.45) / people));
  return mark(96, 96, `Kolam for ${people} ${people === 1 ? "person" : "people"}`,
    line(curve(1), { w: 2 }) + (odd ? "" : line(curve(-1), { w: 2, color: THREADS[1] }))
    + range(people).map((i) => dot(...polar(48, 48, R, (i * 360) / people - 90), r, HI)).join(""));
}

/** @param {{lit: number, of: number}} d lit from the left, in rows of up to eight, so it says how many and never who */
export function lamps({ lit, of }) {
  const s = 30, H = 56, cols = Math.min(of, 8), rows = Math.ceil(of / 8);
  let bowls = "", wicks = "", flames = "", cores = "";
  for (const i of range(of)) {
    const x = (i % 8) * s + s / 2, y = Math.floor(i / 8) * H;
    bowls += `M${x - 11} ${y + 38}h22c-1 9 -6 12 -11 12s-10 -3 -11 -12z`;
    if (i >= lit) { wicks += `M${x} ${y + 38}v-7`; continue; }
    flames += `M${x} ${y + 8}c5 8 7 12 7 17a7 7 0 0 1 -14 0c0 -5 2 -9 7 -17z`;
    cores += `M${x} ${y + 19}c2 3 3 5 3 7a3 3 0 0 1 -6 0c0 -2 1 -4 3 -7z`;
  }
  const shelves = range(rows).map((r) => `M4 ${r * H + 54}H${Math.min(8, of - r * 8) * s - 4}`).join("");
  return mark(cols * s, rows * H, `${lit} of ${of} lamps lit`,
    shape(bowls) + line(wicks, { w: 1.6 }) + shape(flames, HI) + shape(cores, GROUND) + line(shelves, { w: 1 }));
}

// Nest one mark inside another, scaled to fit the given box.
const place = (svg, x, y, w, h) => svg.replace(/width="[^"]+" height="[^"]+"/, `x="${n(x)}" y="${n(y)}" width="${n(w)}" height="${n(h)}"`);

/** @param {{mark: string, lines: string[], chip?: string}} d the chip is knocked out of a solid box */
export function lockup({ mark: inner, lines, chip }) {
  const [, iw, ih] = inner.match(/width="([^"]+)" height="([^"]+)"/).map(Number);
  const H = 72, w = (iw / ih) * H, x = w + 16, lead = 18, count = lines.length + (chip ? 1 : 0);
  const y0 = H / 2 - ((count - 1) * lead) / 2;
  const width = (s) => s.length * (12 * ADVANCE + 0.6);
  const caps = lines.map((s) => s.toUpperCase());
  const body = place(inner, 0, 0, w, H) + caps.map((s, i) => type(x, y0 + i * lead + 4.3, s, { size: 12, extra: ' letter-spacing="0.6"' })).join("");
  const cy = y0 + (count - 1) * lead;
  const box = chip ? shape(rect(x, cy - 8, width(chip) + 9, 16)) + type(x + 5, cy + 4.3, chip.toUpperCase(), { size: 12, fill: GROUND, extra: ' letter-spacing="0.6"' }) : "";
  return mark(x + Math.max(...caps.map(width), chip ? width(chip) + 9 : 0), H, [...lines, chip].filter(Boolean).join(", "), body + box);
}

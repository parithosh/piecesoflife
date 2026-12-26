// The cloth of an issue, drawn as SVG: Kanjivaram borders for its pages, and a
// trim and medallion for each member. Colours are the fabric's own variables,
// so everything re-dyes with its circle.

const dye = (name) => `var(--${name})`;
const n = (v) => +v.toFixed(2);
const each = (k, draw) => Array.from({ length: k }, (_, i) => draw(i)).join("");
const path = (d, fill) => `<path d="${d}" style="fill:${fill}"/>`;
const dot = (x, y, r, fill) => `<circle cx="${n(x)}" cy="${n(y)}" r="${r}" style="fill:${fill}"/>`;
const at = (x, y, scale, turn, body) => `<g transform="translate(${n(x)} ${n(y)}) rotate(${n(turn)}) scale(${scale})">${body}</g>`;
const petal = (l, w) => `M0 0C${w} ${n(-l * 0.35)} ${w} ${n(-l * 0.7)} 0 ${-l}C${-w} ${n(-l * 0.7)} ${-w} ${n(-l * 0.35)} 0 0z`;
const lozenge = (x, y, w, h) => `M${n(x - w)} ${n(y)}L${n(x)} ${n(y - h)}L${n(x + w)} ${n(y)}L${n(x)} ${n(y + h)}z`;
const flower = (k, l, w, fill, eye) => each(k, (i) => `<g transform="rotate(${n((i * 360) / k)})">${path(petal(l, w), fill)}</g>`) + dot(0, 0, n(l * 0.24), eye);

// The mango, or paisley: a leaf whose tip curls over.
const MANGO = "M1 -23C-3 -15 -15 -9 -15 5C-15 15 -8 21 1 21C10 21 16 14 16 5C16 -5 9 -9 7 -14C6 -18 8 -21 13 -20C10 -26 4 -27 1 -23z";
const mango = (silk, thread, heart) => path(MANGO, thread) + at(0.4, 1.2, 0.8, 0, path(MANGO, silk))
  + at(0.6, 3, 0.6, 0, path(MANGO, thread)) + at(0.7, 4, 0.45, 0, path(MANGO, silk)) + at(0.8, 7, 1, 0, flower(6, 5, 1.9, heart, thread))
  + each(13, (i) => { const a = Math.PI * (0.02 + (i / 12) * 1.12); return dot(0.5 + 19 * Math.cos(a), 5 + 19.5 * Math.sin(a), 1.15, thread); });
// The chakra: a wheel of petals in a ring.
const chakra = (silk, thread) => dot(0, 0, 12.5, thread) + dot(0, 0, 11, silk) + flower(12, 10, 2.2, thread, silk) + dot(0, 0, 1.2, thread);

let made = 0;
/** A tile of `W` by `H`, `scale`d up and repeated over the whole element. */
function repeat(W, H, scale, draw) {
  // Every copy defines its own patterns: one in a hidden element doesn't draw.
  const id = `cloth${made++}`;
  return `<svg xmlns="http://www.w3.org/2000/svg" aria-hidden="true"><defs>`
    + `<pattern id="${id}z" width="3" height="2.4" patternUnits="userSpaceOnUse"><rect width="3" height="2.4" style="fill:${dye("marigold")}"/><rect width="3" height=".8" style="fill:${dye("zari")}"/><rect y="1.5" width="1.5" height=".5" style="fill:${dye("emblem-pale")}"/></pattern>`
    + `<pattern id="${id}" width="${n(W * scale)}" height="${n(H * scale)}" patternUnits="userSpaceOnUse"><g transform="scale(${scale})">${draw(`url(#${id}z)`)}</g></pattern>`
    + `</defs><rect width="100%" height="100%" fill="url(#${id})"/></svg>`;
}

const SILKS = ["peacock", "sindoor", "rani"];

/**
 * The cloth an issue is woven from, its silk changing with the month:
 * `border`, which runs downwards from the selvedge on its left to temple
 * spikes on its right, and `buti`, a small motif for under a title.
 * @param {number} month
 */
export function kanjivaram(month) {
  const silk = dye(SILKS[month % SILKS.length]), ivory = dye("ivory"), H = 72;
  const line = (x, w, fill) => `<rect x="${x}" width="${w}" height="${H}" style="fill:${fill}"/>`;
  const beads = (x, r, zari) => each(12, (i) => dot(x, 3 + i * 6, r, zari) + dot(x, 3 + i * 6, n(r * 0.36), silk));
  // Temple spikes: the border's silk stepping into the body's, edged in gold.
  const temple = (x, length, zari) => each(4, (i) => {
    const y = 9 + i * 18, steps = 9, half = 8.4;
    let d = `M${x} ${n(y - half)}`;
    for (let k = 1; k <= steps; k++) d += `H${n(x + (length * k) / steps)}V${n(y - half * (1 - k / steps))}`;
    for (let k = steps - 1; k >= 0; k--) d += `V${n(y + half * (1 - k / steps))}H${n(x + (length * k) / steps)}`;
    d += "z";
    return path(d, zari) + `<g transform="translate(${x} ${y}) scale(.8 .7) translate(${-x} ${-y})">${path(d, silk)}</g>`
      + path(`M${x} ${n(y - 3.6)}L${n(x + length / 2)} ${y}L${x} ${n(y + 3.6)}z`, zari) + dot(x + length + 4, y, 1.3, zari) + dot(x + length + 8.5, y, 0.8, zari);
  });

  const full = (zari) => line(0, 88, silk) + line(0, 4, zari) + line(6, 1, zari) + beads(12, 2.6, zari) + line(17, 1, zari) + line(19.5, 2.4, zari)
    + at(46, 20, 0.86, 90, mango(silk, zari, ivory)) + at(46, 56, 1, 0, chakra(silk, zari))
    + at(66, 56, 0.5, 90, path(petal(12, 5), zari)) + at(26, 56, 0.5, -90, path(petal(12, 5), zari))
    + line(69.5, 2.4, zari) + line(74, 1, zari) + each(9, (i) => path(lozenge(79.1, i * 8 + 4, 3.6, 4), i % 2 ? ivory : zari)) + line(83.5, 1, zari) + line(86, 2.6, zari)
    + temple(88.4, 25, zari);
  // Too fine a pattern turns to noise, so a narrow border has less in it.
  const slim = (zari) => line(0, 24, silk) + line(0, 2.5, zari) + beads(7, 2.2, zari) + line(11.5, 1.2, zari)
    + each(6, (i) => at(17, 6 + i * 12, 0.62, 90, flower(8, 7, 2, zari, silk))) + line(22, 3, zari) + temple(25, 15, zari);

  return {
    border: (width) => (width < 60 ? repeat(50, H, n(width / 50), slim) : repeat(124, H, width / 124, full)),
    buti: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="-18 -18 36 36" aria-hidden="true">${flower(8, 17, 6, dye("marigold"), silk)}${flower(8, 13, 4, silk, silk)}${flower(8, 7, 2.2, dye("marigold"), ivory)}</svg>`,
  };
}

// Members' silk, the thread on it, a second thread, and the ink for initials.
const PEOPLE = [
  ["rani", "marigold", "ivory", "ivory"],
  ["peacock", "marigold", "ivory", "ivory"],
  ["marigold", "rani", "ivory", "rani"],
  ["sindoor", "marigold", "ivory", "ivory"],
  ["rani", "ivory", "marigold", "ivory"],
  ["ivory", "peacock", "marigold", "peacock"],
];

/** Random numbers in [0, 1) seeded by text (FNV-1a, then mulberry32). */
function seeded(text) {
  let h = 0x811c9dc5;
  for (const b of new TextEncoder().encode(String(text))) h = Math.imul(h ^ b, 0x01000193);
  return () => {
    h = (h + 0x6d2b79f5) | 0;
    let t = Math.imul(h ^ (h >>> 15), 1 | h);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/**
 * A member's own cloth, the same in every issue: `band()`, a trim that repeats
 * sideways, and `crest`, a medallion with a plain middle for their initial,
 * which is drawn in `ink`. `tone` is the colour that stands for them.
 * @param {number} id
 */
export function person(id) {
  const rnd = seeded(`person ${id}`), pick = (list) => list[Math.floor(rnd() * list.length)];
  const [silkName, threadName, secondName, inkName] = PEOPLE[id % PEOPLE.length];
  const silk = dye(silkName), thread = dye(threadName), second = dye(secondName);

  const main = pick([
    at(14, 11, 0.32, 90, mango(silk, thread, second)),
    at(14, 11, 0.5, 0, chakra(silk, thread)),
    at(14, 11, 0.62, 0, flower(8, 10, 3, thread, second)),
    at(14, 11, 0.62, 45, flower(4, 10.5, 5, thread, silk)) + at(14, 11, 0.62, 0, flower(4, 10, 2.2, second, silk)),
  ]);
  const between = pick([
    path(lozenge(0, 11, 3, 4.6), second) + path(lozenge(28, 11, 3, 4.6), second),
    each(2, (i) => dot(i * 28, 11, 2, second) + dot(i * 28, 6.6, 0.9, thread) + dot(i * 28, 15.4, 0.9, thread)),
    each(2, (i) => at(i * 28, 11, 0.5, 90, path(petal(9, 3.6), second)) + at(i * 28, 11, 0.5, -90, path(petal(9, 3.6), second))),
  ]);
  const band = `<rect width="28" height="22" style="fill:${silk}"/>`
    + [0, 3.4, 17.8, 20.2].map((y, i) => `<rect y="${y}" width="28" height="${i % 3 ? 0.8 : 1.8}" style="fill:${thread}"/>`).join("") + main + between;

  // A ring of petals round a disc, a circle of beads inside it.
  const petals = pick([8, 10, 12, 16]), wide = n((62 / petals) * pick([1, 1.25])), beads = pick([16, 20, 24]);
  const crest = each(petals, (i) => `<g transform="rotate(${n((i * 360) / petals)})">${path(petal(24, wide), thread)}${path(petal(21.6, n(wide * 0.62)), silk)}</g>`)
    + dot(0, 0, 18.6, thread) + dot(0, 0, 17.2, silk)
    + each(beads, (i) => { const a = (i * 2 * Math.PI) / beads; return dot(14.9 * Math.cos(a), 14.9 * Math.sin(a), 0.95, second); });

  return {
    ink: dye(inkName),
    tone: silkName === "ivory" ? thread : silk,
    band: () => repeat(28, 22, 1, () => band),
    crest: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="-24 -24 48 48" aria-hidden="true">${crest}</svg>`,
  };
}

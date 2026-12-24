// Woven borders and medallions, drawn thread by thread from a seed: the same
// seed always gives the same cloth. Colours are the fabric's own variables,
// so everything re-dyes with its circle.

const DYES = {
  rani: "var(--rani)", marigold: "var(--marigold)", peacock: "var(--peacock)",
  ivory: "var(--ivory)", sindoor: "var(--sindoor)",
};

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
 * Makes motifs: ringed shapes, mirrored both ways. Called with the thread it
 * lies on, a motif is a function of u and v in [-1, 1] that gives a thread
 * number, or -1 outside it. `across` is how many threads wide it will be
 * woven, since small ones have to stay simple.
 */
const motifs = (rnd) => (on, rings, across = 40) => {
  const pick = (list) => list[Math.floor(rnd() * list.length)];
  rings ??= 3 + Math.floor(rnd() * 3);
  if (across < 22) rings = Math.min(rings, across < 13 ? 2 : 3);
  const petals = pick([2, 2, 3, 4, 4, 6]), depth = pick([0, 0.2, 0.34, 0.46]);
  const diamond = pick([1, 1, 0.7, 0.4]), turn = pick([0, Math.PI / petals]);
  const cuts = [1];
  while (cuts.length < rings) cuts.push(cuts.at(-1) - (0.12 + rnd() * 0.2));
  // Neighbouring rings never share a thread, and the outer one reads on the ground.
  const dyes = [];
  cuts.forEach(() => {
    const last = dyes.length ? dyes.at(-1) : on;
    dyes.push(pick([1, 2, 1, 2, 3, 4, 0].filter((t) => t !== last && !(dyes.length === 0 && t > 2))));
  });
  const eye = rnd() < 0.6;
  return (u, v) => {
    const a = Math.abs(u), b = Math.abs(v), round = Math.hypot(a, b);
    const shape = diamond * (a + b) + (1 - diamond) * Math.max(a, b, 0.72 * (a + b));
    const wave = 1 - depth * (0.5 - 0.5 * Math.cos(petals * 2 * Math.atan2(b, a) + turn * petals * 2));
    const d = (depth ? 0.45 * shape + 0.55 * round : shape) / wave;
    if (d > 1) return -1;
    if (eye && d < 0.12) return dyes[0];
    let ring = 0;
    while (ring + 1 < cuts.length && d <= cuts[ring + 1]) ring++;
    return dyes[ring];
  };
};

/** Runs of the same thread as one path per thread, ground left out. */
function paths(grid, W, H, dyes) {
  const runs = ["", "", "", "", ""];
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W;) {
      const t = grid(x, y), from = x;
      while (x < W && grid(x, y) === t) x++;
      if (t >= 0) runs[t] += `M${from} ${y}h${x - from}v1h${from - x}z`;
    }
  }
  return runs.map((p, t) => p && `<path d="${p}" style="fill:${DYES[dyes[t]]}"/>`).join("");
}

// Grounds for page sides, in the order questions go through them.
const SIDES = [
  ["rani", "marigold", "ivory", "peacock", "sindoor"],
  ["peacock", "marigold", "ivory", "sindoor", "rani"],
  ["marigold", "rani", "ivory", "peacock", "sindoor"],
  ["sindoor", "marigold", "ivory", "rani", "peacock"],
];

/**
 * What decorates one question's page: `edge`, a border that repeats
 * downwards, and `buti`, a small motif for under its title. `turn` moves on
 * to the next cloth, so neighbouring questions never share one.
 * @param {{seed: string, turn?: number}} d
 */
export function sides({ seed, turn = 0 }) {
  const rnd = seeded(seed), motif = motifs(rnd);
  const pick = (list) => list[Math.floor(rnd() * list.length)];
  const dyes = SIDES[turn % SIDES.length], id = `s${turn}`;
  const W = 28, H = pick([20, 24, 24, 28]), mid = (v, p) => (((v % p) + p + p / 2) % p) - p / 2;

  // From the outer edge in: lines, a vine of motifs, lines, then temple teeth.
  const big = motif(0, undefined, 26), small = motif(0, 2, 7), teeth = pick([H / 2, H / 4]), tooth = pick([1, 3]); // not ivory, the page is
  const edge = (x, y) => {
    const dy = y - (H - 1) / 2;
    if (x === 0 || x === 2 || x === 20) return 1;
    if (x === 1) return y & 1 ? 2 : 0;
    if (x > 20) return Math.abs(mid(dy, teeth)) < (teeth / 2) * (1 - (x - 21) / 7) ? (x === 21 ? 1 : tooth) : x === 21 ? 0 : -1;
    const dx = x - 11.5;
    const t = big(dx / 8.2, dy / (H * 0.4));
    if (t >= 0) return t;
    const s = small((Math.abs(dx) - 5.5) / 2.6, mid(dy + H / 2, H) / 3);
    return s >= 0 ? s : 0;
  };

  // The buti lies on the ivory page, so it uses threads that read on it.
  const on = ["ivory", ...pick([["rani", "marigold", "peacock", "sindoor"], ["peacock", "marigold", "rani", "sindoor"], ["sindoor", "marigold", "peacock", "rani"]])];
  const N = 13, flower = motif(0, 3, 20);
  const at = (i) => (i - (N - 1) / 2) / (N / 2);
  const buti = paths((x, y) => { const t = flower(at(x), at(y)); return t === 0 ? -1 : t; }, N, N, on);
  return {
    // width is the border's, in CSS pixels.
    edge: (width) => {
      const k = width / W;
      return `<svg xmlns="http://www.w3.org/2000/svg" aria-hidden="true"><defs><pattern id="${id}" width="${width}" height="${H * k}" patternUnits="userSpaceOnUse"><g transform="scale(${k})" shape-rendering="crispEdges">${paths(edge, W, H, dyes)}</g></pattern></defs><rect width="100%" height="100%" fill="url(#${id})"/></svg>`;
    },
    buti: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${N} ${N}" shape-rendering="crispEdges" aria-hidden="true">${buti}</svg>`,
  };
}

// Cloths for people: more than the grounds of the sides, so a small circle
// rarely has two alike. The last entry is the ink that reads on the ground.
const PEOPLE = [
  ["rani", "marigold", "ivory", "peacock", "sindoor", "ivory"],
  ["peacock", "marigold", "ivory", "sindoor", "rani", "ivory"],
  ["marigold", "rani", "ivory", "peacock", "sindoor", "rani"],
  ["sindoor", "marigold", "ivory", "rani", "peacock", "ivory"],
  ["rani", "ivory", "sindoor", "marigold", "peacock", "ivory"],
  ["ivory", "peacock", "marigold", "sindoor", "rani", "peacock"],
];

/**
 * A member's own cloth, the same in every issue: `band`, a trim that repeats
 * sideways (give each one its own key, as a pattern in a hidden element does
 * not draw), and `crest`, a medallion with a plain middle for their initial,
 * which is drawn in `ink`. `tone` is the colour that stands for them.
 * @param {number} id
 */
export function person(id) {
  const rnd = seeded(`person ${id}`), motif = motifs(rnd);
  const pick = (list) => list[Math.floor(rnd() * list.length)];
  const [ink, dyes] = [PEOPLE[id % 6][5], PEOPLE[id % 6].slice(0, 5)];

  const H = 11, W = pick([14, 16, 18]), big = motif(0, 3, 12), small = motif(0, 2, 6);
  const band = paths((x, y) => {
    if (y === 0 || y === H - 1) return 1;
    const dx = x - (W - 1) / 2, dy = y - (H - 1) / 2;
    const t = big(dx / 4.6, dy / 4.6);
    return t >= 0 ? t : Math.max(0, small((Math.abs(dx) - W / 2) / 2.6, dy / 2.6));
  }, W, H, dyes);

  // Petals around a ring of beads around the plain middle.
  const pale = dyes[0] === "ivory", N = 27, petals = pick([4, 6, 8, 8, 10, 12]), depth = petals < 7 ? 0.2 : 0.14, beads = pick([12, 16, 20]);
  const crest = paths((x, y) => {
    const dx = (x - 13) / 13.4, dy = (y - 13) / 13.4, a = Math.atan2(dx, dy);
    const d = Math.hypot(dx, dy), rim = 1 - depth * (0.5 - 0.5 * Math.cos(petals * a));
    if (d > rim) return -1;
    // Ivory petals would vanish into the page, so that cloth starts a thread in.
    if (d > rim - 0.1) return pale ? 1 : 0;
    if (d > 0.74) return pale ? 2 : 1;
    if (d > 0.64) return Math.cos(beads * a) > 0 ? 2 : 0;
    return 0;
  }, N, N, dyes);

  return {
    ink: DYES[ink],
    tone: DYES[pale ? ink : dyes[0]],
    band: (key) => `<svg xmlns="http://www.w3.org/2000/svg" aria-hidden="true"><defs><pattern id="p${id}-${key}" width="${W * 2}" height="${H * 2}" patternUnits="userSpaceOnUse"><g transform="scale(2)" shape-rendering="crispEdges">${band}</g></pattern></defs><rect width="100%" height="100%" fill="url(#p${id}-${key})"/></svg>`,
    crest: `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${N} ${N}" shape-rendering="crispEdges" aria-hidden="true">${crest}</svg>`,
  };
}

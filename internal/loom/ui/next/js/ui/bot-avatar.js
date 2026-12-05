// Avatar d'un bot : une petite pièce tissée, comme sur un métier à tisser.
// Le motif vient d'une graine : chaque nouveau bot a le sien, et on peut en
// tirer un autre ou y poser une lettre. Monochrome, il suit le thème.
import { html } from '../core/lib.js';

// Générateur pseudo-aléatoire déterministe (mulberry32).
function rand(seed) {
  let a = (seed | 0) || 1;
  return () => {
    a = (a + 0x6D2B79F5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const N = 5; // fils de chaîne et de trame
const CELL = 40 / N;

// Pour chaque case : le fil du dessus (chaîne verticale ou trame horizontale).
// Une armure de base (toile, sergé, satin) puis quelques flottés au hasard.
export function weave(seed) {
  const r = rand(seed);
  const kind = Math.floor(r() * 3);
  const step = kind === 0 ? 1 : kind === 1 ? 2 : 3;
  const grid = [];
  for (let y = 0; y < N; y++) {
    const row = [];
    for (let x = 0; x < N; x++) {
      let up = kind === 0 ? (x + y) % 2 === 0 : (x + y * step) % (step + 1) === 0;
      if (r() < 0.18) up = !up;
      row.push(up);
    }
    grid.push(row);
  }
  // Deux fils ressortent un peu plus : ils donnent son caractère au motif.
  return { grid, warp: Math.floor(r() * N), weft: Math.floor(r() * N) };
}

export function BotAvatar({ seed = 1, glyph = '', size = 34, class: c, label }) {
  const { grid, warp, weft } = weave(seed);
  const cells = [];
  grid.forEach((row, y) => row.forEach((up, x) => {
    const strong = up ? x === warp : y === weft;
    const px = x * CELL, py = y * CELL, g = 1.1;
    cells.push(up
      ? html`<rect key=${x + '-' + y} x=${px + g} y=${py} width=${CELL - 2 * g} height=${CELL} rx="1.6" opacity=${strong ? 1 : 0.62} />`
      : html`<rect key=${x + '-' + y} x=${px} y=${py + g} width=${CELL} height=${CELL - 2 * g} rx="1.6" opacity=${strong ? 0.9 : 0.34} />`);
  }));
  const id = 'bav' + seed;
  return html`<span class=${'bot-ava ' + (c || '')} style=${`width:${size}px;height:${size}px`} role=${label ? 'img' : undefined} aria-label=${label} aria-hidden=${label ? undefined : 'true'}>
    <svg viewBox="0 0 40 40"><defs><clipPath id=${id}><circle cx="20" cy="20" r="20" /></clipPath></defs>
      <g clip-path=${`url(#${id})`} fill="currentColor">${cells}</g></svg>
    ${glyph && html`<b style=${`font-size:${Math.round(size * 0.42)}px`}>${glyph}</b>`}
  </span>`;
}

// Une nouvelle graine, pour « Tirer un autre motif ».
export const newSeed = () => 1 + Math.floor(Math.random() * 99999);

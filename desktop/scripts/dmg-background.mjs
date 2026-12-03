// Deterministic, dependency-free render of the install window's background from
// the layout and the app's canonical palette. It has no font, Electron,
// process, host or network API: the instruction is drawn from stroked letters.
import { deflateSync, constants } from 'node:zlib';
import { desktopBrand } from '../../web/src/desktop-brand.ts';
import { dmgLayout } from './dmg-layout.mjs';

export const backgroundScale = 2;
const { width: W, height: H } = dmgLayout.window;
const hex = value => [1, 3, 5].map(i => parseInt(value.slice(i, i + 2), 16));
const mix = (a, b, t) => a.map((v, i) => Math.round(v + (b[i] - v) * t));

export const palette = Object.freeze({
  paper: [251, 241, 224],
  indigo: hex(desktopBrand.background),
  sun: hex(desktopBrand.foreground),
});
// Finder draws icon names in black (light appearance) or white (dark
// appearance) whatever the background, so each name sits on a plate both read on.
// At 0.40 of the way from indigo to paper both black and white names exceed 4.5:1.
export const plateColor = mix(palette.indigo, palette.paper, 0.4);

const arc = (cx, cy, rx, ry, from, to, steps = 28) => Array.from({ length: steps + 1 }, (_, i) => {
  const angle = (from + (to - from) * i / steps) * Math.PI / 180;
  return [cx + rx * Math.cos(angle), cy + ry * Math.sin(angle)];
});

// Stroked letters on a unit grid: cap height 1, baseline at y=1, x-height .34.
const bowl = arc(.33, .67, .33, .33, 0, 360, 40);
const glyphs = {
  D: { width: .78, strokes: [[[0, 1], [0, 0], [.28, 0], ...arc(.28, .5, .5, .5, -90, 90), [0, 1]]] },
  r: { width: .4, strokes: [[[0, .34], [0, 1]], arc(.33, .67, .33, .33, 180, 268, 16)] },
  a: { width: .66, strokes: [bowl, [[.66, .34], [.66, 1]]] },
  g: { width: .66, strokes: [bowl, [[.66, .34], [.66, 1.12], ...arc(.33, 1.12, .33, .18, 0, 180, 20)]] },
  t: { width: .42, strokes: [[[.18, .1], [.18, .82], ...arc(.36, .82, .18, .18, 180, 90, 10)], [[0, .34], [.42, .34]]] },
  o: { width: .66, strokes: [bowl] },
  A: { width: 1, strokes: [[[0, 1], [.5, 0], [1, 1]], [[.2, .68], [.8, .68]]] },
  p: { width: .66, strokes: [bowl, [[0, .34], [0, 1.3]]] },
  l: { width: 0, strokes: [[[0, 0], [0, 1]]] },
  i: { width: 0, strokes: [[[0, .34], [0, 1]], [[0, .08], [0, .1]]] },
  c: { width: .6, strokes: [arc(.33, .67, .33, .33, 320, 40, 32)] },
  n: { width: .66, strokes: [[[0, .34], [0, 1]], [...arc(.33, .67, .33, .33, 180, 360, 24), [.66, 1]]] },
  s: { width: .58, strokes: [[...arc(.29, .51, .27, .17, 330, 90, 20), ...arc(.29, .85, .27, .17, 270, 510, 28)]] },
  ' ': { width: .3, strokes: [] },
};
const SPACING = .3;

export function headlineStrokes(text, { size, centerX, baseline }) {
  const advance = char => {
    if (!glyphs[char]) throw new Error(`No stroked glyph for ${JSON.stringify(char)}`);
    return glyphs[char].width + SPACING;
  };
  const total = [...text].reduce((sum, char) => sum + advance(char), -SPACING) * size;
  let x = centerX - total / 2;
  const strokes = [];
  for (const char of text) {
    for (const stroke of glyphs[char].strokes) strokes.push(stroke.map(([gx, gy]) => [x + gx * size, baseline - size + gy * size]));
    x += advance(char) * size;
  }
  return { strokes, left: centerX - total / 2, right: centerX + total / 2 };
}

// Segments are bucketed so each sample only measures nearby strokes.
function strokeCover(polylines, radius) {
  const buckets = new Map();
  const cell = 16;
  for (const line of polylines) {
    for (let i = 1; i < line.length || (line.length === 2 && i === 1); i++) {
      const [ax, ay] = line[i - 1], [bx, by] = line[i];
      for (let gy = Math.floor((Math.min(ay, by) - radius) / cell); gy <= Math.floor((Math.max(ay, by) + radius) / cell); gy++) {
        for (let gx = Math.floor((Math.min(ax, bx) - radius) / cell); gx <= Math.floor((Math.max(ax, bx) + radius) / cell); gx++) {
          const key = gy * 4096 + gx;
          if (!buckets.has(key)) buckets.set(key, []);
          buckets.get(key).push([ax, ay, bx, by]);
        }
      }
    }
  }
  const limit = radius * radius;
  return (x, y) => (buckets.get(Math.floor(y / cell) * 4096 + Math.floor(x / cell)) ?? []).some(([ax, ay, bx, by]) => {
    const dx = bx - ax, dy = by - ay;
    const t = Math.max(0, Math.min(1, ((x - ax) * dx + (y - ay) * dy) / (dx * dx + dy * dy || 1)));
    return (x - ax - t * dx) ** 2 + (y - ay - t * dy) ** 2 <= limit;
  });
}

const roundedBox = (cx, cy, width, height, radius) => (x, y) => {
  const dx = Math.max(Math.abs(x - cx) - (width / 2 - radius), 0), dy = Math.max(Math.abs(y - cy) - (height / 2 - radius), 0);
  return dx * dx + dy * dy <= radius * radius;
};

// Where Finder draws an icon's name, relative to the icon's centre.
export const namePlate = Object.freeze({ width: 132, height: 26, centerOffset: dmgLayout.iconSize / 2 + 15 });

export function backgroundShapes() {
  const { app, applications, headline } = dmgLayout;
  const text = headlineStrokes(headline, { size: 30, centerX: W / 2, baseline: 96 });
  const arrowY = app.y, arrowFrom = app.x + 96, arrowTo = applications.x - 96;
  const shapes = [{ color: palette.paper, covers: () => true }];

  // Woven corner patches: plaid weave top left, concentric ribbons bottom left
  // and top right, plaid weave bottom right. Decoration only.
  const plaid = (corner, size) => (x, y) => {
    const dx = corner === 'tl' ? x : W - x, dy = corner === 'tl' ? y : H - y;
    return dx + dy < size;
  };
  const cell = (x, y) => {
    const i = Math.floor(x / 11), j = Math.floor(y / 11);
    return (i + j) % 2 === 0 ? palette.indigo : (i % 3 === 0 ? palette.sun : palette.paper);
  };
  for (const corner of ['tl', 'br']) {
    const inside = plaid(corner, 118);
    shapes.push({ color: undefined, covers: inside, paint: (x, y) => cell(corner === 'tl' ? x : W - x, corner === 'tl' ? y : H - y) });
  }
  const rings = (cx, cy) => [[62, 9, palette.sun], [78, 9, palette.indigo], [94, 9, palette.sun]].map(([radius, width, color]) => ({
    color, covers: (x, y) => Math.abs(Math.hypot(x - cx, y - cy) - radius) <= width / 2,
  }));
  shapes.push(...rings(W, 0), ...rings(0, H));

  for (const item of [app, applications]) {
    shapes.push({ color: plateColor, covers: roundedBox(item.x, item.y + namePlate.centerOffset, namePlate.width, namePlate.height, namePlate.height / 2) });
  }
  shapes.push({ color: palette.indigo, covers: strokeCover(text.strokes, 2.8) });
  const arrow = [[[arrowFrom, arrowY], [arrowTo, arrowY]], [[arrowTo - 18, arrowY - 18], [arrowTo, arrowY], [arrowTo - 18, arrowY + 18]]];
  shapes.push({ color: palette.indigo, covers: strokeCover(arrow, 3.6) });
  return shapes;
}

function crc32(bytes) {
  let crc = 0xffffffff;
  for (const byte of bytes) {
    crc ^= byte;
    for (let bit = 0; bit < 8; bit++) crc = (crc >>> 1) ^ ((crc & 1) ? 0xedb88320 : 0);
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function chunk(type, data) {
  const body = Buffer.concat([Buffer.from(type), data]);
  const length = Buffer.alloc(4), crc = Buffer.alloc(4);
  length.writeUInt32BE(data.length); crc.writeUInt32BE(crc32(body));
  return Buffer.concat([length, body, crc]);
}

// An opaque RGB PNG, W*scale by H*scale pixels, marked 144 dpi so Finder
// shows it at W by H points on every display.
export function backgroundPNG() {
  const shapes = backgroundShapes();
  const width = W * backgroundScale, height = H * backgroundScale;
  const scan = Buffer.alloc((width * 3 + 1) * height);
  for (let py = 0; py < height; py++) {
    for (let px = 0; px < width; px++) {
      const sums = [0, 0, 0];
      for (const sy of [.25, .75]) for (const sx of [.25, .75]) {
        const x = (px + sx) / backgroundScale, y = (py + sy) / backgroundScale;
        let color;
        for (const shape of shapes) if (shape.covers(x, y)) color = shape.paint ? shape.paint(x, y) : shape.color;
        for (let c = 0; c < 3; c++) sums[c] += color[c];
      }
      const offset = py * (width * 3 + 1) + 1 + px * 3;
      for (let c = 0; c < 3; c++) scan[offset + c] = Math.round(sums[c] / 4);
    }
  }
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width); header.writeUInt32BE(height, 4); header[8] = 8; header[9] = 2;
  const density = Buffer.alloc(9);
  density.writeUInt32BE(5669); density.writeUInt32BE(5669, 4); density[8] = 1; // 144 dpi in pixels per metre
  return Buffer.concat([Buffer.from('89504e470d0a1a0a', 'hex'), chunk('IHDR', header), chunk('pHYs', density),
    chunk('IDAT', deflateSync(scan, { level: 9, strategy: constants.Z_FIXED })), chunk('IEND', Buffer.alloc(0))]);
}

// Deterministic, dependency-free icon export from the window's vector mark.
// This has no Electron, process-launch, host-configuration or network API.
import { deflateSync, constants } from 'node:zlib';
import { writeFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';
import { desktopBrand, desktopKnotLayers } from '../../web/src/desktop-brand.ts';

const colors = new Map([desktopBrand.background, desktopBrand.foreground].map(hex => [hex, [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16))]));
const sizes = [['icp4', 16], ['icp5', 32], ['icp6', 64], ['ic07', 128], ['ic08', 256], ['ic09', 512], ['ic10', 1024]];

function segments(path) {
  const tokens = path.match(/[MLCZ]|\d+/gu);
  const lines = [];
  let x = 0, y = 0, startX = 0, startY = 0, i = 0;
  const line = (nx, ny) => { lines.push([x, y, nx, ny]); x = nx; y = ny; };
  const number = () => {
    const value = Number(tokens[i++]);
    if (!Number.isFinite(value)) throw new Error('Invalid owned vector geometry');
    return value;
  };
  while (i < tokens.length) {
    switch (tokens[i++]) {
      case 'M': x = startX = number(); y = startY = number(); break;
      case 'L': line(number(), number()); break;
      case 'C': {
        const ax = x, ay = y, bx = number(), by = number(), cx = number(), cy = number(), dx = number(), dy = number();
        for (let n = 1; n <= 32; n++) {
          const t = n / 32, u = 1 - t;
          line(u ** 3 * ax + 3 * u ** 2 * t * bx + 3 * u * t ** 2 * cx + t ** 3 * dx,
            u ** 3 * ay + 3 * u ** 2 * t * by + 3 * u * t ** 2 * cy + t ** 3 * dy);
        }
        break;
      }
      case 'Z': line(startX, startY); break;
      default: throw new Error('Unsupported owned vector command');
    }
  }
  return lines;
}

// Spatial buckets bound each pixel's distance checks to nearby vector pieces.
const layers = desktopKnotLayers.map(layer => {
  const radius = layer.width / 2;
  const buckets = new Map();
  for (const s of segments(desktopBrand.paths[layer.path])) {
    for (let y = Math.floor((Math.min(s[1], s[3]) - radius) / 8); y <= Math.floor((Math.max(s[1], s[3]) + radius) / 8); y++) {
      for (let x = Math.floor((Math.min(s[0], s[2]) - radius) / 8); x <= Math.floor((Math.max(s[0], s[2]) + radius) / 8); x++) {
        const key = y * 16 + x;
        if (!buckets.has(key)) buckets.set(key, []);
        buckets.get(key).push(s);
      }
    }
  }
  return { buckets, radius: radius ** 2, color: colors.get(layer.color) };
});

function pixel(x, y) {
  if (x < 2 || y < 2 || x > 98 || y > 98 || Math.max(24 - x, x - 76, 0) ** 2 + Math.max(24 - y, y - 76, 0) ** 2 > 22 ** 2) return undefined;
  let color = colors.get(desktopBrand.background);
  const key = Math.floor(y / 8) * 16 + Math.floor(x / 8);
  for (const layer of layers) {
    if (layer.buckets.get(key)?.some(([ax, ay, bx, by]) => {
      const dx = bx - ax, dy = by - ay;
      const t = Math.max(0, Math.min(1, ((x - ax) * dx + (y - ay) * dy) / (dx * dx + dy * dy || 1)));
      return (x - ax - t * dx) ** 2 + (y - ay - t * dy) ** 2 <= layer.radius;
    })) color = layer.color;
  }
  return color;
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

export function iconPNG(size) {
  if (!sizes.some(([, n]) => n === size)) throw new Error('Unsupported icon size');
  const scan = Buffer.alloc((size * 4 + 1) * size);
  for (let y = 0; y < size; y++) {
    for (let x = 0; x < size; x++) {
      const sums = [0, 0, 0];
      let count = 0;
      for (const sy of [.25, .75]) for (const sx of [.25, .75]) {
        const color = pixel((x + sx) * 100 / size, (y + sy) * 100 / size);
        if (color) { count++; for (let c = 0; c < 3; c++) sums[c] += color[c]; }
      }
      const offset = y * (size * 4 + 1) + 1 + x * 4;
      for (let c = 0; c < 3; c++) scan[offset + c] = count ? Math.round(sums[c] / count) : 0;
      scan[offset + 3] = Math.round(count * 255 / 4);
    }
  }
  const header = Buffer.alloc(13);
  header.writeUInt32BE(size); header.writeUInt32BE(size, 4); header[8] = 8; header[9] = 6;
  return Buffer.concat([Buffer.from('89504e470d0a1a0a', 'hex'), chunk('IHDR', header),
    chunk('IDAT', deflateSync(scan, { level: 9, strategy: constants.Z_FIXED })), chunk('IEND', Buffer.alloc(0))]);
}

export function desktopIcon() {
  const chunks = sizes.map(([type, size]) => {
    const png = iconPNG(size), header = Buffer.alloc(8);
    header.write(type); header.writeUInt32BE(png.length + 8, 4);
    return Buffer.concat([header, png]);
  });
  const header = Buffer.alloc(8);
  header.write('icns'); header.writeUInt32BE(8 + chunks.reduce((n, b) => n + b.length, 0), 4);
  return Buffer.concat([header, ...chunks]);
}

if (process.argv[1] && pathToFileURL(process.argv[1]).href === import.meta.url) {
  if (process.argv.length !== 4 || process.argv[2] !== '--write') throw new Error('Use --write with one new output file');
  await writeFile(process.argv[3], desktopIcon(), { flag: 'wx' });
}

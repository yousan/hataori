// Copy buttons, the film's reduced-motion rule, and the cloth: one weft row per merged pull request.
document.querySelectorAll('.cmd button').forEach((b) => b.addEventListener('click', async () => {
  const code = b.parentElement.querySelector('code');
  try { await navigator.clipboard.writeText(code.textContent); const was = b.textContent; b.textContent = b.dataset.done; setTimeout(() => { b.textContent = was; }, 1600); }
  catch { getSelection().selectAllChildren(code); }
}));
const still = matchMedia('(prefers-reduced-motion: reduce)').matches;
const film = document.querySelector('.film video');
if (film && still) { film.autoplay = false; film.pause(); }

const box = document.querySelector('.cloth'), cv = box && box.querySelector('canvas'), tip = box && box.querySelector('.tip');
if (cv) fetch('/hataori/cloth.json').then((r) => r.json()).then((rows) => {
  const COL = [[138, 147, 165], [238, 107, 77], [234, 176, 74]], per = [0, 0, 0, 0, 0, 0];
  const at = rows.map((r) => per[r[0]]++), max = Math.max(...per), g = cv.getContext('2d');
  let W, H, gap, bw, rh, last = 0;
  const draw = (p) => {
    last = p;
    const d = Math.min(2, devicePixelRatio || 1); W = cv.clientWidth; H = cv.clientHeight;
    cv.width = W * d; cv.height = H * d; g.scale(d, d);
    gap = W * 0.015; bw = (W - gap * 5) / 6; rh = H / max;
    const cols = Math.max(8, Math.round(bw / 7)), cw = bw / cols;
    for (let b = 0; b < 6; b++) { g.fillStyle = '#16294a'; g.fillRect(b * (bw + gap), 0, bw, H); g.fillStyle = '#22406f'; for (let c = 0; c < cols; c++) g.fillRect(b * (bw + gap) + (c + 0.3) * cw, 0, cw * 0.4, H); }
    const n = rows.length * p;
    for (let i = 0; i < Math.min(rows.length, Math.ceil(n)); i++) {
      const [b, a, s] = rows[i], part = Math.min(1, n - i), y = H - (at[i] + 1) * rh, k = COL[a];
      for (let c = 0; c < cols * part; c++) { const m = (c + at[i]) % (s + 1) ? 1 : 0.42; g.fillStyle = `rgb(${k[0] * m | 0},${k[1] * m | 0},${k[2] * m | 0})`; g.fillRect(b * (bw + gap) + c * cw, y, cw + 0.4, Math.max(1, rh * 0.86)); }
    }
  };
  const find = (e) => { const r = cv.getBoundingClientRect(), x = e.clientX - r.left, b = Math.floor(x / (bw + gap)), k = Math.floor((H - (e.clientY - r.top)) / rh); return x - b * (bw + gap) > bw ? -1 : rows.findIndex((q, i) => q[0] === b && at[i] === k); };
  cv.addEventListener('pointermove', (e) => { const i = find(e); tip.hidden = i < 0; if (i >= 0) { const r = cv.getBoundingClientRect(); tip.textContent = `#${rows[i][3]} · ${box.dataset.agents.split('|')[rows[i][1]]}`; tip.style.left = Math.min(W - 110, Math.max(110, e.clientX - r.left)) + 'px'; tip.style.top = Math.max(46, e.clientY - r.top) + 'px'; } });
  cv.addEventListener('pointerleave', () => { tip.hidden = true; });
  cv.addEventListener('click', (e) => { const i = find(e); if (i >= 0) open(`https://github.com/yousan/hataori/pull/${rows[i][3]}`, '_blank', 'noopener'); });
  addEventListener('resize', () => draw(last));
  if (still) return draw(1);
  draw(0);
  new IntersectionObserver((es, o) => { if (!es[0].isIntersecting) return; o.disconnect(); const t0 = performance.now(); const step = (t) => { const q = Math.min(1, (t - t0) / 2600); draw(1 - (1 - q) ** 3); if (q < 1) requestAnimationFrame(step); }; requestAnimationFrame(step); }, { threshold: 0.3 }).observe(cv);
});

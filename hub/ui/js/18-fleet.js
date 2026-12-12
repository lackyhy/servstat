// ---------- общие графики парка ----------
function fDT(ms){ const d = new Date(ms), p = n => String(n).padStart(2, '0'); return `${p(d.getDate())}.${p(d.getMonth() + 1)} ${p(d.getHours())}:${p(d.getMinutes())}` }
const FL_COLORS = ['#5aa9ff', '#45c08a', '#f0a04b', '#c678dd', '#f05a5a', '#56b6c2', '#e5c07b', '#98c379', '#ff7eb6', '#8be9fd', '#d19a66', '#a9b1d6'];
const FL_FMT = {
  net: v => fBit(v), rx: v => fBit(v), tx: v => fBit(v),
  cpu: v => v.toFixed(v < 10 ? 1 : 0) + '%', mem: v => v.toFixed(0) + '%', disk: v => v.toFixed(0) + '%', load: v => v.toFixed(2),
};
S.fl = {metric: store.get('flMetric', 'net'), range: store.get('flRange', '24h'), mode: store.get('flMode', 'lines'), hide: new Set(store.get('flHide', [])), zoom: null, data: null};
const flColor = (id) => { const ids = (S.fleet?.servers || []).map(s => s.id); return FL_COLORS[Math.max(0, ids.indexOf(id)) % FL_COLORS.length] };
function flSeg(sel, v){ $$(sel + ' button').forEach(b => b.classList.toggle('on', b.dataset.v === v)) }
async function fleetLoad(){
  const F = S.fl;
  flSeg('#fl-metric', F.metric); flSeg('#fl-range', F.zoom ? '' : F.range); flSeg('#fl-mode', F.mode);
  $('#fl-mode').style.display = ['net', 'rx', 'tx'].includes(F.metric) ? '' : 'none';
  const q = F.zoom ? `from=${Math.round(F.zoom[0])}&to=${Math.round(F.zoom[1])}` : `range=${F.range}`;
  try {
    const [m, mo] = await Promise.all([api(`/api/metrics?metric=${F.metric}&${q}`), F.months ? Promise.resolve(F.months) : api('/api/traffic/monthly')]);
    F.data = m; F.months = mo;
    fleetRender();
  } catch (e) { toast(e.message, true) }
}
function fleetRender(){
  const F = S.fl, m = F.data; if (!m) return;
  const vis = m.series.filter(s => !F.hide.has(s.id) && s.points.length);
  // легенда
  $('#fl-legend').innerHTML = m.series.map(s => `<span class="${F.hide.has(s.id) ? 'off' : ''}" data-flhide="${s.id}"><i style="background:${flColor(s.id)}"></i>${esc(s.name)}${s.points.length ? '' : ' <span class="dim">нет данных</span>'}</span>`).join('');
  // масштаб
  $('#fl-zoom').classList.toggle('on', !!F.zoom);
  if (F.zoom) $('#fl-zoom-r').textContent = `${fDT(F.zoom[0])} – ${fDT(F.zoom[1])}`;
  const stack = F.mode === 'stack' && ['net', 'rx', 'tx'].includes(F.metric);
  flDraw($('#fl-chart'), vis, m.from, m.to, FL_FMT[F.metric], stack);
  const first = Math.min(...m.series.filter(s => s.points.length).map(s => s.points[0][0]));
  $('#fl-note').textContent = isFinite(first) && first > m.from + (m.to - m.from) * .1 ? `хаб копит историю с ${fDT(first)} (плюс то, что агенты накопили до этого — подтягивается при подключении)` : '';
  // сравнение за период
  const rows = m.series.filter(s => s.points.length).map(s => {
    const v = s.points.map(p => p[1]), avg = v.reduce((a, b) => a + b, 0) / v.length, mx = Math.max(...v);
    const sorted = [...v].sort((a, b) => a - b), p95 = sorted[Math.floor(sorted.length * .95)] ?? mx;
    return {s, avg, mx, p95};
  }).sort((a, b) => b.avg - a.avg);
  const f = FL_FMT[F.metric];
  $('#fl-cmp').innerHTML = rows.length ? `<table><thead><tr><th>Сервер</th><th class="n">среднее</th><th class="n">95%</th><th class="n">пик</th><th style="width:35%"></th></tr></thead><tbody>${rows.map(r => `<tr class="click" onclick="location.hash='#/s/${r.s.id}'"><td><i style="display:inline-block;width:8px;height:8px;border-radius:2px;background:${flColor(r.s.id)};margin-right:6px"></i>${esc(r.s.name)}</td><td class="n">${f(r.avg)}</td><td class="n mute">${f(r.p95)}</td><td class="n mute">${f(r.mx)}</td><td><div style="height:6px;background:var(--panel2);border-radius:3px"><div style="height:100%;width:${(r.avg / (rows[0].avg || 1) * 100).toFixed(1)}%;background:${flColor(r.s.id)};border-radius:3px"></div></div></td></tr>`).join('')}</tbody></table>` : '<div class="empty">нет данных за период</div>';
  // по месяцам
  const mo = F.months; if (mo){
    const months = mo.months.slice(-6), tot = months.map(k => mo.servers.reduce((a, s) => a + ((s.months[k] || [0, 0])[0] + (s.months[k] || [0, 0])[1]), 0));
    const mname = k => new Date(k + '-01T00:00:00').toLocaleDateString('ru-RU', {month: 'short', year: '2-digit'});
    $('#fl-months').innerHTML = months.length ? `<table><thead><tr><th>Сервер</th>${months.map(k => `<th class="n">${mname(k)}</th>`).join('')}</tr></thead><tbody>
      ${mo.servers.filter(s => months.some(k => s.months[k])).map(s => `<tr><td>${esc(s.name)}</td>${months.map(k => { const v = s.months[k]; return `<td class="n" title="${v ? `↓ ${fGB(v[0])} · ↑ ${fGB(v[1])}` : ''}">${v ? fGB(v[0] + v[1]) : '<span class="dim">—</span>'}</td>` }).join('')}</tr>`).join('')}
      <tr><td><b>Всего</b></td>${tot.map(v => `<td class="n"><b>${fGB(v)}</b></td>`).join('')}</tr></tbody></table>` : '<div class="empty">данных о трафике ещё нет</div>';
  }
}
// многолинейный график; stack — сумма стопкой
function flDraw(el, series, t0, t1, fmt, stack){
  const cv = el.querySelector('canvas'), dpr = devicePixelRatio || 1, w = el.clientWidth, h = el.clientHeight;
  if (!w) return;
  cv.width = w * dpr; cv.height = h * dpr;
  const g = cv.getContext('2d'); g.setTransform(dpr, 0, 0, dpr, 0, 0); g.clearRect(0, 0, w, h);
  const cs = getComputedStyle(document.documentElement), col = v => cs.getPropertyValue(v).trim();
  // обычный шаг данных у каждого сервера: разрыв — больше 4 шагов (по нему же подсказка и точки)
  for (const s of series){ const st = s.points.slice(1).map((p, i) => p[0] - s.points[i][0]).sort((a, b) => a - b); s._gap = (st[st.length >> 1] || 6e4) * 4 }
  // для стопки значения серверов приводим к общей сетке времени
  let grid = null;
  if (stack && series.length){
    const N = 300, step = (t1 - t0) / N;
    grid = series.map(s => { const a = new Array(N).fill(null); s.points.forEach(([t, v]) => { const i = Math.min(N - 1, Math.floor((t - t0) / step)); if (i >= 0) a[i] = a[i] == null ? v : Math.max(a[i], v) }); return a });
    const acc = new Array(N).fill(0);
    grid = grid.map(a => a.map((v, i) => (acc[i] += v || 0)));
    grid.step = step; grid.N = N;
  }
  let mx = 0;
  if (grid) grid.forEach(a => a.forEach(v => { if (v > mx) mx = v })); else series.forEach(s => s.points.forEach(p => { if (p[1] > mx) mx = p[1] }));
  mx = mx * 1.12 || 1;
  g.font = '10px ' + col('--mono');
  let lw = 0; for (let i = 0; i <= 4; i++) lw = Math.max(lw, g.measureText(fmt(mx * i / 4)).width);
  const P = {l: Math.ceil(lw) + 12, r: 8, t: 8, b: 22};
  const X = t => P.l + (t - t0) / (t1 - t0) * (w - P.l - P.r), Y = v => h - P.b - Math.min(v, mx) / mx * (h - P.t - P.b);
  g.fillStyle = col('--dim'); g.strokeStyle = col('--line'); g.lineWidth = 1;
  for (let i = 0; i <= 4; i++){ const v = mx * i / 4, y = Math.round(Y(v)) + .5; g.beginPath(); g.moveTo(P.l, y); g.lineTo(w - P.r, y); g.stroke(); g.textAlign = 'right'; g.fillText(fmt(v), P.l - 6, y + 3) }
  const span = t1 - t0, tf = span <= 864e5 ? (t => new Date(t).toLocaleTimeString('ru-RU', {hour: '2-digit', minute: '2-digit'})) : fDT;
  g.textAlign = 'left'; g.fillText(tf(t0), P.l, h - 6); g.textAlign = 'right'; g.fillText(tf(t1), w - P.r, h - 6); g.textAlign = 'center'; g.fillText(tf(t0 + span / 2), P.l + (w - P.l - P.r) / 2, h - 6);
  g.save(); g.beginPath(); g.rect(P.l, 0, w - P.l - P.r, h); g.clip();
  if (grid){
    for (let k = grid.length - 1; k >= 0; k--){
      const a = grid[k], b = k ? grid[k - 1] : null, c = flColor(series[k].id);
      g.beginPath(); a.forEach((v, i) => { const x = X(t0 + (i + .5) * grid.step); i ? g.lineTo(x, Y(v)) : g.moveTo(x, Y(v)) });
      for (let i = a.length - 1; i >= 0; i--) g.lineTo(X(t0 + (i + .5) * grid.step), Y(b ? b[i] : 0));
      g.closePath(); g.globalAlpha = .55; g.fillStyle = c; g.fill(); g.globalAlpha = 1;
    }
  } else {
    for (const s of series){
      const c = flColor(s.id), steps = s.points.slice(1).map((p, i) => p[0] - s.points[i][0]).sort((a, b) => a - b), gap = (steps[steps.length >> 1] || 6e4) * 4;
      s._gap = gap;
      g.beginPath(); s.points.forEach(([t, v], i) => { const x = X(t), y = Y(v); if (i && t - s.points[i - 1][0] > gap) g.moveTo(x, y); else i ? g.lineTo(x, y) : g.moveTo(x, y) });
      g.strokeStyle = c; g.lineWidth = 1.5; g.stroke();
    }
  }
  g.restore();
  el._fl = {series, t0, t1, X, Y, P, w, fmt, grid};
}
(() => {
  const el = $('#fl-chart'); let drag = null;
  const tAt = e => { const c = el._fl, r = el.getBoundingClientRect(); return c.t0 + (e.clientX - r.left - c.P.l) / (c.w - c.P.l - c.P.r) * (c.t1 - c.t0) };
  el.addEventListener('mousemove', e => {
    const c = el._fl; if (!c || !c.series.length) return;
    const r = el.getBoundingClientRect(), x = e.clientX - r.left, t = tAt(e), xh = el.querySelector('.xh'), tip = el.querySelector('.tip');
    if (drag){ const sel = el.querySelector('.sel'); drag.x1 = x; drag.t1 = t; sel.style.display = 'block'; sel.style.left = Math.min(drag.x0, x) + 'px'; sel.style.width = Math.abs(x - drag.x0) + 'px' }
    const vals = c.series.map((s, k) => { let best = null, bd = Infinity; for (const p of s.points){ const d = Math.abs(p[0] - t); if (d < bd){ bd = d; best = p } } return {s, k, p: best, v: best && bd <= Math.max((c.t1 - c.t0) / 200, (s._gap || 0) / 2) ? best[1] : null} }).filter(x => x.v != null).sort((a, b) => b.v - a.v);
    const dots = el.querySelector('.chdots') || el.insertBefore(Object.assign(document.createElement('div'), {className: 'chdots'}), el.querySelector('.tip'));
    if (!vals.length){ xh.style.display = tip.style.display = 'none'; dots.innerHTML = ''; return }
    // точки на линиях ровно под курсором — значение между соседними точками данных, едут вместе с мышью
    // (в «сумме» — по верхнему краю своей полосы)
    dots.innerHTML = x < c.P.l || x > c.w - c.P.r ? '' : c.series.map((s, k) => {
      const v = c.grid ? flLerpGrid(c.grid[k], (t - c.t0) / c.grid.step - .5) : flLerp(s.points, t, s._gap || Infinity);
      return v == null ? '' : `<i style="left:${x}px;top:${c.Y(v)}px;background:${flColor(s.id)}"></i>`;
    }).join('');
    xh.style.display = tip.style.display = 'block'; xh.style.left = x + 'px';
    const sum = vals.reduce((a, x) => a + x.v, 0), net = ['net', 'rx', 'tx'].includes(S.fl.metric);
    tip.innerHTML = `<div class="mute">${fDT(t)}</div>` + vals.slice(0, 14).map(x => `<div><span style="color:${flColor(x.s.id)}">●</span> ${esc(x.s.name)}: ${c.fmt(x.v)}</div>`).join('') + (net && vals.length > 1 ? `<div style="border-top:1px solid var(--line2);margin-top:3px;padding-top:3px">всего: ${c.fmt(sum)}</div>` : '');
    const tw = tip.offsetWidth; tip.style.left = (x + 14 + tw > r.width ? x - tw - 14 : x + 14) + 'px'; tip.style.top = '10px';
  });
  el.addEventListener('mouseleave', () => { if (!drag){ el.querySelector('.xh').style.display = el.querySelector('.tip').style.display = 'none'; const d = el.querySelector('.chdots'); if (d) d.innerHTML = '' } });
  el.addEventListener('mousedown', e => {
    if (e.button !== 0 || !el._fl) return; e.preventDefault();
    const r = el.getBoundingClientRect(); drag = {x0: e.clientX - r.left, t0: tAt(e), x1: e.clientX - r.left, t1: tAt(e)};
    const up = () => { document.removeEventListener('mouseup', up); const d = drag; drag = null; el.querySelector('.sel').style.display = 'none';
      if (!d || Math.abs(d.x1 - d.x0) < 8) return;
      const a = Math.max(el._fl.t0, Math.min(d.t0, d.t1)), b = Math.min(el._fl.t1, Math.max(d.t0, d.t1));
      if (b - a >= 60e3){ S.fl.zoom = [a, b]; fleetLoad() } };
    document.addEventListener('mouseup', up);
  });
  el.addEventListener('dblclick', () => { if (S.fl.zoom){ S.fl.zoom = null; fleetLoad() } });
})();
for (const [sel, key, store_] of [['#fl-metric', 'metric', 'flMetric'], ['#fl-range', 'range', 'flRange'], ['#fl-mode', 'mode', 'flMode']]){
  $(sel).addEventListener('click', e => { const b = e.target.closest('button'); if (!b) return; S.fl[key] = b.dataset.v; store.set(store_, b.dataset.v); if (key === 'range') S.fl.zoom = null; fleetLoad() });
}
$('#fl-zoom-x').onclick = () => { S.fl.zoom = null; fleetLoad() };
document.addEventListener('click', e => { const h = e.target.closest('[data-flhide]'); if (!h) return; const id = h.dataset.flhide; S.fl.hide.has(id) ? S.fl.hide.delete(id) : S.fl.hide.add(id); store.set('flHide', [...S.fl.hide]); fleetRender() });
setInterval(() => { if (S.route.page === 'fleet' && !S.fl.zoom && !document.hidden) fleetLoad() }, 60000);
window.addEventListener('resize', () => { if (S.route.page === 'fleet') fleetRender() });

// значение линии во времени t: между двумя соседними точками по прямой; через разрыв — нет
function flLerp(pts, t, gap){
  if (!pts.length || t < pts[0][0] || t > pts[pts.length - 1][0]) return null;
  let lo = 0, hi = pts.length - 1;
  while (hi - lo > 1){ const m = (lo + hi) >> 1; if (pts[m][0] <= t) lo = m; else hi = m }
  const [ta, va] = pts[lo], [tb, vb] = pts[hi];
  if (tb === ta) return va;
  if (tb - ta > gap) return null;
  return va + (vb - va) * (t - ta) / (tb - ta);
}
function flLerpGrid(a, f){
  if (!a || f < 0 || f > a.length - 1) return null;
  const i = Math.floor(f), j = Math.min(a.length - 1, i + 1), fr = f - i;
  return (a[i] || 0) + ((a[j] || 0) - (a[i] || 0)) * fr;
}

// ---------- графики ----------
// график по времени: X — время (opts.t0..opts.t1, иначе от первой до последней точки),
// разрывы в данных не соединяются, графики одной группы (opts.group) показывают общую линию наведения,
// протяжка мышью по графику с opts.onZoom — выделить отрезок и приблизить его
const chartGroups = {};
// события сервера из хаба — вертикальные отметки на графиках: перезагрузки, сервисы, связь, блокировки, обновления
let chartMarks = [];
const MARK_KINDS = {reboot: 1, service: 1, link: 1, agent: 1, mesh: 1, disk: 1, cert: 1, change: 1, tunnel: 1};
async function loadMarks(){
  const m = location.pathname.match(/^\/s\/([^/]+)\//);
  if (!m) return;
  try {
    const r = await fetch(`/api/events?id=${m[1]}&limit=3000`).then(r => r.ok ? r.json() : null);
    if (!r) return;
    chartMarks = (r.events || []).filter(e => MARK_KINDS[e.kind] && (e.kind === 'reboot' || e.kind === 'agent' || e.level === 'err' || e.level === 'warn' || e.level === 'ok'))
      .map(e => ({t: e.t, level: e.level, kind: e.kind, text: e.text})).sort((a, b) => a.t - b.t);
  } catch {}
}
loadMarks(); setInterval(loadMarks, 60e3);
const markColor = m => css(m.kind === 'reboot' || m.kind === 'agent' ? '--acc' : m.level === 'err' ? '--bad' : m.level === 'warn' ? '--warn' : '--ok');
function fSpanT(span){ return span <= 3600e3 ? fT : span <= 864e5 ? (ms => { const d = new Date(ms); return `${pad2(d.getHours())}:${pad2(d.getMinutes())}` }) : fTD }
function chart(el, t, series, fmt, opts = {}){
  let cv = el.querySelector('canvas');
  if (!cv){ el.innerHTML = '<canvas></canvas><div class="sel"></div><div class="xh"></div><div class="chdots"></div><div class="tip"></div>'; cv = el.querySelector('canvas'); bindHover(el) }
  if (opts.group){ (chartGroups[opts.group] = chartGroups[opts.group] || new Set()).add(el); el._group = opts.group }
  el._onZoom = opts.onZoom || null; el.classList.toggle('zoomable', !!opts.onZoom);
  const dpr = window.devicePixelRatio || 1, w = el.clientWidth, h = el.clientHeight;
  if (!w) return;
  cv.width = w * dpr; cv.height = h * dpr;
  const g = cv.getContext('2d'); g.setTransform(dpr, 0, 0, dpr, 0, 0); g.clearRect(0, 0, w, h);
  let max = opts.max || 0;
  if (!max){ for (const s of series) for (const v of s.v) if (v > max) max = v; max = max * 1.15 || 1 }
  // отступ слева — по самой широкой подписи оси, чтобы «1.4 Мбит/с» не обрезалось
  g.font = '10px ' + css('--mono');
  let lw = 0; for (let i = 0; i <= 3; i++) lw = Math.max(lw, g.measureText(fmt(max * i / 3)).width);
  const P = {l: Math.ceil(lw) + 12, r: 6, t: 8, b: 18};
  const t0 = opts.t0 ?? (t.length ? t[0] : 0), t1 = opts.t1 ?? (t.length ? t[t.length - 1] : 1), span = Math.max(1, t1 - t0);
  const X = tm => P.l + (tm - t0) / span * (w - P.l - P.r);
  const Y = v => h - P.b - Math.min(v, max) / max * (h - P.t - P.b);
  g.font = '10px ' + css('--mono'); g.fillStyle = css('--dim'); g.strokeStyle = css('--line'); g.lineWidth = 1;
  for (let i = 0; i <= 3; i++){ const v = max * i / 3, y = Math.round(Y(v)) + .5; g.beginPath(); g.moveTo(P.l, y); g.lineTo(w - P.r, y); g.stroke(); g.textAlign = 'right'; g.fillText(fmt(v), P.l - 6, y + 3) }
  const tf = opts.tf || fSpanT(span);
  if (t.length){ g.textAlign = 'left'; g.fillText(tf(t0), P.l, h - 4); g.textAlign = 'right'; g.fillText(tf(t1), w - P.r, h - 4); if (span > 0 && w > 420){ g.textAlign = 'center'; g.fillText(tf(t0 + span / 2), P.l + (w - P.l - P.r) / 2, h - 4) } }
  // разрыв — промежуток больше 3 обычных шагов (агент был выключен, сеть пропадала)
  const steps = []; for (let i = 1; i < t.length; i++) steps.push(t[i] - t[i - 1]);
  steps.sort((a, b) => a - b);
  const gap = (steps[steps.length >> 1] || 2000) * 3.5;
  g.save(); g.beginPath(); g.rect(P.l, 0, w - P.l - P.r, h); g.clip();
  for (const s of series){
    if (!s.v.length) continue;
    const c = css(s.c);
    let seg = [];
    const flush = () => {
      if (!seg.length) return;
      g.beginPath(); seg.forEach(([x, y], k) => k ? g.lineTo(x, y) : g.moveTo(x, y));
      g.strokeStyle = c; g.lineWidth = 1.5; g.stroke();
      if (s.fill !== false && seg.length > 1){ g.lineTo(seg[seg.length - 1][0], Y(0)); g.lineTo(seg[0][0], Y(0)); g.closePath(); g.globalAlpha = .12; g.fillStyle = c; g.fill(); g.globalAlpha = 1 }
      seg = [];
    };
    s.v.forEach((v, i) => { if (i && t[i] - t[i - 1] > gap) flush(); seg.push([X(t[i]), Y(v)]) });
    flush();
  }
  g.restore();
  const marks = opts.marks ? chartMarks.filter(m => m.t >= t0 && m.t <= t1) : [];
  for (const m of marks){
    const x = Math.round(X(m.t)) + .5, c = markColor(m);
    g.strokeStyle = c; g.globalAlpha = .55; g.setLineDash([3, 3]); g.lineWidth = 1;
    g.beginPath(); g.moveTo(x, P.t); g.lineTo(x, h - P.b); g.stroke(); g.setLineDash([]); g.globalAlpha = 1;
    g.fillStyle = c; g.beginPath(); g.moveTo(x - 4, P.t - 6); g.lineTo(x + 4, P.t - 6); g.lineTo(x, P.t - 1); g.closePath(); g.fill();
  }
  el._c = {t, series, fmt, X, Y, P, w, tf, t0, t1, span, marks, gap};
}
// ближайшая точка по времени
function nearestIdx(t, tm){ let lo = 0, hi = t.length - 1; while (lo < hi){ const m = (lo + hi) >> 1; if (t[m] < tm) lo = m + 1; else hi = m } return lo > 0 && Math.abs(t[lo - 1] - tm) < Math.abs(t[lo] - tm) ? lo - 1 : lo }
function showAt(el, tm){
  const c = el._c, xh = el.querySelector('.xh'), tip = el.querySelector('.tip');
  const dots = el.querySelector('.chdots');
  if (!c || !c.t.length || tm < c.t0 - c.span * .02 || tm > c.t1 + c.span * .02){ xh.style.display = tip.style.display = 'none'; if (dots) dots.innerHTML = ''; return }
  const i = nearestIdx(c.t, tm), r = el.getBoundingClientRect();
  // полоска и точки — ровно под курсором и плавно; значения в подсказке — ближайшего замера
  const x = Math.max(c.P.l, Math.min(c.w - c.P.r, c.X(tm)));
  xh.style.display = tip.style.display = 'block'; xh.style.left = x + 'px';
  if (dots){
    let a = i; if (c.t[a] > tm && a > 0) a--;
    const b = Math.min(c.t.length - 1, a + 1), ta = c.t[a], tb = c.t[b];
    const fr = tb > ta ? Math.max(0, Math.min(1, (tm - ta) / (tb - ta))) : 0, broken = tb - ta > c.gap || tm < c.t[0] || tm > c.t[c.t.length - 1];
    dots.innerHTML = broken ? '' : c.series.filter(s => s.v[a] != null && s.v[b] != null).map(s => `<i style="left:${x}px;top:${c.Y(s.v[a] + (s.v[b] - s.v[a]) * fr)}px;background:${css(s.c)}"></i>`).join('');
  }
  const mx = c.X(tm), near = (c.marks || []).filter(m => Math.abs(c.X(m.t) - mx) < 7).slice(-4);
  tip.innerHTML = `<div class="mute">${fTD(c.t[i]).slice(0, 6)}${fT(c.t[i])}</div>` + c.series.map(s => `<div><span style="color:${css(s.c)}">●</span> ${s.n}: ${c.fmt(s.v[i] || 0)}</div>`).join('')
    + near.map(m => `<div class="tipmark"><span style="color:${markColor(m)}">▼</span> ${fT(m.t).slice(0, 5)} ${esc(m.text.length > 70 ? m.text.slice(0, 70) + '…' : m.text)}</div>`).join('');
  const tw = tip.offsetWidth; tip.style.left = (x + 12 + tw > r.width ? x - tw - 12 : x + 12) + 'px'; tip.style.top = '8px';
}
function bindHover(el){
  const others = () => el._group ? [...chartGroups[el._group]].filter(x => document.body.contains(x)) : [el];
  const tmAt = e => { const c = el._c, r = el.getBoundingClientRect(); return c.t0 + (e.clientX - r.left - c.P.l) / (c.w - c.P.l - c.P.r) * c.span };
  let drag = null;
  el.addEventListener('mousemove', e => {
    const c = el._c; if (!c || !c.t.length) return;
    const tm = tmAt(e);
    if (drag){
      const r = el.getBoundingClientRect(), x = Math.max(c.P.l, Math.min(c.w - c.P.r, e.clientX - r.left)), sel = el.querySelector('.sel');
      drag.x1 = x; drag.t1 = tm;
      sel.style.display = 'block'; sel.style.left = Math.min(drag.x0, x) + 'px'; sel.style.width = Math.abs(x - drag.x0) + 'px';
    }
    others().forEach(o => showAt(o, tm));
  });
  el.addEventListener('mouseleave', () => { if (!drag) others().forEach(o => { o.querySelector('.xh').style.display = o.querySelector('.tip').style.display = 'none'; const d = o.querySelector('.chdots'); if (d) d.innerHTML = '' }) });
  el.addEventListener('mousedown', e => {
    if (!el._onZoom || e.button !== 0 || !el._c || !el._c.t.length) return;
    e.preventDefault();
    const r = el.getBoundingClientRect(), x = e.clientX - r.left;
    drag = {x0: Math.max(el._c.P.l, x), t0: tmAt(e), x1: x, t1: tmAt(e)};
    const up = () => {
      document.removeEventListener('mouseup', up);
      const d = drag; drag = null; el.querySelector('.sel').style.display = 'none';
      if (!d || Math.abs(d.x1 - d.x0) < 8) return; // просто клик — не масштабируем
      const a = Math.max(el._c.t0, Math.min(d.t0, d.t1)), b = Math.min(el._c.t1, Math.max(d.t0, d.t1));
      if (b - a >= 10e3) el._onZoom(a, b); // меньше 10 секунд не приближаем — там 5 точек
    };
    document.addEventListener('mouseup', up);
  });
  el.addEventListener('dblclick', () => { if (el._onZoom) el._onZoom(null) });
}
function bars(items, fmt, color){
  if (!items.length) return '<div class="empty">нет данных</div>';
  const max = Math.max(...items.map(i => i.v)) || 1;
  return items.map(i => `<div class="row"><div class="k" title="${esc(i.title || '')}">${i.k}</div><div class="b"><i style="width:${i.v / max * 100}%;background:${color || 'var(--acc)'}"></i></div><div class="v">${fmt(i.v)}${i.x ? ' <span class="dim">' + i.x + '</span>' : ''}</div></div>`).join('');
}

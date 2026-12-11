// ---------- пинг ----------
let pgT = null;
async function openPing(id){
  const s = srvById(id); if (!s) return;
  S.menuOpen = null; $$('.menu.on').forEach(m => m.classList.remove('on'));
  clearTimeout(pgT);
  $('#pg-title').textContent = `Пинг: ${s.name}`;
  $('#m-ping').classList.add('on');
  const draw = async () => {
    if (!$('#m-ping').classList.contains('on')) return;
    try {
      const r = await api(`/api/servers/${id}/ping`);
      const p = r.sum;
      $('#pg-sub').innerHTML = p ? `ICMP до ${p.ip ? priv(p.ip) : '—'}: ${p.icmp > 0 ? p.icmp.toFixed(1) + ' мс' : p.icmp < 0 ? '<span class="bad">потерян</span>' : '—'} · среднее за 5 мин ${p.avg ? p.avg.toFixed(1) + ' мс' : '—'} · потери <span class="${p.loss >= 20 ? 'bad' : p.loss ? 'warn' : 'ok'}">${p.loss.toFixed(0)}%</span> · через туннель ${p.tun > 0 ? p.tun.toFixed(0) + ' мс' : '<span class="bad">нет ответа</span>'}${p.fake ? '<br><span class="warn">ICMP отвечает быстрее 1 мс — его перехватывает ваш VPN/прокси, смотрите время через туннель</span>' : ''}` : 'данных пока нет — первый замер через 10 с';
      pingChart($('#pg-ch'), r.points);
    } catch (e) { $('#pg-sub').textContent = e.message }
    pgT = setTimeout(draw, 10000);
  };
  draw();
}
function pingChart(el, pts){
  let cv = el.querySelector('canvas'); if (!cv){ cv = document.createElement('canvas'); el.appendChild(cv) }
  const dpr = devicePixelRatio || 1, w = el.clientWidth, h = el.clientHeight; cv.width = w * dpr; cv.height = h * dpr;
  const g = cv.getContext('2d'); g.setTransform(dpr, 0, 0, dpr, 0, 0); g.clearRect(0, 0, w, h);
  const cs = getComputedStyle(document.documentElement), col = v => cs.getPropertyValue(v).trim();
  const P = {l: 52, r: 8, t: 8, b: 20};
  const vals = pts.flatMap(p => [p.icmp, p.tun]).filter(v => v > 0);
  const max = Math.max(10, ...vals) * 1.15, t0 = pts.length ? pts[0].t : Date.now(), t1 = pts.length ? pts[pts.length - 1].t : Date.now();
  const X = t => P.l + (t1 > t0 ? (t - t0) / (t1 - t0) : 0) * (w - P.l - P.r), Y = v => h - P.b - v / max * (h - P.t - P.b);
  g.font = '10px ' + col('--mono'); g.fillStyle = col('--dim'); g.strokeStyle = col('--line'); g.lineWidth = 1;
  for (let i = 0; i <= 4; i++){ const v = max * i / 4, y = Math.round(Y(v)) + .5; g.beginPath(); g.moveTo(P.l, y); g.lineTo(w - P.r, y); g.stroke(); g.textAlign = 'right'; g.fillText(v.toFixed(0) + ' мс', P.l - 6, y + 3) }
  const tf = t => new Date(t).toLocaleTimeString('ru-RU', {hour: '2-digit', minute: '2-digit'});
  if (pts.length){ g.textAlign = 'left'; g.fillText(tf(t0), P.l, h - 5); g.textAlign = 'right'; g.fillText(tf(t1), w - P.r, h - 5) }
  const line = (key, c) => { g.beginPath(); let on = false; for (const p of pts){ const v = p[key]; if (v > 0){ on ? g.lineTo(X(p.t), Y(v)) : g.moveTo(X(p.t), Y(v)); on = true } else on = false } g.strokeStyle = col(c); g.lineWidth = 1.5; g.stroke() };
  line('icmp', '--acc'); line('tun', '--warn');
  g.fillStyle = col('--bad'); for (const p of pts) if (p.icmp < 0) g.fillRect(X(p.t) - 1, h - P.b - 4, 2, 4);
  g.font = '11px ' + col('--mono'); g.textAlign = 'left';
  g.fillStyle = col('--acc'); g.fillText('ICMP', P.l + 6, P.t + 12); g.fillStyle = col('--warn'); g.fillText('через туннель', P.l + 48, P.t + 12);
}

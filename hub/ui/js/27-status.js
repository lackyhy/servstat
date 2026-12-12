// ---------- доступность серверов по дням (#/status) ----------
let upData = null, upDays = store.get('up.days', 30);
const upCls = p => p < 0 ? 'nd' : p >= 99.9 ? 'ok' : p >= 99 ? 'ok2' : p >= 95 ? 'warn' : 'bad';
const upPct = p => p < 0 ? '—' : p >= 99.995 ? '100%' : (p >= 99 ? p.toFixed(2) : p.toFixed(1)) + '%';
async function upLoad(){
  if (S.route.page !== 'status') return;
  try { upData = await api('/api/uptime?days=' + upDays); upDraw() } catch (e) { $('#up-list').innerHTML = `<div class="bad">${esc(e.message)}</div>` }
}
function upDraw(){
  const L = upData?.servers || [];
  $('#up-per').innerHTML = [7, 30, 90].map(d => `<button data-upd="${d}" class="${d === upDays ? 'on' : ''}">${d} дней</button>`).join('');
  const all = L.filter(s => s.pct >= 0), avg = all.length ? all.reduce((a, s) => a + s.pct, 0) / all.length : -1;
  $('#up-sum').innerHTML = all.length ? `в среднем <b>${upPct(avg)}</b> за ${upDays} дней · без связи в сумме ${fDur(all.reduce((a, s) => a + s.down, 0) * 60)}` : '';
  $('#up-list').innerHTML = L.map(s => `<div class="up-r">
    <div class="up-n"><span class="dot ${esc(s.state || '')}" style="margin-top:0"></span><a href="#/s/${s.id}">${esc(s.name)}</a>${s.cc ? `<span class="cc">${esc(s.cc)}</span>` : ''}</div>
    <div class="up-bars">${s.days.map(d => `<i class="${upCls(d.pct)}" title="${new Date(d.d + 'T12:00').toLocaleDateString('ru-RU', {day: 'numeric', month: 'long'})}: ${d.pct < 0 ? 'нет данных' : upPct(d.pct) + (d.approx ? ' (по часовым данным)' : '')}"></i>`).join('')}</div>
    <div class="up-p ${upCls(s.pct)}">${upPct(s.pct)}</div></div>`).join('') || '<div class="empty">нет серверов</div>';
}
$('#up-per').onclick = e => { const b = e.target.closest('[data-upd]'); if (!b) return; upDays = +b.dataset.upd; store.set('up.days', upDays); upLoad() };

// картинка для «поделиться»: без адресов, только имена, полоски и проценты
function upImage(){
  const L = upData?.servers || [], css0 = getComputedStyle(document.documentElement), v = n => css0.getPropertyValue(n).trim();
  const C = {bg: v('--bg'), text: v('--text'), mute: v('--mute'), line: v('--line2'), ok: v('--ok'), warn: v('--warn'), bad: v('--bad')};
  const k = 2, pad = 24, rowH = 30, nameW = 150, barW = 9, gap = 2, n = upDays, pctW = 80, font = '-apple-system, system-ui, "Segoe UI", Roboto, sans-serif';
  const W = pad * 2 + nameW + n * (barW + gap) + pctW, H = pad * 2 + 50 + rowH * L.length + 24;
  const cv = document.createElement('canvas'); cv.width = W * k; cv.height = H * k;
  const g = cv.getContext('2d'); g.scale(k, k);
  g.fillStyle = C.bg; g.fillRect(0, 0, W, H);
  g.fillStyle = C.text; g.font = `700 18px ${font}`; g.fillText(`Доступность серверов за ${n} дней`, pad, pad + 18);
  g.fillStyle = C.mute; g.font = `12px ${font}`; g.fillText(new Date().toLocaleString('ru-RU'), pad, pad + 38);
  const col = p => p < 0 ? C.line : p >= 99 ? C.ok : p >= 95 ? C.warn : C.bad;
  L.forEach((s, i) => {
    const y = pad + 54 + i * rowH;
    g.fillStyle = C.text; g.font = `600 13px ${font}`; g.fillText(s.name, pad, y + 15);
    s.days.forEach((d, j) => { g.fillStyle = col(d.pct); g.globalAlpha = d.pct >= 99.9 || d.pct < 0 ? .85 : 1; g.fillRect(pad + nameW + j * (barW + gap), y + 2, barW, 18); g.globalAlpha = 1 });
    g.fillStyle = s.pct < 0 ? C.mute : col(s.pct); g.font = `600 13px ui-monospace, Menlo, monospace`; g.textAlign = 'right'; g.fillText(upPct(s.pct), W - pad, y + 15); g.textAlign = 'left';
  });
  g.fillStyle = C.mute; g.font = `11px ${font}`; g.fillText('servstat · по минутным данным агентов', pad, H - pad + 6);
  return new Promise(r => cv.toBlob(r, 'image/png'));
}
$('#up-share').onclick = async () => { if (!upData) return; const b = await upImage(); shareFile(`servstat-uptime-${new Date().toISOString().slice(0, 10)}.png`, b, true) };
$('#up-png').onclick = async () => { if (!upData) return; const b = await upImage(); shareFile(`servstat-uptime-${new Date().toISOString().slice(0, 10)}.png`, b, false) };

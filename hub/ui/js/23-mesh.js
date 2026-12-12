// ---------- матрица связности ----------
let msData = null, msSel = null, msT = null;
async function openMesh(){
  S.menuOpen = null; $$('.menu.on').forEach(m => m.classList.remove('on'));
  $('#m-mesh').classList.add('on'); msSel = null; $('#ms-det').innerHTML = '';
  msLoad();
}
async function msLoad(){
  clearTimeout(msT);
  if (!$('#m-mesh').classList.contains('on')) return;
  try { msData = await api('/api/mesh'); msDraw() } catch (e) { $('#ms-tbl').innerHTML = `<div class="bad">${esc(e.message)}</div>` }
  msT = setTimeout(msLoad, 30000);
}
function msCell(src, t){
  if (src === t.id) return null;
  const pm = msData.cells?.[src] || {};
  let ok = 0, tot = 0, ms = 0, loss = 0;
  for (const p of t.ports){
    const c = pm[p.host + ':' + p.port]; if (!c) continue;
    if (src !== 'hub' && msData.restricted?.[p.host + ':' + p.port]) continue;
    tot++; if (c.ms > 0){ ok++; ms += c.ms; loss = Math.max(loss, c.loss || 0) }
  }
  if (!tot) return {txt: '—', cls: 'mute'};
  if (!ok) return {txt: '✗', cls: 'bad', tip: 'не открывается ни один порт'};
  const avg = ms / ok;
  const txt = (ok < tot ? `${ok}/${tot} · ` : '') + (avg < 10 ? avg.toFixed(1) : avg.toFixed(0)) + ' мс' + (loss >= 5 ? ` · ${loss.toFixed(0)}%` : '');
  return {txt, cls: ok < tot || loss >= 5 ? 'warn' : 'ok', tip: `открывается ${ok} из ${tot} портов, потери за сутки у открытых портов до ${loss.toFixed(0)}%`};
}
function msDraw(){
  const d = msData;
  if (!d.t){ $('#ms-sum').textContent = ''; $('#ms-tbl').innerHTML = `<div class="empty">${d.running ? 'идёт первая проверка…' : 'проверок ещё не было — первая через 3 минуты после запуска хаба, или нажмите «Проверить сейчас»'}</div>`; return }
  const T = d.targets || [];
  let bad = 0, warn = 0;
  const rows = d.sources.map(s => `<tr><td class="msrc">${esc(s.name)}</td>${T.map(t => {
    const c = msCell(s.id, t); if (!c) return '<td class="mself"></td>';
    if (c.cls === 'bad') bad++; if (c.cls === 'warn') warn++;
    return `<td class="mcell ${c.cls}${msSel && msSel[0] === s.id && msSel[1] === t.id ? ' sel' : ''}" data-ms="${s.id}|${t.id}" title="${esc(c.tip || '')}">${c.txt}</td>`;
  }).join('')}</tr>`).join('');
  $('#ms-tbl').innerHTML = `<table class="mtbl"><thead><tr><th>откуда \\ куда</th>${T.map(t => `<th>${esc(t.name)}</th>`).join('')}</tr></thead><tbody>${rows}</tbody></table>`;
  $('#ms-sum').innerHTML = `проверено ${fAgo(d.t)}${d.running ? ' · идёт проверка…' : ''} · недоступно ${bad} · частично ${warn}`;
  $$('[data-ms]').forEach(td => td.onclick = () => { msSel = td.dataset.ms.split('|'); msDraw(); msDetail() });
  if (msSel) msDetail();
  msMap();
}

// ---------- карта: серверы по координатам внешнего IP, линии — связность между ними ----------
let msView = store.get('ms.view', 'tbl');
function msViewSet(v){
  msView = v; store.set('ms.view', v);
  $$('#ms-view button').forEach(b => b.classList.toggle('on', b.dataset.v === v));
  $('#ms-tbl').style.display = v === 'tbl' ? '' : 'none'; $('#ms-map').style.display = v === 'map' ? '' : 'none';
  if (v === 'map') msMap();
}
$('#ms-view').onclick = e => { const b = e.target.closest('button'); if (b) msViewSet(b.dataset.v) };
msViewSet(msView);
const MS_RANK = {bad: 3, warn: 2, ok: 1, mute: 0};
function msMap(){
  const box = $('#ms-map');
  if (msView !== 'map' || !msData?.t) return;
  const T = msData.targets || [];
  // все серверы с координатами; кого не было в последней проверке (был без связи) — серым
  const pts = (S.fleet?.servers || []).filter(s => s.geo && (s.geo.lat || s.geo.lon));
  const inMesh = id => T.some(t => t.id === id) || msData.sources.some(x => x.id === id);
  if (pts.length < 2){ box.innerHTML = '<div class="empty">координаты серверов ещё не известны — хаб узнаёт их у агентов в первые минуты после запуска</div>'; return }
  // проекция: долгота сжата по косинусу средней широты, всё вписано в рамку с полями
  const W = 1000, H = 540, pad = 70;
  const mid = pts.reduce((a, s) => a + s.geo.lat, 0) / pts.length * Math.PI / 180, k = Math.cos(mid);
  const px = s => s.geo.lon * k, py = s => -s.geo.lat;
  let x0 = Math.min(...pts.map(px)), x1 = Math.max(...pts.map(px)), y0 = Math.min(...pts.map(py)), y1 = Math.max(...pts.map(py));
  const minSpan = 6; if (x1 - x0 < minSpan){ const c = (x0 + x1) / 2; x0 = c - minSpan / 2; x1 = c + minSpan / 2 } if (y1 - y0 < minSpan / 2){ const c = (y0 + y1) / 2; y0 = c - minSpan / 4; y1 = c + minSpan / 4 }
  const sc = Math.min((W - pad * 2) / (x1 - x0), (H - pad * 2) / (y1 - y0));
  const ox = (W - (x1 - x0) * sc) / 2, oy = (H - (y1 - y0) * sc) / 2;
  const P = {};
  pts.forEach(s => { P[s.id] = {x: ox + (px(s) - x0) * sc, y: oy + (py(s) - y0) * sc, s} });
  // серверы в одном городе — раздвигаем по кругу
  const groups = {};
  Object.values(P).forEach(p => { const key = Math.round(p.x / 18) + ':' + Math.round(p.y / 18); (groups[key] = groups[key] || []).push(p) });
  const clusters = [];
  Object.values(groups).forEach(g => { if (g.length < 2) return; const cx = g.reduce((a, p) => a + p.x, 0) / g.length, cy = g.reduce((a, p) => a + p.y, 0) / g.length, r = 26 + g.length * 7;
    g.forEach((p, i) => { const a = i / g.length * 2 * Math.PI - Math.PI / 2; p.x = cx + r * Math.cos(a); p.y = cy + r * Math.sin(a); p.left = Math.cos(a) < -0.2; p.inCl = true });
    const s0 = g[0].s; clusters.push(`<text class="mscl" x="${cx}" y="${cy + 4}" text-anchor="middle">${esc(s0.geo.cc)}${s0.geo.city ? ' · ' + esc(s0.geo.city) : ''}</text>`) });
  // сетка широт и долгот через 5 градусов
  let grid = '';
  const lon = v => ox + (v * k - x0) * sc, lat = v => oy + (-v - y0) * sc;
  for (let v = Math.floor((x0 / k - 30) / 5) * 5; v <= x1 / k + 30; v += 5){ const x = lon(v); if (x > -10 && x < W + 10) grid += `<line x1="${x}" y1="0" x2="${x}" y2="${H}"/><text x="${x + 3}" y="${H - 6}">${v}°</text>` }
  for (let v = Math.floor((-y1 - 20) / 5) * 5; v <= -y0 + 20; v += 5){ const y = lat(v); if (y > -10 && y < H + 10) grid += `<line x1="0" y1="${y}" x2="${W}" y2="${y}"/><text x="4" y="${y - 3}">${v}°</text>` }
  // линии: пара серверов, цвет — худшее из двух направлений
  const ids = Object.keys(P), lines = [];
  for (let i = 0; i < ids.length; i++) for (let j = i + 1; j < ids.length; j++){
    const a = ids[i], b = ids[j], ta = T.find(t => t.id === a), tb = T.find(t => t.id === b);
    const ab = tb ? msCell(a, tb) : null, ba = ta ? msCell(b, ta) : null;
    const dirs = [[a, b, ab], [b, a, ba]].filter(d => d[2] && d[2].cls !== 'mute');
    if (!dirs.length) continue;
    const worst = dirs.reduce((m, d) => MS_RANK[d[2].cls] > MS_RANK[m[2].cls] ? d : m);
    lines.push({a, b, cls: worst[2].cls, sel: worst, tip: dirs.map(d => `${P[d[0]].s.name} → ${P[d[1]].s.name}: ${d[2].txt}`).join('\n')});
  }
  lines.sort((x, y) => MS_RANK[x.cls] - MS_RANK[y.cls]);
  const ln = lines.map(l => { const A = P[l.a], B = P[l.b];
    return `<g class="msl ${l.cls}" data-ms="${l.sel[0]}|${l.sel[1]}"><title>${esc(l.tip)}</title><line x1="${A.x}" y1="${A.y}" x2="${B.x}" y2="${B.y}"/><line class="hit" x1="${A.x}" y1="${A.y}" x2="${B.x}" y2="${B.y}"/></g>` }).join('');
  const nodes = Object.values(P).map(p => { const s = p.s, bad = lines.some(l => l.cls === 'bad' && (l.a === s.id || l.b === s.id));
    const tx = p.left ? p.x - 11 : p.x + 11, an = p.left ? ' text-anchor="end"' : '';
    const nd = !inMesh(s.id);
    return `<g class="msn${bad ? ' bad' : ''}${nd ? ' nodata' : ''}"><title>${esc([s.name, s.geo.city, s.geo.country, s.geo.isp, nd && 'в последней проверке не участвовал — был без связи'].filter(Boolean).join(' · '))}</title><circle cx="${p.x}" cy="${p.y}" r="7"/><text x="${tx}" y="${p.y + 4}"${an}>${esc(s.name)}</text>${p.inCl ? '' : `<text class="cc" x="${tx}" y="${p.y + 17}"${an}>${esc(s.geo.cc)}${s.geo.city ? ' · ' + esc(s.geo.city) : ''}</text>`}</g>` }).join('') + clusters.join('');
  const nb = lines.filter(l => l.cls === 'bad').length, nw = lines.filter(l => l.cls === 'warn').length;
  box.innerHTML = `<svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="xMidYMid meet"><g class="msg">${grid}</g>${ln}${nodes}</svg>
    <div class="msleg"><span><i class="ok"></i>открывается</span><span><i class="warn"></i>частично или потери</span><span><i class="bad"></i>не открывается</span><span class="mute">${nb ? `проблемных пар: ${nb}` : 'все пары связаны'}${nw ? ` · частично: ${nw}` : ''} · место — по внешнему IP, клик по линии — порты</span></div>`;
  $$('#ms-map [data-ms]').forEach(g => g.onclick = () => { msSel = g.dataset.ms.split('|'); msDetail(); $('#ms-det').scrollIntoView({block: 'nearest', behavior: 'smooth'}) });
}
function msDetail(){
  const [src, tid] = msSel, t = msData.targets.find(x => x.id === tid), sname = msData.sources.find(s => s.id === src)?.name || src;
  if (!t){ $('#ms-det').innerHTML = ''; return }
  const pm = msData.cells?.[src] || {};
  $('#ms-det').innerHTML = `<div class="sec">${esc(sname)} → ${esc(t.name)}</div><table class="mtbl det"><thead><tr><th>адрес</th><th>порт</th><th>что слушает</th><th>сейчас</th><th>потери за сутки</th></tr></thead><tbody>${t.ports.map(p => {
    const c = pm[p.host + ':' + p.port];
    const rst = msData.restricted?.[p.host + ':' + p.port];
    const now = !c ? '<span class="mute">—</span>' : c.ms > 0 ? `<span class="ok">${c.ms.toFixed(c.ms < 10 ? 1 : 0)} мс</span>` : rst ? `<span class="mute" title="ни с одного сервера не открывался, с хаба открывается — файрвол пускает только отдельные адреса">закрыт для серверов (файрвол)</span>` : `<span class="bad">${esc(c.err || 'нет')}</span>`;
    return `<tr><td>${priv(p.host)}</td><td>${p.port}</td><td>${esc(p.label)}</td><td>${now}</td><td>${c ? `<span class="${c.loss >= 20 ? 'bad' : c.loss >= 5 ? 'warn' : ''}">${c.loss.toFixed(0)}%</span> <span class="mute">из ${c.n}</span>` : ''}</td></tr>`;
  }).join('')}</tbody></table>`;
}
$('#meshBtn').onclick = () => openMesh();
$('#ms-run').onclick = async () => {
  const b = $('#ms-run'); b.disabled = true; b.textContent = 'проверяю…';
  try { msData = await send('POST', '/api/mesh/run'); msDraw() } catch (e) { toast(e.message, true) }
  b.disabled = false; b.textContent = 'Проверить сейчас';
};

// ---------- экспорт: картинка, «поделиться», CSV ----------
const msName = ext => { const d = new Date(), z = n => String(n).padStart(2, '0'); return `servstat-vpn-${d.getFullYear()}-${z(d.getMonth() + 1)}-${z(d.getDate())}-${z(d.getHours())}${z(d.getMinutes())}.${ext}` };
// адреса в выгрузке — как на экране: пока они скрыты, вместо адреса — «скрыт»
const msHost = h => document.body.classList.contains('showpriv') ? h : 'скрыт';

function msImage(){
  const d = msData, T = d.targets || [], src = d.sources || [];
  const css = getComputedStyle(document.documentElement), v = n => css.getPropertyValue(n).trim();
  const C = {bg: v('--bg'), panel: v('--panel'), line: v('--line2'), text: v('--text'), mute: v('--mute'), ok: v('--ok'), warn: v('--warn'), bad: v('--bad')};
  const k = 2, pad = 24, rowH = 34, colW = 128, headH = 40, font = '-apple-system, system-ui, "Segoe UI", Roboto, sans-serif', mono = 'ui-monospace, Menlo, Consolas, monospace';
  const cv = document.createElement('canvas'), g0 = cv.getContext('2d');
  g0.font = `600 13px ${font}`;
  const srcW = Math.max(120, ...src.map(s => g0.measureText(s.name).width + 24));
  const W = pad * 2 + srcW + colW * T.length, H = pad * 2 + 54 + headH + rowH * src.length + 40;
  cv.width = W * k; cv.height = H * k;
  const g = cv.getContext('2d'); g.scale(k, k);
  g.fillStyle = C.bg; g.fillRect(0, 0, W, H);
  g.fillStyle = C.text; g.font = `700 18px ${font}`; g.textBaseline = 'alphabetic'; g.fillText('Связность VPN', pad, pad + 18);
  let bad = 0, warn = 0;
  for (const s of src) for (const t of T){ const c = msCell(s.id, t); if (c?.cls === 'bad') bad++; if (c?.cls === 'warn') warn++ }
  g.fillStyle = C.mute; g.font = `13px ${font}`;
  g.fillText(`servstat · ${new Date(d.t).toLocaleString('ru-RU')} · недоступно ${bad} · частично ${warn}`, pad, pad + 40);
  const y0 = pad + 54, x0 = pad + srcW;
  const clip = (txt, w) => { let t = txt; while (t.length > 1 && g.measureText(t).width > w) t = t.slice(0, -2) + '…'; return t };
  g.textBaseline = 'middle'; g.textAlign = 'center'; g.font = `600 12px ${font}`; g.fillStyle = C.mute;
  T.forEach((t, i) => g.fillText(clip(t.name, colW - 10), x0 + colW * i + colW / 2, y0 + headH / 2));
  g.textAlign = 'left'; g.fillText('откуда \\ куда', pad, y0 + headH / 2);
  src.forEach((s, r) => {
    const y = y0 + headH + rowH * r;
    g.fillStyle = C.text; g.font = `600 13px ${font}`; g.textAlign = 'left';
    g.fillText(clip(s.name, srcW - 16), pad, y + rowH / 2);
    T.forEach((t, i) => {
      const x = x0 + colW * i, c = msCell(s.id, t);
      if (!c){ g.fillStyle = C.panel; g.fillRect(x + 2, y + 2, colW - 4, rowH - 4); return }
      const col = c.cls === 'ok' ? C.ok : c.cls === 'warn' ? C.warn : c.cls === 'bad' ? C.bad : C.mute;
      g.globalAlpha = c.cls === 'mute' ? .06 : .16; g.fillStyle = col; g.beginPath(); g.roundRect(x + 2, y + 2, colW - 4, rowH - 4, 6); g.fill(); g.globalAlpha = 1;
      g.fillStyle = col; g.font = `600 12px ${mono}`; g.textAlign = 'center';
      g.fillText(clip(c.txt, colW - 10), x + colW / 2, y + rowH / 2 + 1);
    });
  });
  const ly = y0 + headH + rowH * src.length + 22; g.textAlign = 'left'; g.font = `12px ${font}`;
  let lx = pad;
  for (const [c, t] of [[C.ok, 'открывается (время подключения)'], [C.warn, 'частично или с потерями'], [C.bad, 'не открывается']]){
    g.fillStyle = c; g.beginPath(); g.arc(lx + 5, ly, 5, 0, 7); g.fill();
    g.fillStyle = C.mute; g.fillText(t, lx + 15, ly + 1); lx += g.measureText(t).width + 40;
  }
  return new Promise(res => cv.toBlob(res, 'image/png'));
}

const csvCell = v => { v = String(v ?? ''); return /[;"\n]/.test(v) ? '"' + v.replace(/"/g, '""') + '"' : v };
const csvBlob = rows => new Blob(['﻿' + rows.map(r => r.map(csvCell).join(';')).join('\r\n') + '\r\n'], {type: 'text/csv;charset=utf-8'});
function msCSVMatrix(){
  const T = msData.targets || [];
  return csvBlob([['откуда \\ куда', ...T.map(t => t.name)], ...msData.sources.map(s => [s.name, ...T.map(t => { const c = msCell(s.id, t); return c ? c.txt : '' })])]);
}
function msCSVPorts(){
  const rows = [['откуда', 'куда', 'адрес', 'порт', 'что слушает', 'сейчас, мс', 'статус', 'потери за сутки, %', 'проверок']];
  for (const s of msData.sources) for (const t of msData.targets || []){
    if (s.id === t.id) continue;
    const pm = msData.cells?.[s.id] || {};
    for (const p of t.ports){
      const c = pm[p.host + ':' + p.port], rst = msData.restricted?.[p.host + ':' + p.port];
      const st = !c ? 'нет данных' : c.ms > 0 ? 'открыт' : rst && s.id !== 'hub' ? 'закрыт файрволом для серверов' : (c.err || 'не открывается');
      rows.push([s.name, t.name, msHost(p.host), p.port, p.label, c && c.ms > 0 ? c.ms.toFixed(1).replace('.', ',') : '', st, c ? c.loss.toFixed(0) : '', c ? c.n : '']);
    }
  }
  return csvBlob(rows);
}

// сохранить / поделиться файлом: в приложении для iPhone — системное окно «Поделиться», иначе скачать
async function shareFile(name, blob, share){
  if (typeof NATIVE !== 'undefined' && NATIVE){
    const b64 = await new Promise(r => { const fr = new FileReader(); fr.onload = () => r(String(fr.result).split(',')[1]); fr.readAsDataURL(blob) });
    NATIVE.postMessage({type: 'share', name, mime: blob.type, data: b64}); return;
  }
  const file = new File([blob], name, {type: blob.type});
  if (share && navigator.canShare?.({files: [file]})){
    try { await navigator.share({files: [file], title: 'Связность VPN'}); return } catch (e) { if (e.name === 'AbortError') return }
  }
  if (share && blob.type === 'image/png' && navigator.clipboard?.write){
    try { await navigator.clipboard.write([new ClipboardItem({'image/png': blob})]); toast('картинка скопирована — вставьте в чат'); return } catch {}
  }
  const a = document.createElement('a'); a.href = URL.createObjectURL(blob); a.download = name; document.body.appendChild(a); a.click();
  setTimeout(() => { URL.revokeObjectURL(a.href); a.remove() }, 1000);
}
$('#m-mesh').addEventListener('click', async e => {
  const b = e.target.closest('[data-msx]'); if (!b) return;
  if (!msData?.t){ toast('проверок ещё не было', true); return }
  try {
    const x = b.dataset.msx;
    if (x === 'png' || x === 'share') await shareFile(msName('png'), await msImage(), x === 'share');
    if (x === 'csv') await shareFile(msName('csv'), msCSVMatrix());
    if (x === 'csvp') await shareFile(msName('csv').replace('vpn-', 'vpn-ports-'), msCSVPorts());
  } catch (err) { toast(err.message, true) }
});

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

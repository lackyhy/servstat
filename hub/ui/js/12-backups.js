// ---------- бэкапы ----------
let bkId = null, bkSel = null, bkIx = null;
async function openBackups(id){
  const s = srvById(id); if (!s) return;
  S.menuOpen = null; $$('.menu.on').forEach(m => m.classList.remove('on'));
  bkId = id; bkSel = null;
  $('#bk-title').textContent = `Бэкапы конфигов: ${s.name}`;
  $('#bk-v').innerHTML = ''; $('#bk-f').innerHTML = '<div class="mute">загружаю…</div>';
  $('#m-bk').classList.add('on');
  await bkLoad();
}
async function bkLoad(){
  try {
    const r = await api(`/api/servers/${bkId}/backups`);
    bkIx = r.index;
    const vs = [...bkIx.versions].reverse();
    $('#bk-dir').textContent = r.dir; $('#bk-dir').title = r.dir;
    $('#bk-st').innerHTML = (bkIx.lastCheck ? `проверено ${fAgo(bkIx.lastCheck)} · ` : 'ещё не делался · ') + `автоматически раз в ${r.every} ч, новая версия — только при изменениях` + (bkIx.lastErr ? ` · <span class="bad">${esc(bkIx.lastErr)}</span>` : '') + (r.busy ? ' · <span class="warn">идёт бэкап…</span>' : '');
    $('#bk-run').disabled = r.busy;
    if (!vs.length){ $('#bk-v').innerHTML = '<div class="mute" style="padding:10px;font-size:12px">версий нет</div>'; $('#bk-f').innerHTML = '<div class="mute">Нажмите «Сделать бэкап сейчас» — хаб заберёт конфиги nginx, xray/3x-ui, ssh, fail2ban, systemd, cron и т.д.</div>'; $('#bk-dl').style.display = 'none'; return }
    $('#bk-dl').style.display = '';
    $('#bk-v').innerHTML = vs.map((v, i) => `<button data-bkv="${v.id}" class="${(bkSel || vs[0].id) === v.id ? 'on' : ''}"><div>${new Date(v.t).toLocaleString('ru-RU')}${i === 0 ? ' <span class="tag acc">последняя</span>' : ''}</div>
      <div class="m">${v.files} файлов · ${fGB(v.size)}${v.changed || v.added || v.removed ? ` · <span class="warn">~${(v.changed || []).length}</span> <span class="ok">+${(v.added || []).length}</span> <span class="bad">−${(v.removed || []).length}</span>` : i === vs.length - 1 ? ' · первая' : ''}${v.reason ? ' · ' + esc(v.reason) : ''}</div></button>`).join('');
    bkPick(bkSel || vs[0].id);
  } catch (e) { $('#bk-st').innerHTML = `<span class="bad">${esc(e.message)}</span>` }
}
async function bkPick(ver){
  bkSel = ver;
  $$('#bk-v button').forEach(b => b.classList.toggle('on', b.dataset.bkv === ver));
  $('#bk-dl').href = `/api/servers/${bkId}/backups/${ver}/archive`;
  const v = bkIx.versions.find(x => x.id === ver);
  const mark = new Map([...(v.added || []).map(p => [p, 'a']), ...(v.changed || []).map(p => [p, 'c'])]);
  try {
    const files = await api(`/api/servers/${bkId}/backups/${ver}/files`);
    const rows = files.map(f => ({...f, m: mark.get(f.path) || ''})).concat((v.removed || []).map(p => ({path: p, m: 'r', size: 0})));
    rows.sort((a, b) => (a.m ? 0 : 1) - (b.m ? 0 : 1) || a.path.localeCompare(b.path));
    $('#bk-f').innerHTML = `<div class="mute" style="cursor:default">${(v.changed || []).length + (v.added || []).length + (v.removed || []).length ? 'сверху — что изменилось по сравнению с предыдущей версией; клик — содержимое или разница' : 'клик по файлу — содержимое'}</div>`
      + rows.map(f => `<div data-bkf="${esc(f.path)}" data-m="${f.m}" class="${f.m}"><span style="width:12px">${{a: '+', c: '~', r: '−'}[f.m] || ''}</span><span style="flex:1">${esc(f.path)}</span><span class="mute">${f.m === 'r' ? 'удалён' : fGB(f.size)}</span></div>`).join('');
  } catch (e) { $('#bk-f').innerHTML = `<div class="bad">${esc(e.message)}</div>` }
}
async function bkFile(path, m){
  const vs = bkIx.versions, i = vs.findIndex(x => x.id === bkSel), prev = i > 0 ? vs[i - 1].id : null;
  const get = async ver => { const r = await fetch(`/api/servers/${bkId}/backups/${ver}/file?path=${encodeURIComponent(path)}`); return r.ok ? r.text() : null };
  const back = `<div style="display:flex;gap:8px;align-items:center;margin-bottom:8px;cursor:default"><button class="btn xs" id="bk-back">← к списку</button><b style="flex:1">${esc(path)}</b><a class="btn xs" href="/api/servers/${bkId}/backups/${m === 'r' ? prev : bkSel}/file?path=${encodeURIComponent(path)}&dl=1">скачать</a></div>`;
  $('#bk-f').innerHTML = back + '<div class="mute">загружаю…</div>';
  const cur = m === 'r' ? null : await get(bkSel), old = (m === 'c' || m === 'r') && prev ? await get(prev) : null;
  let body;
  if (/\.db$/.test(path)) body = '<div class="mute">база SQLite — только скачать</div>';
  else if (m === 'c' && old != null && cur != null) body = `<pre class="diff">${diffHTML(old, cur)}</pre>`;
  else body = `<pre class="diff">${esc(cur ?? old ?? '')}</pre>`;
  $('#bk-f').innerHTML = back + body;
  $('#bk-back').onclick = () => bkPick(bkSel);
}
// построчная разница (LCS) с 3 строками контекста
function diffHTML(a, b){
  const A = a.split('\n'), B = b.split('\n');
  if (A.length * B.length > 4e6) return esc('файл слишком большой для сравнения в браузере');
  const n = A.length, m = B.length, L = Array.from({length: n + 1}, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) L[i][j] = A[i] === B[j] ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
  const ops = []; let i = 0, j = 0;
  while (i < n || j < m){
    if (i < n && j < m && A[i] === B[j]){ ops.push([' ', A[i], i + 1, j + 1]); i++; j++ }
    else if (i < n && (j >= m || L[i + 1][j] >= L[i][j + 1])){ ops.push(['-', A[i], i + 1, 0]); i++ }
    else { ops.push(['+', B[j], 0, j + 1]); j++ }
  }
  const keep = ops.map((o, k) => o[0] !== ' ' || ops.slice(Math.max(0, k - 3), k + 4).some(x => x[0] !== ' '));
  let out = '', gap = false;
  ops.forEach((o, k) => {
    if (!keep[k]){ gap = true; return }
    if (gap || !out){ out += `<span class="hunk">@@ строка ${o[2] || o[3]} @@</span>`; gap = false }
    out += o[0] === ' ' ? esc('  ' + o[1]) + '\n' : `<span class="${o[0] === '+' ? 'add' : 'del'}">${esc(o[0] + ' ' + o[1])}</span>`;
  });
  return out || esc('отличий нет');
}
document.addEventListener('click', e => {
  const v = e.target.closest('[data-bkv]'); if (v){ bkPick(v.dataset.bkv); return }
  const f = e.target.closest('[data-bkf]'); if (f) bkFile(f.dataset.bkf, f.dataset.m);
});
$('#bk-run').onclick = async () => {
  $('#bk-run').disabled = true; $('#bk-st').innerHTML = '<span class="warn">забираю конфиги с сервера…</span>';
  try { const v = await send('POST', `/api/servers/${bkId}/backups`); bkSel = v.id; toast('бэкап готов'); }
  catch (e) { toast(e.message, true) }
  bkLoad();
};

function closeModals(){ $$('.modal.on').forEach(m => m.classList.remove('on')) }
$$('[data-close]').forEach(b => b.onclick = closeModals);
$$('.modal').forEach(m => m.addEventListener('mousedown', e => { if (e.target === m) closeModals() }));
document.addEventListener('keydown', e => { if (e.key === 'Escape') closeModals() });
document.body.classList.toggle('showpriv', store.get('showPriv', false));
window.addEventListener('storage', e => { if (e.key === 'hub.showPriv') document.body.classList.toggle('showpriv', store.get('showPriv', false)) });
$('#privBtn').onclick = togglePriv;

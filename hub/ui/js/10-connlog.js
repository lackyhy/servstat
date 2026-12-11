// ---------- лог подключения ----------
let lgT = null;
async function openLog(id){
  const s = srvById(id); if (!s) return;
  S.menuOpen = null; $$('.menu.on').forEach(m => m.classList.remove('on'));
  clearTimeout(lgT);
  let rows = [];
  const out = $('#lg-out');
  $('#lg-title').textContent = `Лог подключения: ${s.name}`;
  out.innerHTML = ''; out.dataset.h = ''; out.dataset.l = '';
  $('#lg-dl').href = `/api/servers/${id}/log.txt`;
  $('#lg-dbg').checked = store.get('logDebug', false);
  out.classList.toggle('nodebug', !$('#lg-dbg').checked);
  $('#m-log').classList.add('on');
  const fT = t => { const d = new Date(t); return d.toLocaleTimeString('ru-RU', {hour12: false}) + '.' + String(d.getMilliseconds()).padStart(3, '0') };
  const row = e => `<div class="r ${e.lvl}"><span class="t">${fT(e.t)}</span><span class="s" title="${esc(e.src)}">${esc(e.src)}</span><span class="m">${esc(e.msg)}${e.n > 1 ? `<span class="cnt">×${e.n}</span>` : ''}</span></div>`;
  const poll = async () => {
    if (!$('#m-log').classList.contains('on')) return;
    try {
      // повторы обновляют счётчик у уже показанной записи — берём всё и перерисовываем только при изменениях
      const j = await api(`/api/servers/${id}/log`);
      rows = j.entries;
      const html = rows.length ? rows.map(row).join('') : '<span class="mute">пока пусто — записи появятся при подключении; «Диагностика» проверит всё по шагам</span>';
      const atBottom = out.scrollTop + out.clientHeight >= out.scrollHeight - 30;
      if (out.dataset.h !== html){ out.innerHTML = html; out.dataset.h = html; if (atBottom || !out.dataset.l){ out.scrollTop = out.scrollHeight; out.dataset.l = 1 } }
      const cur = srvById(id);
      $('#lg-st').innerHTML = `${cur ? `<span class="dot ${cur.state}" style="display:inline-block;margin:0 6px 0 0"></span>${esc(STATE[cur.state])}` : ''}${j.diag ? ' · <span class="warn">идёт диагностика…</span>' : ''}`;
      $('#lg-diag').disabled = j.diag;
      $('#lg-file').textContent = j.file ? 'файл: ' + j.file : ''; $('#lg-file').title = j.file || '';
    } catch (e) { $('#lg-st').textContent = e.message }
    lgT = setTimeout(poll, 1200);
  };
  $('#lg-dbg').onchange = () => { store.set('logDebug', $('#lg-dbg').checked); out.classList.toggle('nodebug', !$('#lg-dbg').checked) };
  $('#lg-diag').onclick = async () => { try { await send('POST', `/api/servers/${id}/diag`); $('#lg-diag').disabled = true; out.dataset.l = ''; setTimeout(poll, 300) } catch (e) { toast(e.message, true) } };
  $('#lg-rc').onclick = () => reconnect(id);
  $('#lg-clear').onclick = async () => { try { await send('POST', `/api/servers/${id}/log/clear`); out.dataset.h = '' } catch (e) { toast(e.message, true) } };
  $('#lg-copy').onclick = () => {
    const dbg = $('#lg-dbg').checked;
    const txt = rows.filter(e => dbg || e.lvl !== 'debug').map(e => `${new Date(e.t).toISOString()} ${e.lvl.padEnd(5)} ${e.src.padEnd(6)} ${e.msg}${e.n > 1 ? ' ×' + e.n : ''}`).join('\n');
    navigator.clipboard.writeText(txt).then(() => toast('лог скопирован'), () => toast('не удалось скопировать', true));
  };
  poll();
}

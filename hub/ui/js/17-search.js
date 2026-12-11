// ---------- поиск по всем серверам ----------
const SR_KIND = {port: 'порт', conn: 'соединение', proc: 'процесс', service: 'сервис', container: 'контейнер', domain: 'домен', ip: 'адрес', xray: 'xray', log: 'журнал'};
async function runSearch(q){
  q = String(q || '').trim(); if (!q) return;
  S.searchQ = q; $('#sr-q').value = q;
  if (location.hash !== '#/search/' + encodeURIComponent(q)) history.replaceState(null, '', '#/search/' + encodeURIComponent(q));
  $('#sr-out').innerHTML = '<div class="card empty">ищу на всех серверах…</div>';
  try {
    const r = await api('/api/search?q=' + encodeURIComponent(q) + ($('#sr-logs').checked ? '&logs=1' : ''));
    if (S.searchQ !== q) return;
    const found = r.results.filter(x => x.hits.length), errs = r.results.filter(x => x.err);
    const total = found.reduce((a, x) => a + x.hits.length, 0);
    $('#sr-out').innerHTML = (found.length ? `<div class="mute" style="margin:0 0 10px;font-size:13px">«${esc(q)}»: ${total} совпадений на ${found.length} из ${r.results.length} серверов</div>` : `<div class="card empty">«${esc(q)}» ни на одном сервере не найдено</div>`)
      + found.map(x => `<div class="card sr-srv"><h3><a href="#/s/${x.id}" style="color:var(--text)">${esc(x.name)}</a><span class="mute" style="font-weight:400;text-transform:none;letter-spacing:0">${x.hits.length}</span></h3>
        ${x.hits.map(h => `<div class="sr-hit" data-sr="${x.id}" data-tab="${esc(h.tab || '')}"><span class="k">${esc(SR_KIND[h.kind] || h.kind)}</span><span class="t">${esc(h.title)}</span>${h.sub ? `<span class="s">${esc(h.sub)}</span>` : ''}</div>`).join('')}</div>`).join('')
      + (errs.length ? `<div class="mute" style="font-size:12px;margin-top:8px">не искали: ${errs.map(x => `${esc(x.name)} — ${esc(x.err)}`).join(' · ')}</div>` : '');
  } catch (e) { $('#sr-out').innerHTML = `<div class="card bad">${esc(e.message)}</div>` }
}
document.addEventListener('click', e => {
  const h = e.target.closest('[data-sr]'); if (!h) return;
  location.hash = `#/s/${h.dataset.sr}${h.dataset.tab ? '/' + h.dataset.tab : ''}`;
});
$('#gq').addEventListener('keydown', e => { if (e.key === 'Enter' && e.target.value.trim()){ location.hash = '#/search/' + encodeURIComponent(e.target.value.trim()); runSearch(e.target.value); e.target.value = ''; e.target.blur() } });
$('#sr-go').onclick = () => runSearch($('#sr-q').value);
$('#sr-q').addEventListener('keydown', e => { if (e.key === 'Enter') runSearch(e.target.value) });
$('#sr-logs').onchange = () => { if (S.searchQ) runSearch(S.searchQ) };

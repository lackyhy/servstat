// ---------- доступ к сервисам с каждого сервера ----------
let RC = null, rcTm = null;
const RC_STAGE = {dns: 'DNS', stub: 'заглушка', tcp: 'TCP', tls: 'DPI', http: 'отказ'};
async function reachLoad(){
  try { RC = await api('/api/reach') } catch (e) { $('#rc-m').innerHTML = `<div class="bad">${esc(e.message)}</div>`; return }
  reachDraw();
  clearTimeout(rcTm);
  if (RC.running && S.route.page === 'reach') rcTm = setTimeout(reachLoad, 3000);
}
function reachDraw(){
  if (!RC) return;
  const srv = (S.fleet?.servers || []).filter(s => RC.rows[s.id]?.cells?.length);
  const svc = [];
  for (const s of srv) for (const c of RC.rows[s.id].cells) if (!svc.some(x => x.id === c.id)) svc.push({id: c.id, name: c.name});
  $('#rc-st').textContent = RC.running ? 'проверяю…' : srv.length ? `проверено ${fAgo(Math.max(...srv.map(s => RC.rows[s.id].t)))} · раз в 30 минут` : '';
  if (!srv.length){ $('#rc-m').innerHTML = `<div class="empty">${RC.running ? 'проверяю…' : 'ещё не проверяли — нажмите «Проверить»'}</div>`; return }
  const cell = (s, id) => {
    const c = RC.rows[s.id].cells.find(x => x.id === id);
    if (!c) return '<td class="rc-c mute">—</td>';
    const since = c.since ? (c.ok ? 'открывается' : 'не открывается') + ' с ' + new Date(c.since).toLocaleString('ru-RU', {day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit'}) : '';
    return c.ok ? `<td class="rc-c ok" title="${esc(c.name)} с ${esc(s.name)}: ${c.code} за ${Math.round(c.ms)} мс${c.why ? ' · ' + esc(c.why) : ''} · ${since}"><i></i>${Math.round(c.ms)}${c.why ? '*' : ''}</td>`
      : `<td class="rc-c bad" title="${esc(c.name)} с ${esc(s.name)}: ${esc(c.why || '')} · ${since}"><i></i>${RC_STAGE[c.stage] || 'нет'}</td>`;
  };
  // сервисы, которые не открываются хоть откуда-то, — наверх
  const bad = id => srv.filter(s => RC.rows[s.id].cells.find(x => x.id === id && !x.ok)).length;
  svc.sort((a, b) => bad(b.id) - bad(a.id));
  $('#rc-m').innerHTML = `<table class="stt-t rc-t"><thead><tr><th>Сервис</th>${srv.map(s => `<th class="rc-h"><a href="#/s/${s.id}">${esc(s.name)}</a>${s.geo?.cc ? `<div class="mute">${esc(s.geo.cc)}</div>` : ''}</th>`).join('')}</tr></thead>
    <tbody>${svc.map(x => `<tr><td>${esc(x.name)}</td>${srv.map(s => cell(s, x.id)).join('')}</tr>`).join('')}</tbody></table>`;
  const errs = (S.fleet?.servers || []).filter(s => RC.rows[s.id]?.err);
  $('#rc-err').textContent = errs.length ? 'не ответили: ' + errs.map(s => s.name).join(', ') : '';
}

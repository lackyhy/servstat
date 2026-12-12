// ---------- хронология событий ----------
const EV_KINDS = {all: 'все', link: 'связь', reboot: 'перезагрузки', service: 'сервисы', agent: 'агент', cmd: 'команды', change: 'изменения', notify: 'уведомления', ssh: 'безопасность'};
const EV_GROUP = {disk: 'service', tunnel: 'link', backup: 'change', f2b: 'ssh', audit: 'ssh'};
const EV_ICON = {link: '⇄', reboot: '⟲', service: '◉', agent: '⇡', cmd: '›_', change: 'Δ', backup: '⛁', notify: '✉', ssh: '⚿', f2b: '⚿', disk: '▤', tunnel: '↝', audit: '⚑'};
const evState = {id: null, kind: 'all', list: [], t: null};
function openEvents(id){
  S.menuOpen = null; $$('.menu.on').forEach(m => m.classList.remove('on'));
  evState.id = id || null; evState.kind = 'all'; $('#ev-q').value = '';
  const s = id ? srvById(id) : null;
  $('#ev-title').textContent = s ? `События: ${s.name}` : 'Хронология событий всех серверов';
  $('#ev-kind').innerHTML = Object.entries(EV_KINDS).map(([k, v]) => `<button data-evk="${k}" class="${k === 'all' ? 'on' : ''}">${v}</button>`).join('');
  $$('[data-evk]').forEach(b => b.onclick = () => { evState.kind = b.dataset.evk; $$('[data-evk]').forEach(x => x.classList.toggle('on', x === b)); evDraw() });
  $('#ev-list').innerHTML = '<div class="empty">загрузка…</div>';
  $('#ev-check').style.display = s && has(s, 'snapshot') ? '' : 'none';
  $('#m-ev').classList.add('on');
  evLoad();
}
async function evLoad(){
  clearTimeout(evState.t);
  if (!$('#m-ev').classList.contains('on')) return;
  try {
    const r = await api('/api/events?limit=1000' + (evState.id ? '&id=' + evState.id : ''));
    evState.list = r.events || []; evDraw();
  } catch (e) { $('#ev-list').innerHTML = `<div class="bad">${esc(e.message)}</div>` }
  evState.t = setTimeout(evLoad, 20000);
}
function evDraw(){
  const q = $('#ev-q').value.trim().toLowerCase(), k = evState.kind;
  const l = evState.list.filter(e => (k === 'all' || e.kind === k || EV_GROUP[e.kind] === k) &&
    (!q || e.text.toLowerCase().includes(q) || (e.id && (srvById(e.id)?.name || '').toLowerCase().includes(q))));
  if (!l.length){ $('#ev-list').innerHTML = `<div class="empty">${evState.list.length ? 'ничего не подходит под фильтр' : 'событий пока нет — хаб записывает их с момента обновления'}</div>`; return }
  let day = '', out = '';
  const now = new Date(), today = now.toDateString(), yest = new Date(Date.now() - 864e5).toDateString();
  for (const e of l){
    const d = new Date(e.t), ds = d.toDateString();
    if (ds !== day){
      day = ds;
      const label = ds === today ? 'Сегодня' : ds === yest ? 'Вчера' : d.toLocaleDateString('ru-RU', {weekday: 'short', day: 'numeric', month: 'long', year: d.getFullYear() === now.getFullYear() ? undefined : 'numeric'});
      out += `<div class="evday">${label}</div>`;
    }
    const srv = !evState.id && e.id ? srvById(e.id) : null;
    const who = srv ? `<a class="evs" href="#/s/${e.id}" onclick="closeModals()">${esc(srv.name)}</a>` : !evState.id && e.id ? '<span class="evs mute">удалён</span>' : '';
    out += `<div class="evrow ${esc(e.level)}"><span class="evt">${d.toLocaleTimeString('ru-RU', {hour: '2-digit', minute: '2-digit'})}</span><span class="evi" title="${esc(e.kind)}">${EV_ICON[e.kind] || '•'}</span>${who}<span class="evx">${esc(e.text)}</span></div>`;
  }
  $('#ev-list').innerHTML = out;
}
$('#ev-q').oninput = () => evDraw();
$('#ev-check').onclick = async () => {
  const b = $('#ev-check'); b.disabled = true; b.textContent = 'снимаю…';
  try {
    const r = await send('POST', `/api/servers/${evState.id}/changes`, {});
    toast(r.count ? `изменений: ${r.count}` : 'изменений нет (или это первый снимок)');
    evLoad();
  } catch (e) { toast(e.message, true) }
  b.disabled = false; b.textContent = 'Δ проверить изменения';
};
$('#eventsBtn').onclick = () => openEvents(null);

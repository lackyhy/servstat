// ---------- клиенты VPN всех серверов ----------
let VP = null, vpF = store.get('vpn.f', 'attn'), vpQ = '', vpSort = store.get('vpn.sort', 'month');
const DAY = 86400e3;
async function vpnLoad(){
  try { VP = await api('/api/vpnclients') } catch (e) { $('#vp-list').innerHTML = `<div class="bad">${esc(e.message)}</div>`; return }
  vpnDraw();
}
// флаги клиента: что с ним не так
function vpFlags(u){
  const now = Date.now(), f = [];
  const used = u.up + u.down, ips = Object.keys(u.ips || {}).length;
  if (!u.enable) f.push(['off', 'отключён', '']);
  if (u.expiry > 0 && u.expiry < now) f.push(['expired', `истёк ${fAgo(u.expiry)}`, 'bad']);
  else if (u.expiry > 0 && u.expiry - now < 7 * DAY) f.push(['expiring', `истекает через ${fDur((u.expiry - now) / 1000)}`, 'warn']);
  if (u.total > 0 && used >= u.total) f.push(['limit', 'лимит исчерпан', 'bad']);
  else if (u.total > 0 && used >= u.total * 0.9) f.push(['limit', `лимит: ${Math.round(used / u.total * 100)}%`, 'warn']);
  if (ips >= 3) f.push(['shared', `${ips} IP одновременно`, 'warn']);
  const last = u.online ? now : u.lastOnline || 0;
  if (u.enable && (!last ? used === 0 : now - last > 30 * DAY)) f.push(['idle', last ? `не подключался ${fDur((now - last) / 1000)}` : 'ни разу не подключался', '']);
  return f;
}
function vpnDraw(){
  const all = [];
  for (const s of VP.servers) for (const u of s.users || []) all.push({...u, srv: s, flags: vpFlags(u)});
  const cnt = k => all.filter(u => u.flags.some(f => f[0] === k)).length;
  const attn = all.filter(u => u.flags.some(f => ['expired', 'expiring', 'limit', 'shared'].includes(f[0]) && u.enable));
  const filters = [['attn', 'требуют внимания', attn.length], ['all', 'все', all.length], ['online', 'сейчас онлайн', all.filter(u => u.online).length],
    ['expiring', 'истекают за 7 дней', cnt('expiring')], ['expired', 'истекли', cnt('expired')], ['limit', 'лимит ≥ 90%', cnt('limit')], ['shared', '3+ IP сразу', cnt('shared')], ['idle', 'неактивные', cnt('idle')], ['off', 'отключённые', cnt('off')]];
  $('#vp-f').innerHTML = filters.map(([k, t, n]) => `<button data-vpf="${k}" class="${vpF === k ? 'on' : ''}">${t} <span class="mute">${n}</span></button>`).join('');
  const online = all.filter(u => u.online).length, month = all.reduce((a, u) => a + (u.month || 0), 0);
  $('#vp-sum').innerHTML = `клиентов <b>${all.length}</b> на ${VP.servers.filter(s => s.users?.length).length} серв. · онлайн <b>${online}</b> · за месяц <b>${fB(month)}</b>${VP.servers.some(s => s.err) ? ` · <span class="bad">не ответили: ${VP.servers.filter(s => s.err).map(s => esc(s.name)).join(', ')}</span>` : ''}`;
  let L = vpF === 'attn' ? attn : vpF === 'all' ? all : vpF === 'online' ? all.filter(u => u.online) : all.filter(u => u.flags.some(f => f[0] === vpF));
  if (vpQ){ const q = vpQ.toLowerCase(); L = L.filter(u => u.email.toLowerCase().includes(q) || u.srv.name.toLowerCase().includes(q) || (u.inbounds || []).join(' ').toLowerCase().includes(q)) }
  const key = {month: u => u.month || 0, total: u => u.up + u.down, today: u => u.today || 0, expiry: u => u.expiry > 0 ? -u.expiry : -Infinity, last: u => u.online ? Date.now() : u.lastOnline || 0, name: null}[vpSort];
  L.sort(key ? (a, b) => key(b) - key(a) : (a, b) => a.email.localeCompare(b.email));
  const th = (k, t, cls = '') => `<th class="${cls}"${k ? ` data-vps="${k}" style="cursor:pointer"` : ''}>${t}${vpSort === k ? ' ▾' : ''}</th>`;
  $('#vp-list').innerHTML = L.length ? `<table class="stt-t vp-t"><thead><tr>${th('name', 'Клиент')}<th>Сервер</th>${th('today', 'сегодня', 'n')}${th('month', 'за месяц', 'n')}${th('total', 'всего / лимит', 'n')}${th('expiry', 'срок')}${th('last', 'был в сети')}<th></th></tr></thead><tbody>${L.slice(0, 500).map(u => {
    const used = u.up + u.down, pct = u.total ? Math.min(100, used / u.total * 100) : 0;
    return `<tr class="${u.enable ? '' : 'dim'}"><td><span class="mono">${esc(u.email)}</span>${u.inbounds?.length ? `<div class="mute vp-in">${esc(u.inbounds.join(', '))}</div>` : ''}</td>
      <td><a href="#/s/${u.srv.id}/xray">${esc(u.srv.name)}</a></td><td class="n">${u.today ? fB(u.today) : '<span class="mute">—</span>'}</td><td class="n">${u.month ? fB(u.month) : '<span class="mute">—</span>'}</td>
      <td class="n">${fB(used)}${u.total ? ` / ${fB(u.total)}<div class="vp-bar"><i style="width:${pct}%" class="${pct >= 100 ? 'bad' : pct >= 90 ? 'warn' : ''}"></i></div>` : ''}</td>
      <td>${u.expiry > 0 ? new Date(u.expiry).toLocaleDateString('ru-RU') : '<span class="mute">бессрочно</span>'}</td>
      <td>${u.online ? `<span class="ok">онлайн</span>${Object.keys(u.ips || {}).length ? ` <span class="mute">· ${Object.keys(u.ips).length} IP</span>` : ''}${u.relay?.length ? `<div class="mute vp-in" title="подключения с серверов парка — цепочка, не устройства">через ${esc([...new Set(u.relay)].join(', '))}</div>` : ''}` : u.lastOnline ? `<span class="mute">${Date.now() - u.lastOnline < 90e3 ? 'только что' : fAgo(u.lastOnline)}</span>` : '<span class="mute">—</span>'}</td>
      <td>${u.flags.map(f => `<span class="tag ${f[2]}">${esc(f[1])}</span>`).join(' ')}</td></tr>` }).join('')}</tbody></table>${L.length > 500 ? `<div class="mute">показаны первые 500 из ${L.length}</div>` : ''}`
    : `<div class="empty">${vpF === 'attn' ? 'Всё спокойно: ни у кого не истекает срок, не кончается лимит, нет подключений с 3+ адресов.' : 'никого'}</div>`;
}
document.addEventListener('click', e => {
  const f = e.target.closest('[data-vpf]'); if (f){ vpF = f.dataset.vpf; store.set('vpn.f', vpF); vpnDraw(); return }
  const s = e.target.closest('[data-vps]'); if (s && VP){ vpSort = s.dataset.vps; store.set('vpn.sort', vpSort); vpnDraw() }
});
document.addEventListener('input', e => { if (e.target.id === 'vp-q'){ vpQ = e.target.value.trim(); if (VP) vpnDraw() } });

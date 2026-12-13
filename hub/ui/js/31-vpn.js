// ---------- клиенты VPN всех серверов ----------
let VP = null, vpF = store.get('vpn.f', 'attn'), vpQ = '', vpSort = store.get('vpn.sort', 'month');
const DAY = 86400e3;
async function vpnLoad(){
  vcLoad();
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

// ---------- проверка настоящим клиентом ----------
let VC = null, vcTm = null;
function vcServers(){ return (S.fleet?.servers || []).filter(s => !s.disabled && s.sum && (s.sum.caps || []).includes('vpncheck')) }
async function vcLoad(){
  try { VC = await api('/api/vpncheck') } catch { return }
  vcDraw();
  clearTimeout(vcTm);
  if (VC.running && S.route.page === 'vpn') vcTm = setTimeout(vcLoad, 2000);
}
function vcDraw(){
  sniDraw();
  const box = $('#vc'); if (!box || !VC) return;
  const all = vcServers(), xr = all.filter(s => s.sum.xrayOnline != null || s.sum.xrayUsers);
  const ru = all.find(s => s.geo?.cc === 'RU' && (s.sum.xrayOnline != null || s.sum.xrayUsers)) || all.find(s => s.geo?.cc === 'RU') || all[0];
  const from = store.get('vc.from', ru?.id);
  if (!$('#vc-from')){
    box.innerHTML = `<div class="tools" style="margin:0 0 8px"><span>откуда</span><select id="vc-from"></select><span>куда</span><span id="vc-to" class="vc-to"></span><button class="btn pri sm" id="vc-go">Проверить</button><span id="vc-prog" class="mute"></span></div><div id="vc-res"></div>`;
    $('#vc-go').onclick = async () => {
      const to = [...document.querySelectorAll('#vc-to input:checked')].map(x => x.value);
      if (!to.length) return toast('отметьте серверы, куда проверять', true);
      try { await send('POST', '/api/vpncheck', {from: $('#vc-from').value, to}); vcLoad() } catch (e) { toast(e.message, true) }
    };
    $('#vc-from').onchange = e => { store.set('vc.from', e.target.value); vcDraw() };
  }
  const inputs = [...document.querySelectorAll('#vc-to input')];
  $('#vc-from').innerHTML = all.map(s => `<option value="${s.id}" ${s.id === from ? 'selected' : ''}>${esc(s.name)}${s.geo?.cc ? ' · ' + esc(s.geo.cc) : ''}</option>`).join('');
  const checked = new Set(inputs.length ? inputs.filter(x => x.checked).map(x => x.value) : xr.map(s => s.id));
  $('#vc-to').innerHTML = xr.filter(s => s.id !== $('#vc-from').value).map(s => `<label><input type="checkbox" value="${s.id}" ${checked.has(s.id) ? 'checked' : ''}> ${esc(s.name)}</label>`).join('');
  $('#vc-go').disabled = VC.running;
  $('#vc-prog').textContent = VC.running ? VC.progress : VC.t ? `последняя проверка ${fAgo(VC.t)}` : '';
  const res = (VC.results || []).slice().sort((a, b) => a.fromName.localeCompare(b.fromName) || a.toName.localeCompare(b.toName));
  $('#vc-res').innerHTML = res.length ? `<table class="stt-t vp-t"><thead><tr><th>Откуда → куда</th><th>Входящий</th><th>Результат</th><th class="n">задержка</th><th class="n">скорость</th><th>Выход в интернет</th></tr></thead><tbody>${res.map(r => `<tr>
    <td>${esc(r.fromName)} → <a href="#/s/${r.to}/xray">${esc(r.toName)}</a></td>
    <td>${r.tag ? `${esc(r.remark || r.tag)} <span class="mute">${esc(r.proto)}:${r.port}</span>` : '<span class="mute">—</span>'}</td>
    <td>${r.ok ? '<span class="ok">работает</span>' : `<span class="bad" title="${esc(r.log || '')}">${esc(r.err || 'не работает')}</span>${(() => { const okFrom = res.filter(x => x.ok && x.to === r.to && x.tag === r.tag && x.from !== r.from).map(x => x.fromName); return okFrom.length ? `<div class="warn vp-in" style="max-width:none">из ${esc(okFrom.join(', '))} работает — похоже на блокировку на пути из ${esc(r.fromName)}</div>` : '' })()}`}</td>
    <td class="n">${r.ms ? Math.round(r.ms) + ' мс' : ''}</td><td class="n">${r.mbps ? r.mbps.toFixed(r.mbps < 10 ? 1 : 0) + ' Мбит/с' : ''}</td>
    <td>${r.exit ? (r.exitName ? esc(r.exitName) + (r.exitName !== r.toName ? ' <span class="mute">(цепочка)</span>' : '') : priv(r.exit)) + (r.loc ? ` <span class="mute">${esc(r.loc)}</span>` : '') : ''}</td></tr>`).join('')}</tbody></table>`
    : '<div class="mute">Ещё не проверяли. Проверка поднимает на сервере «откуда» временный xray-клиент с ключом одного из клиентов каждого входящего и открывает через него сайты — как настоящий пользователь. Минуту-две на сервер.</div>';
}

// ---------- подбор SNI для reality ----------
let SN = null;
function sniDraw(){
  const box = $('#sni'); if (!box) return;
  const all = vcServers(), xr = all.filter(s => s.sum.xrayOnline != null || s.sum.xrayUsers);
  if (!$('#sni-from')){
    box.innerHTML = `<div class="tools" style="margin:0 0 8px"><span>откуда</span><select id="sni-from"></select><span>куда</span><select id="sni-to"></select><select id="sni-port" title="входящий reality"></select>
      <input id="sni-extra" placeholder="свои домены через пробел" style="width:200px" spellcheck="false"><button class="btn pri sm" id="sni-go">Подобрать</button><span id="sni-st" class="mute"></span></div><div id="sni-res"></div>`;
    $('#sni-go').onclick = sniRun;
    $('#sni-from').onchange = e => store.set('sni.from', e.target.value);
    $('#sni-to').onchange = e => { store.set('sni.to', e.target.value); $('#sni-port').innerHTML = '<option value="0">первый reality</option>' };
  }
  const ru = all.find(s => s.geo?.cc === 'RU') || all[0], from = store.get('sni.from', ru?.id), to = store.get('sni.to', xr.find(s => s.id !== from)?.id);
  if (!$('#sni-from').options.length || $('#sni-from').options.length !== all.length){
    $('#sni-from').innerHTML = all.map(s => `<option value="${s.id}" ${s.id === from ? 'selected' : ''}>${esc(s.name)}${s.geo?.cc ? ' · ' + esc(s.geo.cc) : ''}</option>`).join('');
    $('#sni-to').innerHTML = xr.map(s => `<option value="${s.id}" ${s.id === to ? 'selected' : ''}>${esc(s.name)}${s.geo?.cc ? ' · ' + esc(s.geo.cc) : ''}</option>`).join('');
    if (!$('#sni-port').options.length) $('#sni-port').innerHTML = '<option value="0">первый reality</option>';
  }
  if (!SN){ $('#sni-res').innerHTML = '<div class="mute">С сервера «откуда» отправляется TLS ClientHello с каждым доменом на адрес и порт reality сервера «куда»: ответ — такой SNI к этому адресу пропускают, тишина или сброс — режут. На сервере «куда» проверяется, годится ли домен в маску: TLS 1.3, X25519, h2 и задержка (чем ближе, тем лучше). Полминуты.</div>'; return }
  const ok = (b, t) => b ? `<span class="ok">${t || 'да'}</span>` : `<span class="bad">${t || 'нет'}</span>`;
  $('#sni-res').innerHTML = `<div class="mute" style="margin-bottom:6px">${esc(SN.from)} → ${esc(SN.to)}:${SN.port}${SN.current ? ` · сейчас маска <b class="mono">${esc(SN.current)}</b>` : ''} · подходят ${SN.rows.filter(r => r.good).length} из ${SN.rows.length}</div>
    ${SN.rows.length && SN.rows.every(r => !r.passOk && /TCP/.test(r.passWhy || '')) ? `<div class="bad" style="margin-bottom:6px">С ${esc(SN.from)} до адреса ${esc(SN.to)} не устанавливается даже TCP-соединение — адрес закрыт целиком, смена SNI не поможет. Нужен другой адрес (или цепочка через сервер, до которого доходит).</div>` : SN.rows.length && SN.rows.every(r => !r.passOk) ? `<div class="bad" style="margin-bottom:6px">Ни один домен не пропускают — похоже, режут по адресу, а не по SNI.</div>`
      : SN.rows.filter(r => /TCP/.test(r.passWhy || '')).length >= SN.rows.length * 0.6 ? `<div class="warn" style="margin-bottom:6px">Первые соединения прошли, а потом до адреса перестало доходить даже TCP — так ТСПУ временно закрывает адрес после подозрительного соединения. Результаты по доменам с «нет TCP» недостоверны: повторите через 10–15 минут или проверьте свой домен отдельно.</div>` : ''}
    <table class="stt-t vp-t"><thead><tr><th>Домен</th><th>Из ${esc(SN.from)}</th><th>TLS 1.3</th><th>h2</th><th class="n">до домена с ${esc(SN.to)}</th><th></th></tr></thead><tbody>${SN.rows.map(r => `<tr class="${r.good ? '' : 'dim'}">
      <td class="mono">${esc(r.sni)}${r.current ? ' <span class="tag">сейчас</span>' : ''}</td>
      <td>${r.passOk ? ok(true, 'пропускают') + ` <span class="mute">${Math.round(r.passMs)} мс</span>` : ok(false, r.passWhy || 'режут')}</td>
      <td>${r.destErr ? `<span class="bad" title="${esc(r.destErr)}">${esc(r.destErr.slice(0, 40))}</span>` : ok(r.tls13)}</td><td>${r.destErr ? '' : ok(r.h2)}</td>
      <td class="n">${r.destMs ? Math.round(r.destMs) + ' мс' : ''}</td><td>${r.good ? '<span class="tag ok">подходит</span>' : ''}</td></tr>`).join('')}</tbody></table>
    <div class="mute st-note">Сменить маску — в 3x-ui сервера «куда»: у входящего reality поле dest (target) — домен:443 и serverNames — тот же домен; клиентам нужно обновить ссылку (sni). Лучше брать домен с маленькой задержкой от сервера — так маска правдоподобнее.</div>`;
}
async function sniRun(){
  $('#sni-go').disabled = true; $('#sni-st').textContent = 'проверяю…';
  try {
    SN = await send('POST', '/api/sni', {from: $('#sni-from').value, to: $('#sni-to').value, port: +$('#sni-port').value, extra: $('#sni-extra').value.split(/[\s,]+/).filter(Boolean)});
    $('#sni-port').innerHTML = SN.inbounds.map(i => `<option value="${i.port}" ${i.port === SN.port ? 'selected' : ''}>${esc(i.name)} :${i.port}</option>`).join('');
    $('#sni-st').textContent = '';
  } catch (e) { $('#sni-st').textContent = ''; toast(e.message, true) }
  $('#sni-go').disabled = false;
  sniDraw();
}

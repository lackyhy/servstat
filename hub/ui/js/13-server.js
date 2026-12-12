// ---------- вид сервера ----------
function renderSrv(){
  const id = S.route.id, f = S.fleet;
  const s = f?.servers.find(x => x.id === id);
  if (f && !s){ location.hash = '#/'; return }
  if (!s) return;
  const sel = $('#sv-sel');
  const opts = f.servers.map(x => `<option value="${x.id}">${x.state === 'online' ? '●' : '○'} ${esc(x.name)}</option>`).join('');
  if (sel.dataset.o !== opts){ sel.innerHTML = opts; sel.dataset.o = opts }
  sel.value = id;
  // агент обновился — перезагружаем панель, чтобы подтянулся новый интерфейс
  const ver = s.sum?.version;
  if (ver && S.frameVer && S.frameVer.id === id && S.frameVer.v !== ver){ const f = $('#frame'); f.src = f.src }
  if (ver) S.frameVer = {id, v: ver};
  $('#sv-dot').className = 'dot ' + s.state;
  const x = s.sum || {}, on = s.state === 'online';
  const sub = on && s.sum ? [x.os && esc(x.os), x.uptime && 'up ' + fDur(x.uptime), `CPU <b>${fPct(x.cpu)}</b>`, `RAM <b>${fPct(x.mem)}</b>`,
      `<span class="in">↓ <b>${fBit(x.rx)}</b></span>`, `<span class="out">↑ <b>${fBit(x.tx)}</b></span>`].filter(Boolean).join(' · ')
    : `${esc(STATE[s.state])}${s.err ? ': ' + privIPs(s.err) : ''}`;
  $('#sv-sub').title = s.host + (s.port ? ':' + s.port : '');
  if ($('#sv-sub').dataset.h !== sub){ $('#sv-sub').innerHTML = sub; $('#sv-sub').dataset.h = sub }
  const ips = ipChips(s, {max: 1}) + (s.sum?.ips?.length ? eyeBtn() : '');
  if ($('#sv-ips').dataset.h !== ips){ $('#sv-ips').innerHTML = ips; $('#sv-ips').dataset.h = ips }
  const acts = [];
  if (s.state === 'noagent') acts.push(`<button class="btn sm pri" onclick="install('${s.id}')">Установить агента</button>`);
  if (s.outdated && s.state === 'online') acts.push(`<button class="btn sm warn" onclick="install('${s.id}')">↻ обновить агента</button>`);
  if (s.state !== 'online') acts.push(`<button class="btn sm" onclick="reconnect('${s.id}')">Переподключить</button>`);
  if (!on) acts.push(`<button class="btn sm${s.state === 'error' || s.state === 'noagent' ? ' warn' : ''}" onclick="openLog('${s.id}')" title="подробный лог подключения">≡ лог</button>`);
  if (s.ping) acts.push(`<button class="btn sm" onclick="openPing('${s.id}')" title="пинг и потери за час">≈ ${s.ping.fake || s.ping.icmp < 1 ? (s.ping.tun > 0 ? s.ping.tun.toFixed(0) + ' мс' : 'пинг') : s.ping.icmp.toFixed(0) + ' мс'}${s.ping.loss ? ' · ' + s.ping.loss.toFixed(0) + '%' : ''}</button>`);
  acts.push(`<button class="btn sm" onclick="openEvents('${s.id}')" title="хронология: связь, перезагрузки, сервисы, обновления, команды, изменения конфигов">◷ события</button>`);
  const html = acts.join(' ');
  if ($('#sv-acts').dataset.h !== html){ $('#sv-acts').innerHTML = html; $('#sv-acts').dataset.h = html }
  const mh = `<button onclick="openEvents('${s.id}')">◷ События сервера</button>${NATIVE ? '' : `<button onclick="window.open('/s/${s.id}/','_blank','noopener')">↗ В отдельной вкладке</button>`}<hr>` + menuItems(s);
  if ($('#sv-menu').dataset.h !== mh){ $('#sv-menu').innerHTML = mh; $('#sv-menu').dataset.h = mh }
}
// клик по шапке хаба (вне фрейма) закрывает открытую панель внутри панели сервера
document.addEventListener('mousedown', e => {
  if (!S.route.id || e.target.closest('#frame')) return;
  try { const w = $('#frame').contentWindow; if (w && w.closeDrawer) w.closeDrawer() } catch {}
});
// «⋯»: на телефоне — лист снизу, на компьютере — меню
$('#sv-more').onclick = e => {
  if (matchMedia('(max-width:700px)').matches){ openSrvSheet(S.route.id); return }
  e.stopPropagation(); $('#sv-menu').classList.toggle('on');
};
document.addEventListener('click', e => { if (!e.target.closest('.sv-mw')) $('#sv-menu').classList.remove('on') });
$('#sv-menu').addEventListener('click', e => { if (e.target.closest('button')) $('#sv-menu').classList.remove('on') });
$('#sv-sel').onchange = e => { location.hash = `#/s/${e.target.value}` };

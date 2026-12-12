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
  const sub = `${priv(s.host + (s.port ? ':' + s.port : ''))} · ${esc(STATE[s.state])}${s.err ? ': ' + privIPs(s.err) : ''}`;
  if ($('#sv-sub').dataset.h !== sub){ $('#sv-sub').innerHTML = sub; $('#sv-sub').dataset.h = sub }
  const ips = ipChips(s, {all: true, ifn: true}) + domChips(s, 3) + (s.sum?.ips?.length ? eyeBtn() : '');
  if ($('#sv-ips').dataset.h !== ips){ $('#sv-ips').innerHTML = ips; $('#sv-ips').dataset.h = ips }
  const acts = [];
  if (s.state === 'noagent') acts.push(`<button class="btn sm pri" onclick="install('${s.id}')">Установить агента</button>`);
  if (s.outdated && s.state === 'online') acts.push(`<button class="btn sm warn" onclick="install('${s.id}')">↻ обновить агента</button>`);
  if (s.state !== 'online') acts.push(`<button class="btn sm" onclick="reconnect('${s.id}')">Переподключить</button>`);
  acts.push(`<button class="btn sm${s.state === 'error' || s.state === 'noagent' ? ' warn' : ''}" onclick="openLog('${s.id}')" title="подробный лог подключения">≡ лог</button>`);
  if (s.ping) acts.push(`<button class="btn sm" onclick="openPing('${s.id}')" title="пинг и потери за час">≈ ${s.ping.fake || s.ping.icmp < 1 ? (s.ping.tun > 0 ? s.ping.tun.toFixed(0) + ' мс' : 'пинг') : s.ping.icmp.toFixed(0) + ' мс'}${s.ping.loss ? ' · ' + s.ping.loss.toFixed(0) + '%' : ''}</button>`);
  acts.push(`<button class="btn sm" onclick="openEvents('${s.id}')" title="хронология: связь, перезагрузки, сервисы, обновления, команды, изменения конфигов">◷ события</button>`);
  acts.push(`<button class="btn sm" onclick="openBackups('${s.id}')" title="бэкапы конфигов">▤ бэкапы</button>`);
  acts.push(`<button class="btn sm" onclick="shareSrv('${s.id}')" title="поделиться конфигом">⇪ поделиться</button>`);
  acts.push(`<button class="btn sm" onclick="openEdit('${s.id}')">✎</button>`);
  const html = acts.join(' ');
  if ($('#sv-acts').dataset.h !== html){ $('#sv-acts').innerHTML = html; $('#sv-acts').dataset.h = html }
  $('#sv-newtab').href = `/s/${id}/`;
}
// клик по шапке хаба (вне фрейма) закрывает открытую панель внутри панели сервера
document.addEventListener('mousedown', e => {
  if (!S.route.id || e.target.closest('#frame')) return;
  try { const w = $('#frame').contentWindow; if (w && w.closeDrawer) w.closeDrawer() } catch {}
});
$('#sv-more').onclick = () => openSrvSheet(S.route.id);
$('#sv-sel').onchange = e => { location.hash = `#/s/${e.target.value}` };

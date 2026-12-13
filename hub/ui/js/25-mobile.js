// ---------- мобильная версия (узкий экран и приложение для iPhone) ----------
// Включается на ширине до 700px: компактная шапка, нижняя панель вкладок, короткие карточки серверов,
// действия — листом снизу, модалки — листами снизу (CSS в конце app.css).
const MOBQ = matchMedia('(max-width: 700px)');
function isMob(){ return MOBQ.matches }
// внутри приложения servstat для iPhone есть мост к нативной части (настройки приложения)
const NATIVE = window.webkit?.messageHandlers?.servstat;
function applyMob(){
  document.body.classList.toggle('mob', isMob());
  document.body.classList.toggle('native', !!NATIVE);
  if (typeof render === 'function') try { render() } catch {}
}
MOBQ.addEventListener('change', applyMob);
document.body.classList.toggle('mob', isMob());
document.body.classList.toggle('native', !!NATIVE);

const IC = {
  srv: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="3" y="3.5" width="14" height="5" rx="1.5"/><rect x="3" y="11.5" width="14" height="5" rx="1.5"/><path d="M6 6h.01M6 14h.01"/></svg>',
  chart: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6"><path d="M3 16.5h14"/><path d="M4 13l4-4 3 3 5-6"/></svg>',
  cmd: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="2.5" y="3.5" width="15" height="13" rx="2"/><path d="M6 8l2.5 2L6 12M10.5 12.5H14"/></svg>',
  ev: '<svg viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.6"><circle cx="10" cy="10" r="7"/><path d="M10 6v4l2.5 2"/></svg>',
  more: '<svg viewBox="0 0 20 20" fill="currentColor"><circle cx="4.5" cy="10" r="1.6"/><circle cx="10" cy="10" r="1.6"/><circle cx="15.5" cy="10" r="1.6"/></svg>',
};

// нижняя панель
(function(){
  const nav = document.createElement('nav');
  nav.className = 'mtab'; nav.id = 'mtab';
  nav.innerHTML = `<a href="#/" data-t="dash">${IC.srv}<span>Серверы</span></a>
    <a href="#/fleet" data-t="fleet">${IC.chart}<span>Графики</span></a>
    <a href="#/cmd" data-t="cmd">${IC.cmd}<span>Команды</span></a>
    <a href="#/events" data-t="events">${IC.ev}<span>События</span></a>
    <button data-t="more">${IC.more}<span>Ещё</span><i class="ndot2" id="mt-dot"></i></button>`;
  document.body.appendChild(nav);
  nav.onclick = e => {
    const b = e.target.closest('[data-t]'); if (!b) return;
    if (b.dataset.t === 'more'){ e.preventDefault(); openMore() }
  };
})();
function mtabSync(){
  const r = S.route, t = r.id ? 'srv' : r.page || 'dash';
  $$('#mtab [data-t]').forEach(a => a.classList.toggle('on', a.dataset.t === t || (t === 'srv' && a.dataset.t === 'dash')));
  const f = S.fleet;
  $('#mt-dot').style.display = f && f.servers.some(s => s.outdated && s.state === 'online') ? '' : 'none';
}

// ---------- лист снизу ----------
function openSheet(html, opts = {}){
  closeSheet();
  const bg = document.createElement('div');
  bg.className = 'msheet-bg'; bg.id = 'msheet';
  bg.innerHTML = `<div class="msheet" role="dialog"><div class="grab"></div>${opts.title ? `<div class="msh-t">${opts.title}</div>` : ''}<div class="msh-b">${html}</div></div>`;
  document.body.appendChild(bg);
  requestAnimationFrame(() => bg.classList.add('on'));
  bg.addEventListener('click', e => {
    if (e.target === bg){ closeSheet(); return }
    // пункт выбран — лист закрывается (кроме полей ввода и того, что просит остаться открытым)
    const it = e.target.closest('button,a');
    if (it && !it.hasAttribute('data-keep')) setTimeout(closeSheet, 0);
  });
  // смахнуть вниз — закрыть
  const sh = bg.firstElementChild; let y0 = null, dy = 0;
  sh.addEventListener('touchstart', e => { if (sh.scrollTop <= 0) { y0 = e.touches[0].clientY; dy = 0 } }, {passive: true});
  sh.addEventListener('touchmove', e => { if (y0 == null) return; dy = e.touches[0].clientY - y0; if (dy > 0) sh.style.transform = `translateY(${dy}px)` }, {passive: true});
  sh.addEventListener('touchend', () => { if (y0 == null) return; if (dy > 90) closeSheet(); else sh.style.transform = ''; y0 = null });
  return bg;
}
function closeSheet(){ const s = $('#msheet'); if (s) s.remove() }
window.addEventListener('hashchange', closeSheet);

const shItem = (icon, text, act, extra = '') => `<button class="msh-i" onclick="${act}"${extra}><span class="ic">${icon}</span><span>${text}</span></button>`;

// «Ещё»: всё, что на компьютере в шапке
function openMore(){
  const f = S.fleet, outd = f ? f.servers.filter(s => s.outdated && s.state === 'online').length : 0;
  const pv = document.body.classList.contains('showpriv');
  openSheet(`
    <form class="msh-search" onsubmit="event.preventDefault();const v=this.q.value.trim();if(v){closeSheet();location.hash='#/search/'+encodeURIComponent(v);runSearch(v)}">
      <input type="search" name="q" placeholder="найти на всех серверах: порт, IP, процесс…" enterkeyhint="search">
    </form>
    ${outd ? shItem('↻', `Обновить агентов (${outd}) до ${esc(f.agentVersion)}`, "$('#updAll').click()", ' class="msh-i warn"') : ''}
    <div class="msh-g">
      ${shItem('+', 'Добавить сервер', 'openEdit()')}
      ${shItem('⚑', 'Аудит безопасности', 'openAudit(false)')}
      ${shItem('⇄', 'Связность VPN', 'openMesh()')}
      ${shItem('◷', 'Хронология событий', 'openEvents(null)')}
      ${shItem('✉', 'Уведомления в Telegram', 'openNotify()')}
      ${shItem(pv ? '○' : '●', pv ? 'Скрыть адреса серверов' : 'Показать адреса серверов', 'togglePriv()')}
    </div>
    <div class="msh-g">
      ${shItem('▥', 'Доступность по дням', "location.hash='#/status'")}
      ${shItem('∑', 'Статистика и рекорды', "location.hash='#/stats'")}
      ${shItem('⚿', 'Безопасность парка', "location.hash='#/security'")}
      ${shItem('◎', 'Клиенты VPN всех серверов', "location.hash='#/vpn'")}
      ${shItem('◇', 'Доступ к сервисам', "location.hash='#/reach'")}
      ${shItem('⚙', 'Настройки хаба', "location.hash='#/settings'")}
      ${shItem('⇩', 'Импорт серверов', 'openImport()')}
      ${shItem('⇪', 'Экспорт серверов', "$('#exportBtn').click()")}
      ${NATIVE ? shItem('▣', 'Настройки приложения', "NATIVE.postMessage('settings')") : ''}
    </div>`);
}

// действия сервера (вместо строки кнопок на компьютере)
function openSrvSheet(id){
  const s = srvById(id); if (!s) return;
  const on = s.state === 'online';
  const ips = ipChips(s, {all: true, ifn: true}) + domChips(s, 6);
  openSheet(`
    <div class="msh-head"><span class="dot ${s.state}" style="margin-top:0"></span><b>${esc(s.name)}</b><span class="mute">${esc(STATE[s.state])}</span></div>
    <div class="mute mono" style="font-size:12px;margin:-4px 0 8px">${priv(s.host + (s.port ? ':' + s.port : ''))}${s.sum?.os ? ' · ' + esc(s.sum.os) : ''}</div>
    ${ips ? `<div class="ips" style="margin-bottom:10px">${ips}${eyeBtn()}</div>` : ''}
    ${s.err ? `<div class="msg bad" style="margin-bottom:10px">${privIPs(s.err)}</div>` : ''}
    <div class="msh-g">
      ${s.state === 'noagent' ? shItem('↓', 'Установить агента', `install('${id}')`) : ''}
      ${s.outdated && on ? shItem('↻', `Обновить агента до ${esc(S.fleet.agentVersion)}`, `install('${id}')`, ' class="msh-i warn"') : ''}
      ${!on ? shItem('↻', 'Переподключить', `reconnect('${id}')`) : ''}
      ${s.ping ? shItem('≈', 'Пинг и потери', `openPing('${id}')`) : ''}
      ${shItem('◷', 'События сервера', `openEvents('${id}')`)}
      ${shItem('▤', 'Бэкапы конфигов', `openBackups('${id}')`)}
      ${shItem('≡', 'Лог подключения', `openLog('${id}')`)}
    </div>
    <div class="msh-g">
      ${shItem('✎', 'Изменить', `openEdit('${id}')`)}
      ${shItem('⇪', 'Поделиться конфигом', `shareSrv('${id}')`)}
      ${on ? shItem('↻', 'Переподключить туннель', `reconnect('${id}')`) : ''}
      ${shItem(s.disabled ? '▶' : '‖', s.disabled ? 'Включить мониторинг' : 'Отключить мониторинг', `toggleDisabled('${id}')`)}
      ${NATIVE ? '' : `<a class="msh-i" href="/s/${id}/" target="_blank" rel="noopener"><span class="ic">↗</span><span>Открыть в отдельной вкладке</span></a>`}
    </div>
    <div class="msh-g">
      ${shItem('−', 'Убрать из списка (агент останется)', `removeSrv('${id}', false)`)}
      ${shItem('✕', 'Удалить агента с сервера и убрать', `removeSrv('${id}', true)`, ' class="msh-i bad"')}
    </div>`);
}

// короткая карточка сервера для телефона
function mcard(s){
  const x = s.sum, on = s.state === 'online', live = x && (on || s.stale);
  const al = (s.alerts || []).filter(a => a !== 'нет связи');
  const cls = ['card', 'mcard', al.length && on ? 'alert' : '', (s.state === 'error' || s.state === 'noagent') ? 'down' : '', s.disabled ? 'off' : ''].join(' ');
  const ping = s.ping && !s.ping.fake && s.ping.icmp >= 1 ? s.ping.icmp : s.ping?.tun > 0 ? s.ping.tun : 0;
  const m = (k, v) => `<div class="mm-i"><div class="mm-k">${k}<b class="${v > 90 ? 'bad' : v > 75 ? 'warn' : ''}">${fPct(v)}</b></div>${meter(v)}</div>`;
  let body;
  if (live){
    body = `<div class="mm">${m('CPU', x.cpu)}${m('ОЗУ', x.mem)}${m('Диск', x.diskMax)}</div>
      <div class="mnet"><span class="in">↓ ${fBit(x.rx)}</span><span class="out">↑ ${fBit(x.tx)}</span>${ping ? `<span>${ping.toFixed(0)} мс${s.ping.loss ? ' · ' + s.ping.loss.toFixed(0) + '%' : ''}</span>` : ''}${on ? `<span class="dimc">up ${fDur(x.uptime)}</span>` : ''}</div>`;
    if (!on) body += `<div class="msg ${s.state === 'error' ? 'bad' : ''}">${esc(STATE[s.state])} · данные ${fAgo(s.lastOk)}</div>`;
  } else {
    body = `<div class="msg ${s.state === 'error' ? 'bad' : ''}">${s.state === 'busy' ? esc(s.busy) + '…' : esc(STATE[s.state])}${s.err ? '<br>' + privIPs(s.err) : ''}</div>`;
  }
  const tags = [
    ...(s.via ? [`<span class="tag warn">через ${esc(s.via)}</span>`] : []),
    ...(s.outdated && on ? [`<span class="tag warn">агент ${esc(x.version)}</span>`] : []),
    ...al.slice(0, 3).map(a => `<span class="tag warn">${privIPs(a)}</span>`),
    ...(al.length > 3 ? [`<span class="tag warn">+${al.length - 3}</span>`] : []),
  ].join('');
  const go = live || s.state === 'online' ? `location.hash='#/s/${s.id}'` : `openSrvSheet('${s.id}')`;
  return `<div class="${cls}" onclick="if(!event.target.closest('button,.ip,a'))${go}">
    <div class="mh"><span class="dot ${s.state}" style="margin-top:0"></span><b class="mn">${esc(s.name)}</b>${(s.tags || []).map(t => `<span class="tag acc">${esc(t)}</span>`).join('')}<span class="sp"></span>
      <button class="mbtn" onclick="openSrvSheet('${s.id}')" aria-label="действия">⋯</button></div>
    ${body}
    ${tags ? `<div class="tags">${tags}</div>` : ''}
  </div>`;
}

// подписи сортировки: на телефоне короткие, чтобы помещались рядом с тегами
const SORT_SHORT = {name: 'по имени', alerts: 'проблемные', cpu: 'CPU', mem: 'память', net: 'трафик', disk: 'диск'};
function sortLabels(){
  for (const o of $$('#sort option')){
    o.dataset.full ??= o.textContent;
    o.textContent = isMob() ? '⇅ ' + (SORT_SHORT[o.value] || o.dataset.full) : o.dataset.full;
  }
}
sortLabels();
MOBQ.addEventListener('change', sortLabels);

// ---------- быстрый переход: Cmd+K / Ctrl+K ----------
// «lh» — открыть сервер, «lh лог» — сразу нужная вкладка, «события», «vpn», «настройки»,
// «перезапустить caddy» — перезапуск сервиса на выбранном сервере (с подтверждением),
// всё остальное — поиск по всем серверам.
const PAL_TABS = [
  ['overview', 'Обзор', 'обзор overview главная'], ['procs', 'Процессы', 'процессы procs top нагрузка'], ['ports', 'Порты', 'порты ports слушает'],
  ['traffic', 'Трафик', 'трафик traffic сеть'], ['services', 'Сервисы', 'сервисы services systemd юниты'], ['containers', 'Контейнеры', 'контейнеры docker containers'],
  ['tmux', 'tmux', 'tmux сессии'], ['xray', 'Xray', 'xray'], ['xui', '3x-ui', 'xui 3x-ui x-ui панель'], ['files', 'Файлы', 'файлы files'],
  ['term', 'Терминал', 'терминал term ssh консоль'], ['logs', 'Логи', 'логи лог logs журнал journalctl'], ['security', 'Безопасность', 'безопасность security ssh fail2ban'],
];
const PAL_PAGES = [
  ['Все серверы', 'главная серверы дашборд home', () => { location.hash = '#/' }],
  ['Доступность по дням', 'доступность аптайм uptime статус status sla', () => { location.hash = '#/status' }],
  ['Доступ к сервисам с серверов', 'telegram youtube chatgpt instagram доступ сервисы блокировки dpi reach', () => { location.hash = '#/reach' }],
  ['Клиенты VPN всех серверов', 'клиенты vpn xray 3x-ui срок лимит истекает ключ clients expiry', () => { location.hash = '#/vpn' }],
  ['Безопасность парка', 'безопасность ключи ssh cve уязвимости ядро перезагрузка обновления security keys kernel reboot', () => { location.hash = '#/security' }],
  ['Статистика и рекорды', 'статистика рекорды пик максимум трафик stats records peak', () => { location.hash = '#/stats' }],
  ['События и инциденты', 'события инциденты хронология events', () => { location.hash = '#/events' }],
  ['Связность VPN', 'vpn связность матрица карта mesh блокировки', () => openMesh()],
  ['Графики по всем серверам', 'графики fleet charts', () => { location.hash = '#/fleet' }],
  ['Команда на нескольких серверах', 'команды команда cmd выполнить', () => { location.hash = '#/cmd' }],
  ['Аудит безопасности', 'аудит безопасность audit', () => openAudit()],
  ['Уведомления в Telegram', 'уведомления telegram телеграм бот notify', () => openNotify()],
  ['Настройки хаба', 'настройки settings', () => { location.hash = '#/settings' }],
  ['Добавить сервер', 'добавить сервер новый add', () => openEdit()],
];
const PAL_SRV = [
  ['события', 'События сервера', s => openEvents(s.id)], ['пинг', 'Пинг и потери', s => openPing(s.id)],
  ['бэкапы', 'Бэкапы конфигов', s => openBackups(s.id)], ['подключения', 'Лог подключения', s => openLog(s.id)],
  ['изменить', 'Изменить сервер', s => openEdit(s.id)], ['туннель переподключить', 'Переподключить туннель', s => reconnect(s.id)],
  ['обновить агента', 'Обновить агента', s => install(s.id)],
];
const palNorm = s => String(s || '').toLowerCase().replace(/ё/g, 'е');
// слово q подходит к тексту t: начало любого слова или подстрока длиннее 2 символов
const palHit = (t, q) => { t = palNorm(t); return t.split(/[\s·,/-]+/).some(w => w.startsWith(q)) || (q.length > 2 && t.includes(q)) };

let palItems = [], palIdx = 0;
function palBuild(q){
  const words = palNorm(q).trim().split(/\s+/).filter(Boolean), out = [];
  const servers = S.fleet?.servers || [];
  if (!words.length){
    servers.forEach(s => out.push({t: s.name, s: STATE[s.state], k: 'сервер', run: () => { location.hash = '#/s/' + s.id }}));
    PAL_PAGES.forEach(([t, , run]) => out.push({t, k: 'страница', run}));
    return out;
  }
  // перезапуск сервиса: «перезапустить caddy [на lh]»
  const rs = words[0].match(/^(перезапус|рестарт|restart|reload|перечит)/);
  if (rs && words[1]){
    const unit = words[1].replace(/[^a-z0-9@._:-]/gi, '');
    const only = words.slice(2).filter(w => w !== 'на');
    const act = /reload|перечит/.test(words[0]) ? 'reload' : 'restart';
    if (unit) servers.filter(s => s.state === 'online' && (!only.length || only.every(w => palHit(s.name, w)))).forEach(s => out.push({
      t: `${act === 'reload' ? 'Перечитать конфиг' : 'Перезапустить'} ${unit} на ${s.name}`, k: 'действие',
      run: async () => {
        if (!await ask(`${act === 'reload' ? 'Перечитать конфиг' : 'Перезапустить'} ${unit} на ${s.name}?`)) return;
        try { await send('POST', `/s/${s.id}/api/service`, {unit, action: act}); toast(`${unit} на ${s.name}: готово`) } catch (e) { toast(`${s.name}: ${e.message}`, true) }
      }}));
  }
  // сервер + вкладка или действие: «lh лог», «ge порты», «pl пинг»
  for (const s of servers){
    const sw = words.filter(w => palHit(s.name, w) || palHit(s.host, w));
    if (!sw.length) continue;
    const rest = words.filter(w => !sw.includes(w));
    if (!rest.length) out.push({t: s.name, s: [STATE[s.state], s.geo && s.geo.cc + ' ' + (s.geo.city || '')].filter(Boolean).join(' · '), k: 'сервер', run: () => { location.hash = '#/s/' + s.id }, w: 3});
    PAL_TABS.forEach(([tab, label, keys]) => { if (rest.length && rest.every(w => palHit(keys, w))) out.push({t: `${s.name} · ${label}`, k: 'вкладка', run: () => { location.hash = `#/s/${s.id}/${tab}` }, w: 2}) });
    PAL_SRV.forEach(([keys, label, fn]) => { if (rest.length && rest.every(w => palHit(keys + ' ' + label, w))) out.push({t: `${s.name} · ${label}`, k: 'действие', run: () => fn(s), w: 2}) });
  }
  PAL_PAGES.forEach(([t, keys, run]) => { if (words.every(w => palHit(t + ' ' + keys, w))) out.push({t, k: 'страница', run, w: 1}) });
  // инциденты
  (evState.inc?.open || []).forEach(x => { if (words.every(w => palHit(x.title + ' ' + evSrvName(x.server), w))) out.push({t: `${evSrvName(x.server)}: ${x.title}`, k: 'инцидент', run: () => { location.hash = '#/events/' + x.server }}) });
  out.sort((a, b) => (b.w || 0) - (a.w || 0));
  out.push({t: `Искать «${q.trim()}» на всех серверах`, s: 'порты, процессы, сервисы, контейнеры, домены, адреса', k: 'поиск', run: () => { location.hash = '#/search/' + encodeURIComponent(q.trim()); runSearch(q.trim()) }});
  return out.slice(0, 40);
}
function palDraw(){
  const q = $('#pal-q').value;
  palItems = palBuild(q); palIdx = Math.min(palIdx, palItems.length - 1);
  $('#pal-list').innerHTML = palItems.map((x, i) => `<div class="pal-i${i === palIdx ? ' on' : ''}" data-i="${i}"><span class="pal-k">${esc(x.k)}</span><span class="pal-t">${esc(x.t)}</span>${x.s ? `<span class="pal-s">${esc(x.s)}</span>` : ''}</div>`).join('') || '<div class="pal-i mute">ничего</div>';
  $('#pal-list .pal-i.on')?.scrollIntoView({block: 'nearest'});
}
function palOpen(){
  if (!evState.inc) api('/api/incidents').then(r => { evState.inc = r }).catch(() => {});
  $('#pal').classList.add('on'); $('#pal-q').value = ''; palIdx = 0; palDraw();
  setTimeout(() => $('#pal-q').focus(), 0);
}
function palClose(){ $('#pal').classList.remove('on') }
function palRun(i){ const x = palItems[i]; if (!x?.run) return; palClose(); closeModals?.(); x.run() }
document.body.insertAdjacentHTML('beforeend', `<div class="pal-bg" id="pal"><div class="pal" role="dialog" aria-label="быстрый переход"><input id="pal-q" placeholder="сервер, вкладка, страница, «перезапустить caddy», поиск…" autocomplete="off" spellcheck="false"><div class="pal-list" id="pal-list"></div><div class="pal-f mute">↑↓ выбрать · Enter открыть · Esc закрыть</div></div></div>`);
$('#pal-q').addEventListener('input', () => { palIdx = 0; palDraw() });
$('#pal-q').addEventListener('keydown', e => {
  if (e.key === 'ArrowDown'){ e.preventDefault(); palIdx = Math.min(palItems.length - 1, palIdx + 1); palDraw() }
  else if (e.key === 'ArrowUp'){ e.preventDefault(); palIdx = Math.max(0, palIdx - 1); palDraw() }
  else if (e.key === 'Enter'){ e.preventDefault(); palRun(palIdx) }
  else if (e.key === 'Escape'){ e.preventDefault(); palClose() }
});
$('#pal').addEventListener('click', e => { if (e.target.id === 'pal'){ palClose(); return } const it = e.target.closest('[data-i]'); if (it) palRun(+it.dataset.i) });
document.addEventListener('keydown', e => { if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k'){ e.preventDefault(); $('#pal').classList.contains('on') ? palClose() : palOpen() } });
// из панели сервера (фрейм того же адреса) Cmd+K тоже открывает переход
$('#frame')?.addEventListener('load', () => { try { $('#frame').contentDocument.addEventListener('keydown', e => { if (e.metaKey && e.key.toLowerCase() === 'k'){ e.preventDefault(); palOpen() } }) } catch {} });
// поле поиска в шапке подсказывает сочетание
$('#gq')?.setAttribute('placeholder', ($('#gq').getAttribute('placeholder') || 'поиск') + (navigator.platform.includes('Mac') ? '  ⌘K' : '  Ctrl+K'));

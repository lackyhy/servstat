// ---------- меню «⋯» в шапке ----------
$('#hmenuBtn').onclick = e => { e.stopPropagation(); $('#hmenu').classList.toggle('on'); menuFit($('#hmenu')) };
// меню целиком в окне: не уходит за левый или правый край (в узком окне кнопка «⋯» бывает слева)
function menuFit(m){
  if (!m.classList.contains('on')) return;
  m.style.left = m.style.right = '';
  const pad = 8, pr = m.offsetParent.getBoundingClientRect();
  if (m.getBoundingClientRect().left < pad){ m.style.right = 'auto'; m.style.left = (pad - pr.left) + 'px' }
  if (m.getBoundingClientRect().right > window.innerWidth - pad){ m.style.left = 'auto'; m.style.right = (pr.right - window.innerWidth + pad) + 'px' }
}
window.addEventListener('resize', () => menuFit($('#hmenu')));
document.addEventListener('click', e => { if (!e.target.closest('#hmenu')) $('#hmenu').classList.remove('on') });
$('#hmenu').addEventListener('click', () => setTimeout(() => $('#hmenu').classList.remove('on'), 0));

// ---------- уведомления в Telegram ----------
const NT_RULES = [
  ['offline', 'сервер пропал (нет связи)', r => `дольше ${ntNum('minutes', r.minutes)} мин`],
  ['cpu', 'высокая нагрузка CPU', r => `выше ${ntNum('value', r.value)}% дольше ${ntNum('minutes', r.minutes)} мин`],
  ['mem', 'не хватает памяти', r => `выше ${ntNum('value', r.value)}% дольше ${ntNum('minutes', r.minutes)} мин`],
  ['disk', 'кончается место на диске', r => `заполнен на ${ntNum('value', r.value)}%`],
  ['service', 'упал systemd-сервис', r => `дольше ${ntNum('minutes', r.minutes)} мин`],
  ['cert', 'истекает SSL-сертификат', r => `осталось меньше ${ntNum('value', r.value)} дн.`],
  ['traffic', 'кончается трафик тарифа', r => `израсходовано ${ntNum('value', r.value)}% или кончится до сброса`],
  ['loss', 'потери пакетов до сервера', r => `${ntNum('value', r.value)}% дольше ${ntNum('minutes', r.minutes)} мин`],
  ['sshnew', 'вход по SSH с нового IP', () => '<span class="mute">свои серверы не считаются</span>'],
  ['mesh', 'блокировка VPN-порта', () => '<span class="mute">порт не открывается с одного сервера, а с других открывается</span>'],
  ['changes', 'изменения на сервере', () => '<span class="mute">новый SSH-ключ, пользователь, sudo, cron, порт наружу</span>'],
  ['f2b', 'всплеск банов fail2ban', r => `${ntNum('value', r.value)} адресов за час`],
  ['suspect', 'подозрительный процесс: майнер, запуск из /tmp, удалённый файл', () => '<span class="mute">раз в минуту: имена майнеров, временные каталоги, процесс без файла, соединения на порты пулов, долгий 100% CPU не из пакета ОС</span>'],
  ['rkn', 'адрес сервера попал в реестр блокировок РКН', () => '<span class="mute">раз в сутки по выгрузке реестра (antifilter.download): сам адрес или его подсеть</span>'],
  ['forecast', 'прогноз: диск заполнится, память утекает', () => '<span class="mute">по истории за 1–2 недели: диск — за неделю до конца, память — ровный рост без откатов</span>'],
];
function ntNum(field, v){ return `<input type="number" min="0" step="any" data-ntf="${field}" value="${v ?? ''}">` }
let ntSet = null;
async function openNotify(){
  try {
    const r = await api('/api/notify');
    ntSet = r.settings;
    $('#nt-en').checked = ntSet.enabled; $('#nt-token').value = ntSet.token || ''; $('#nt-chat').value = ntSet.chatId || '';
    $('#nt-qf').value = ntSet.quietFrom || ''; $('#nt-qt').value = ntSet.quietTo || ''; $('#nt-rep').value = ntSet.repeatHours ?? 6; $('#nt-res').checked = ntSet.resolved;
    $('#nt-rules').innerHTML = NT_RULES.map(([k, label, fn]) => { const r = ntSet.rules[k] || {}; return `<label data-ntr="${k}"><span><input type="checkbox" data-ntf="on" ${r.on ? 'checked' : ''}> ${label}</span><span>${fn(r)}</span></label>` }).join('');
    $('#nt-log').innerHTML = r.log.length ? [...r.log].reverse().map(m => `<div><span class="mute">${new Date(m.t).toLocaleString('ru-RU')}</span>${m.err ? ` <span class="bad">не отправлено: ${esc(m.err)}</span>` : ''}\n${esc(m.text.replace(/<[^>]+>/g, ''))}</div>`).join('') : '<div class="mute">пока ничего не отправлялось</div>';
    $('#nt-block').innerHTML = (S.fleet?.servers || []).map(s => `<label><span>${esc(s.name)}</span><input type="text" data-ntb="${s.id}" value="${esc(ntSet.blockCmd?.[s.id] || '')}" placeholder="не задано" spellcheck="false" autocomplete="off"></label>`).join('');
    ntIgn = [...(ntSet.ignore || [])]; ntIgnDraw();
    $('#nt-dg').value = ntSet.digest || '';
    $('#nt-sn').innerHTML = '<option value="">нет</option>' + (S.fleet?.servers || []).map(s => `<option value="${s.id}" ${s.id === ntSet.sentinel ? 'selected' : ''}>${esc(s.name)}${s.geo ? ' · ' + esc(s.geo.cc) : ''}</option>`).join('');
    $('#nt-sn-min').value = ntSet.sentinelAway || 10; $('#nt-sn-gone').checked = !!ntSet.sentinelHubGone;
    $('#nt-chats').style.display = 'none';
    $('#m-notify').classList.add('on');
  } catch (e) { toast(e.message, true) }
}
function ntCollect(){
  const rules = {};
  $$('#nt-rules [data-ntr]').forEach(l => {
    const r = {on: $('[data-ntf="on"]', l).checked}, v = $('[data-ntf="value"]', l), m = $('[data-ntf="minutes"]', l);
    if (v) r.value = +v.value || 0; if (m) r.minutes = +m.value || 0;
    rules[l.dataset.ntr] = r;
  });
  const blockCmd = {};
  $$('#nt-block [data-ntb]').forEach(i => { if (i.value.trim()) blockCmd[i.dataset.ntb] = i.value.trim() });
  return {blockCmd, ignore: ntIgn, digest: $('#nt-dg').value, sentinel: $('#nt-sn').value, sentinelAway: +$('#nt-sn-min').value || 10, sentinelHubGone: $('#nt-sn-gone').checked, enabled: $('#nt-en').checked, token: $('#nt-token').value.trim(), chatId: $('#nt-chat').value.trim(), quietFrom: $('#nt-qf').value, quietTo: $('#nt-qt').value,
    repeatHours: +$('#nt-rep').value || 0, resolved: $('#nt-res').checked, rules};
}
$('#notifyBtn').onclick = openNotify;
$('#nt-save').onclick = async () => {
  const s = ntCollect();
  if (s.enabled && (!s.token || !s.chatId)){ toast('для уведомлений нужны токен бота и chat_id', true); return }
  try { await send('PUT', '/api/notify', s); toast(s.enabled ? 'уведомления включены' : 'сохранено'); closeModals(); ntDot(s.enabled) } catch (e) { toast(e.message, true) }
};
$('#nt-test').onclick = async () => {
  try { await send('POST', '/api/notify/test', {token: $('#nt-token').value.trim(), chatId: $('#nt-chat').value.trim()}); toast('отправлено — проверьте Telegram') } catch (e) { toast(e.message, true) }
};
$('#nt-find').onclick = async () => {
  const box = $('#nt-chats'); box.style.display = ''; box.textContent = 'ищу…';
  try {
    const r = await send('POST', '/api/notify/chats', {token: $('#nt-token').value.trim()});
    box.innerHTML = r.chats.length ? 'Найдено: ' + r.chats.map(c => `<button class="btn xs" data-ntchat="${esc(c.id)}">${esc(c.name || c.id)} <span class="mute">${esc(c.type)} · ${esc(c.id)}</span></button>`).join(' ') : 'Никто ещё не писал боту — отправьте ему сообщение в Telegram и нажмите ещё раз.';
  } catch (e) { box.innerHTML = `<span class="bad">${esc(e.message)}</span>` }
};
document.addEventListener('click', e => { const c = e.target.closest('[data-ntchat]'); if (c){ $('#nt-chat').value = c.dataset.ntchat; $('#nt-chats').style.display = 'none' } });
function ntDot(on){ $('#notifyBtn .ndot').classList.toggle('on', !!on); $('#notifyBtn').title = on ? 'уведомления в Telegram включены' : 'уведомления в Telegram' }
api('/api/notify').then(r => ntDot(r.settings.enabled)).catch(() => {});

// «не слежу»: сервисы и сертификаты, которые не считаются проблемой
let ntIgn = [];
function ntIgnDraw(){
  const box = $('#nt-ign');
  box.innerHTML = ntIgn.length ? ntIgn.map((k, i) => {
    const [id, kind, ...rest] = k.split(':'), v = rest.join(':');
    return `<div><span><b>${esc(evSrvName(id))}</b> · ${kind === 'svc' ? 'сервис' : 'сертификат'} <code>${esc(v)}</code></span><button class="btn xs ghost" data-ign="${i}">снова следить</button></div>`;
  }).join('') : '<div class="mute">пусто — «Не следить» есть у упавших сервисов и сертификатов на странице событий и в Telegram</div>';
}
$('#nt-ign').onclick = e => { const b = e.target.closest('[data-ign]'); if (!b) return; ntIgn.splice(+b.dataset.ign, 1); ntIgnDraw() };

$('#nt-dg-now').onclick = async () => { try { await send('POST', '/api/notify/digest'); toast('сводка отправлена — проверьте Telegram') } catch (e) { toast(e.message, true) } };

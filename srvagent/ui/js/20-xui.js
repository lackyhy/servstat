// ---------- 3X-UI ----------
const fDays = d => d == null ? '' : d < 0 ? `<span class="bad">истёк ${-d} дн. назад</span>` : `<span class="${d < 7 ? 'bad' : d < 14 ? 'warn' : 'ok'}">${d} дн.</span>`;
function renderXUI(){
  const r = S.xui, el = $('#xu-body'); if (!r) return;
  if (!r.found){ el.innerHTML = '<div class="card empty">3x-ui не установлен (/usr/local/x-ui)</div>'; $('#xu-head').textContent = ''; $('#xu-stopstart').style.display = $('#xu-restart').style.display = $('#xu-logs').style.display = 'none'; return }
  $('#xu-stopstart').style.display = $('#xu-restart').style.display = $('#xu-logs').style.display = '';
  const on = r.active === 'active', st = r.settings;
  $('#xu-head').innerHTML = `<span class="dot ${on ? 'running' : 'exited'}"></span>3x-ui ${esc(r.version)} · ${on ? `работает ${r.since ? fAgo(r.since).replace(' назад', '') : ''}` : `<span class="bad">${esc(r.active || 'не запущен')}</span>`}`;
  $('#xu-stopstart').textContent = on ? 'Остановить' : 'Запустить';
  $('#xu-stopstart').className = 'btn' + (on ? ' danger' : ' pri');
  const kv = (k, v) => v ? `<div class="mute">${k}</div><div>${v}</div>` : '';
  const link = u => u ? `<a href="${esc(u)}" target="_blank" rel="noopener" class="mono">${priv(u)}</a>` : '';
  const p80 = r.port80 ? `порт 80 занят: <b>${esc(r.port80)}</b>${r.port80Stop ? ` (${esc(r.port80Unit)}) — на время проверки остановим и запустим обратно` : ' — остановить автоматически нельзя, освободите порт вручную'}` : 'порт 80 свободен';
  const html = `${r.err ? `<div class="card bad" style="margin-bottom:12px">${esc(r.err)}</div>` : ''}
  <div class="grid g2">
    <div class="card"><h3>Панель</h3><div class="kv">
      ${kv('Адрес панели', link(r.panelUrl))}
      ${kv('Подписка', r.subUrl ? link(r.subUrl) : '<span class="dim">выключена</span>')}
      ${kv('Xray', esc(r.xray || ''))}
      ${kv('Входящих / клиентов', `${r.inbounds} / ${r.clients}`)}
      ${kv('Порт / путь', `<span class="mono">${esc(st.webPort || '')} · ${priv(st.webBasePath || '/')}</span>`)}
      ${kv('SSL панели', st.webCertFile ? `<span class="mono" style="font-size:12px">${esc(st.webCertFile)}</span>` : '<span class="warn">нет — панель по http</span>')}
      ${kv('Telegram-бот', st.tgBotEnable === 'true' ? 'включён' : '<span class="dim">выключен</span>')}
      ${kv('2FA', st.twoFactorEnable === 'true' ? 'включена' : '<span class="dim">нет</span>')}
    </div></div>
    <div class="card"><h3>Настройки панели</h3>
      <div class="mute" style="font-size:12px;margin-bottom:10px">Применяется через <code>x-ui setting</code> и перезапуск x-ui. После смены порта или пути откройте панель по новому адресу; новый порт должен быть открыт в файрволе.</div>
      <div class="xf">
        <label for="xu-port">Порт</label><div class="ctl"><input type="number" id="xu-port" min="1" max="65535" placeholder="${esc(st.webPort || '')}"></div><button class="btn" data-xus="port">Сменить</button>
        <label for="xu-path">Путь</label><div class="ctl"><div class="ig"><input type="text" id="xu-path" placeholder="/новый-путь/" spellcheck="false"><button id="xu-genpath" title="случайный путь">↻</button></div></div><button class="btn" data-xus="path">Сменить</button>
        <label for="xu-user">Логин и пароль</label><div class="ctl"><input type="text" id="xu-user" placeholder="новый логин" autocomplete="off" spellcheck="false"><input type="password" id="xu-pass" placeholder="пароль, от 8 символов" autocomplete="new-password"></div><button class="btn" data-xus="cred">Сменить</button>
        ${st.twoFactorEnable === 'true' ? '<label>2FA</label><div class="ctl mute" style="font-size:12px">включена</div><button class="btn danger" data-xus="2fa">Сбросить</button>' : ''}
      </div>
    </div>
  </div>
  <div class="card" style="margin-top:12px"><h3>Сертификаты acme.sh <span class="r mute" style="font-size:12px">${r.acmeFound ? (r.acmeCron ? '<span class="ok">автопродление по cron включено</span>' : '<span class="warn">cron acme.sh не найден — автопродления нет</span>') : 'acme.sh не установлен'}</span></h3>
    ${r.acme.length ? `<div class="tw">${table('xu-acme', [
      {k:'d', t:'Домен / IP', f: a => `<b class="mono">${priv(a.domain)}</b>${a.isIp ? ' <span class="tag">IP · 6 дней</span>' : ''}${(a.usedBy || []).map(u => ` <span class="tag acc">${esc(u)}</span>`).join('')}`},
      {k:'e', t:'Осталось', f: a => a.notAfter ? `${fDays(a.days)} <span class="dim">до ${new Date(a.notAfter).toLocaleDateString('ru-RU')}</span>` : '<span class="dim">нет файла</span>', s: a => a.notAfter},
      {k:'n', t:'Автопродление', f: a => a.nextRenew ? `<span class="mute">${new Date(a.nextRenew).toLocaleString('ru-RU', {day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit'})}</span>` : ''},
      {k:'m', t:'Режим', f: a => `<span class="mute">${esc(a.mode)}</span>`},
      {k:'p', t:'Установлен в', f: a => a.fullchain ? `<span class="mute mono" style="font-size:11px">${esc(a.fullchain)}</span>` : '<span class="dim">не установлен</span>', cls: 'ell'},
      {k:'a', t:'', f: a => `<span style="white-space:nowrap"><button class="btn xs pri" data-xua="renew-acme" data-d="${esc(a.domain)}" data-ecc="${a.ecc ? 1 : ''}" data-mode="${esc(a.mode)}">Продлить</button>${a.fullchain && !(a.usedBy || []).includes('панель') ? ` <button class="btn xs" data-xua="panel-cert" data-d="${esc(a.domain)}">для панели</button>` : ''}${a.fullchain && st.subEnable === 'true' && !(a.usedBy || []).includes('подписка') ? ` <button class="btn xs" data-xua="sub-cert" data-d="${esc(a.domain)}">для подписки</button>` : ''}${!(a.usedBy || []).length ? ` <button class="btn xs danger" data-xua="delete-acme" data-d="${esc(a.domain)}" data-ecc="${a.ecc ? 1 : ''}" title="убрать из acme.sh (перестанет продлеваться)">Удалить</button>` : ''}</span>`},
    ], r.acme, {keep: true})}</div>` : '<div class="empty">сертификатов acme.sh нет</div>'}
    <div class="tools" style="margin-top:10px"><input type="text" id="xu-dom" placeholder="домен, который указывает на этот сервер" style="width:300px;font-family:var(--mono)" spellcheck="false"><button class="btn pri" id="xu-issue">Выпустить сертификат</button>
      <span class="mute" style="font-size:12px">Let's Encrypt, standalone через порт 80 → /root/cert/&lt;домен&gt;/ · ${p80}</span></div>
  </div>
  ${r.certbot.length ? `<div class="card" style="margin-top:12px"><h3>certbot <span class="r mute" style="font-size:12px">certbot.timer: ${r.certbotTimer === 'active' ? '<span class="ok">активен</span>' : esc(r.certbotTimer || '?')}</span></h3><div class="tw">${table('xu-cb', [
      {k:'n', t:'Сертификат', f: c => `<b class="mono">${priv(c.name)}</b>${c.used ? ' <span class="tag acc">используется</span>' : ' <span class="tag">не используется</span>'}`},
      {k:'d', t:'Домены', f: c => `<span class="mute">${(c.domains || []).map(priv).join(' ')}</span>`},
      {k:'e', t:'Осталось', f: c => c.notAfter ? `${fDays(c.days)} <span class="dim">до ${new Date(c.notAfter).toLocaleDateString('ru-RU')}</span>` : '', s: c => c.notAfter},
      {k:'a', t:'', f: c => `<span style="white-space:nowrap"><button class="btn xs" data-xua="renew-certbot" data-n="${esc(c.name)}">Продлить</button> <button class="btn xs danger" data-xua="delete-certbot" data-n="${esc(c.name)}" title="удалить из certbot (если не нужен и ломает certbot.service)">Удалить</button></span>`},
    ], r.certbot, {keep: true})}</div>
    <div class="mute" style="font-size:12px;margin-top:6px">Если certbot падает из-за сертификата, который больше не нужен (домен смотрит на другой сервер), — удалите его здесь, и certbot.service перестанет падать.</div></div>` : ''}`;
  // перерисовываем только при изменениях и не теряем то, что набрано в полях
  if (el.dataset.h === html) return;
  const keep = ['xu-port', 'xu-path', 'xu-user', 'xu-pass', 'xu-dom'].map(id => [id, $('#' + id)?.value || '']), focus = document.activeElement?.id;
  el.innerHTML = html; el.dataset.h = html;
  keep.forEach(([id, v]) => { if (v && $('#' + id)) $('#' + id).value = v });
  if (focus && $('#' + focus)) $('#' + focus).focus();
  $('#xu-genpath').onclick = () => { const a = new Uint8Array(12); crypto.getRandomValues(a); $('#xu-path').value = '/' + [...a].map(b => 'abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789'[b % 57]).join('') + '/' };
  $('#xu-issue').onclick = () => { const d = $('#xu-dom').value.trim().toLowerCase(); if (!d){ toast('укажите домен', true); return } xuiRun({action: 'issue', domain: d}, `Выпустить сертификат Let's Encrypt для ${d}?\n\nДомен должен указывать на этот сервер. Файлы лягут в /root/cert/${d}/, после продлений x-ui будет перезапускаться.`, true) };
}
async function xuiRun(body, question, needs80){
  const r = S.xui;
  if (question && !await ask(question)) return;
  if (needs80 && r.port80){
    if (!r.port80Stop){ toast(`порт 80 занят ${r.port80} — остановить его автоматически нельзя, освободите порт вручную`, true); return }
    if (!await ask(`Порт 80 занят: ${r.port80} (${r.port80Unit}).\n\nОстановить его на время проверки домена (несколько секунд) и сразу запустить обратно? acme.sh запомнит это и для автопродлений.`)) return;
    body = {...body, stop80: true};
  }
  try { const j = await post('api/xui/action', body); xuiJob(j.job) } catch (e) { toast(e.message, true) }
}
function xuiJob(id){
  drawer('3x-ui', '<pre class="log" id="xj-out" style="max-height:none;min-height:60vh"></pre><div class="mute" id="xj-st" style="margin-top:8px"></div>');
  const poll = async () => {
    try {
      const j = await api('api/jobs/' + id);
      $('#dr-t').textContent = j.title;
      const out = $('#xj-out'); if (!out) return;
      out.innerHTML = j.lines.map(l => `<span class="${/✗|error|failed|ошибк/i.test(l) ? 'e' : /✓|success|Cert success|готово/i.test(l) ? 'ok' : ''}">${esc(l)}</span>`).join('\n');
      out.scrollTop = out.scrollHeight;
      if (j.done){ clearInterval(S.drTimer); $('#xj-st').innerHTML = j.ok ? '<span class="ok">✓ готово</span>' : `<span class="bad">✗ ${esc(j.err || 'ошибка')}</span>`; S.xuiT = 0; S.certT = 0; refreshNow() }
    } catch (e) { $('#xj-st').textContent = e.message }
  };
  poll(); S.drTimer = setInterval(poll, 1000);
}
document.addEventListener('click', e => {
  if (S.tab !== 'xui') return;
  const a = e.target.closest('[data-xua]'), set = e.target.closest('[data-xus]');
  if (a){
    e.stopPropagation();
    const act = a.dataset.xua, d = a.dataset.d, n = a.dataset.n;
    if (act === 'renew-acme') xuiRun({action: act, domain: d, ecc: !!a.dataset.ecc}, `Продлить сертификат ${d} сейчас (принудительно)?`, a.dataset.mode === 'standalone');
    if (act === 'panel-cert') xuiRun({action: act, domain: d}, `Поставить сертификат ${d} на панель 3x-ui и перезапустить x-ui?\n\nПосле этого открывайте панель по https://${d}:${S.xui.settings.webPort}…`);
    if (act === 'sub-cert') xuiRun({action: act, domain: d}, `Поставить сертификат ${d} на подписку и перезапустить x-ui?`);
    if (act === 'delete-acme') xuiRun({action: act, domain: d, ecc: !!a.dataset.ecc}, `Удалить ${d} из acme.sh?\n\nОн перестанет продлеваться, каталог /root/.acme.sh/${d}${a.dataset.ecc ? '_ecc' : ''} будет удалён. Установленные копии (например, в /root/cert) останутся.`);
    if (act === 'renew-certbot') xuiRun({action: act, name: n}, `certbot: принудительно продлить ${n}?`, true);
    if (act === 'delete-certbot') xuiRun({action: act, name: n}, `Удалить сертификат ${n} из certbot?\n\nФайлы в /etc/letsencrypt/live/${n} и его автопродление будут удалены. Если nginx или что-то ещё на него ссылается — сначала уберите ссылку.`);
    return;
  }
  if (set){
    e.stopPropagation();
    const k = set.dataset.xus;
    if (k === 'port'){ const v = +$('#xu-port').value; xuiRun({action: 'setting', port: v}, `Сменить порт панели на ${v} и перезапустить x-ui?\n\nПорт должен быть открыт в файрволе, иначе потеряете доступ к панели (агент и SSH продолжат работать).`) }
    if (k === 'path'){ const v = $('#xu-path').value.trim(); xuiRun({action: 'setting', path: v}, `Сменить путь панели на ${v} и перезапустить x-ui?`) }
    if (k === 'cred'){ const u = $('#xu-user').value.trim(), pw = $('#xu-pass').value; xuiRun({action: 'setting', username: u, password: pw}, `Сменить логин на «${u}» и пароль панели?`); $('#xu-pass').value = '' }
    if (k === '2fa') xuiRun({action: 'reset-2fa'}, 'Сбросить двухфакторную аутентификацию панели?');
  }
});
$('#xu-restart').onclick = () => xuiRun({action: 'restart'}, 'Перезапустить x-ui? Клиенты переподключатся через несколько секунд.');
$('#xu-stopstart').onclick = () => { const on = S.xui?.active === 'active'; xuiRun({action: on ? 'stop' : 'start'}, on ? 'Остановить x-ui? Все клиенты VPN на этом сервере отключатся.' : null) };
$('#xu-logs').onclick = async () => {
  drawer('Логи x-ui', '<pre class="log" id="xl-out" style="max-height:none;min-height:70vh">загружаю…</pre>');
  try { const r = await api('api/xui/logs?n=500'); $('#xl-out').textContent = r.text || 'пусто'; $('#xl-out').scrollTop = 1e9 } catch (e) { $('#xl-out').textContent = e.message }
};

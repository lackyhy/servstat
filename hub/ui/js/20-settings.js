// ---------- настройки хаба ----------
const ACCENTS = [['', 'по умолчанию'], ['#5aa9ff', 'синий'], ['#45c08a', 'зелёный'], ['#9b8cf2', 'фиолетовый'], ['#f0a04b', 'оранжевый'], ['#ff7eb6', 'розовый'], ['#56b6c2', 'бирюзовый']];
let stSet = null;
async function settingsLoad(){
  // внешний вид — локально
  const th = store.get('theme', 'dark');
  $$('#st-theme button').forEach(b => b.classList.toggle('on', b.dataset.v === th));
  const acc = store.get('accent', '');
  const custom = acc && !ACCENTS.some(([c]) => c === acc);
  $('#st-acc').innerHTML = ACCENTS.map(([c, n]) => `<button data-acc="${c}" title="${n}" class="${c === acc ? 'on' : ''}" style="background:${c || 'linear-gradient(135deg,#5aa9ff 50%,#1f6fd1 50%)'}"></button>`).join('')
    // свой цвет: системная палитра (RGB) и поле для HEX
    + `<label class="st-custom ${custom ? 'on' : ''}" title="свой цвет" style="${custom ? `background:${acc}` : ''}"><input type="color" id="st-acc-pick" value="${custom ? acc : '#5aa9ff'}"></label>`
    + `<input type="text" id="st-acc-hex" class="st-hex" maxlength="7" spellcheck="false" placeholder="#rrggbb" value="${custom ? acc : ''}">`;
  const setCustom = (v, save) => {
    if (!/^#[0-9a-f]{6}$/i.test(v)) return;
    document.documentElement.style.setProperty('--acc', v);
    const l = $('.st-custom'); l.style.background = v; l.classList.add('on');
    $$('#st-acc [data-acc]').forEach(b => b.classList.remove('on'));
    if (save){ store.set('accent', v.toLowerCase()); render() }
  };
  $('#st-acc-pick').addEventListener('input', e => { $('#st-acc-hex').value = e.target.value; setCustom(e.target.value, false) }); // вживую, пока тянешь
  $('#st-acc-pick').addEventListener('change', e => setCustom(e.target.value, true));
  $('#st-acc-hex').addEventListener('input', e => { let v = e.target.value.trim(); if (v && v[0] !== '#') v = '#' + v; if (/^#[0-9a-f]{6}$/i.test(v)){ $('#st-acc-pick').value = v; setCustom(v, true) } });
  $('#st-priv').checked = document.body.classList.contains('showpriv');
  lanLoad(); hbLoad();
  try {
    const [r, n] = await Promise.all([api('/api/settings'), api('/api/notify')]);
    stSet = r.settings;
    const i = r.info, f = S.fleet;
    $('#st-hv').textContent = `${i.hubVersion} · интерфейс ${i.ui}`; $('#st-av').textContent = i.agentVersion; $('#st-os').textContent = i.os;
    $('#st-dir').textContent = i.dataDir; $('#st-srvfile').textContent = i.servers;
    $('#st-au').checked = stSet.autoUpdateAgents; $('#st-bk').value = String(stSet.backupHours);
    const old = (f?.servers || []).filter(s => s.outdated);
    $('#st-old').innerHTML = old.length ? `<span class="warn">${old.length}: ${old.map(s => esc(s.name)).join(', ')}</span>` : '<span class="ok">нет — все на ' + esc(i.agentVersion) + '</span>';
    $('#st-upd').disabled = !old.length;
    const ns = n.settings;
    $('#st-nt').innerHTML = ns.enabled ? `<span class="ok">включены</span> · правил: ${Object.values(ns.rules).filter(x => x.on).length}` : '<span class="mute">выключены</span>';
  } catch (e) { toast(e.message, true) }
}
async function stSave(patch){
  try { stSet = {...stSet, ...patch}; await send('PUT', '/api/settings', stSet); toast('сохранено') } catch (e) { toast(e.message, true) }
}
$('#st-theme').addEventListener('click', e => { const b = e.target.closest('button'); if (!b) return; store.set('theme', b.dataset.v); applyTheme(); settingsLoad(); render() });
document.addEventListener('click', e => { const b = e.target.closest('[data-acc]'); if (!b) return; store.set('accent', b.dataset.acc); applyTheme(); settingsLoad(); render() });
$('#st-priv').onchange = e => { document.body.classList.toggle('showpriv', e.target.checked); store.set('showPriv', e.target.checked) };
$('#st-au').onchange = e => stSave({autoUpdateAgents: e.target.checked});
$('#st-bk').onchange = e => stSave({backupHours: +e.target.value});
$('#st-nt-open').onclick = () => openNotify();
$('#st-exp').onclick = () => $('#exportBtn').click();
$('#st-imp').onclick = () => $('#importBtn').click();
$('#st-upd').onclick = () => $('#updAll').click();

// ---------- доступ с телефона по Wi-Fi ----------
let lanSt = null, lanHost = '', lanShowPass = false;
async function lanLoad(){
  try {
    const i = (await api('/api/settings')).info;
    if (i.viaLAN){
      $('#lan-on').closest('.st-row').hidden = true;
      $('#lan-body').innerHTML = '<div class="mute st-note">Вы открыли хаб с другого устройства. Доступ по сети включается и настраивается на компьютере, где запущен хаб.</div>';
      return;
    }
    lanSt = await api('/api/lan'); lanDraw();
  } catch (e) { $('#lan-body').innerHTML = `<div class="bad st-note">${esc(e.message)}</div>` }
}
function lanDraw(){
  const d = lanSt, s = d.settings;
  $('#lan-on').checked = s.enabled;
  if (!s.enabled){
    $('#lan-body').innerHTML = `<div class="mute st-note">Телефон в том же Wi-Fi сможет открыть хаб — в приложении servstat для iPhone или в браузере. Подключение шифруется (HTTPS) и закрыто паролем; адрес на этом компьютере (127.0.0.1:9400) не меняется.</div>`;
    return;
  }
  if (!d.hosts.some(h => h.host === lanHost)) lanHost = (d.hosts.find(h => h.kind === 'Wi-Fi') || d.hosts[0] || {}).host || '';
  const url = h => `https://${h}:${s.port}`;
  const st = d.err ? `<span class="bad">${esc(d.err)}</span>` : d.running ? `<span class="ok">работает</span> <span class="mute">· порт ${s.port}</span>` : '<span class="warn">не запущен</span>';
  const hosts = d.hosts.length ? d.hosts.map(h => `<label class="lan-h ${h.host === lanHost ? 'on' : ''}" title="${esc(h.note || h.iface || '')}"><input type="radio" name="lan-h" value="${esc(h.host)}" ${h.host === lanHost ? 'checked' : ''}><span class="lan-k">${esc(h.kind || h.iface || 'сеть')}</span><code>${esc(url(h.host))}</code><button class="btn xs" data-lancp="${esc(url(h.host))}">копировать</button></label>`).join('')
    : '<div class="warn">Компьютер не подключён к локальной сети</div>';
  const pass = lanShowPass ? esc(s.password) : '•'.repeat(s.password.length);
  $('#lan-body').innerHTML = `
    <div class="st-row"><span>Состояние</span><span>${st}</span></div>
    <div class="lan-grid">
      <div class="lan-info">
        <div class="lan-sec">Адрес хаба</div>
        <div class="lan-hosts">${hosts}</div>
        <div class="lan-sec">Вход</div>
        <div class="lan-kv"><span>Логин</span><input id="lan-user" value="${esc(s.user)}" spellcheck="false" autocomplete="off"></div>
        <div class="lan-kv"><span>Пароль</span><code class="lan-pass">${pass}</code>
          <button class="btn xs" id="lan-eye">${lanShowPass ? 'скрыть' : 'показать'}</button><button class="btn xs" data-lancp="${esc(s.password)}">копировать</button><button class="btn xs" id="lan-newpass" title="старый пароль и все входы с телефонов перестанут действовать">новый</button></div>
        <div class="lan-kv"><span>Порт</span><input id="lan-port" type="number" min="1024" max="65535" value="${s.port}"></div>
        <div class="lan-kv"><span>Сертификат</span><code class="lan-fp" title="SHA-256 — браузер покажет его в подробностях сертификата">${esc(d.fingerprint)}</code></div>
      </div>
      <div class="lan-qr">${lanHost ? `<img alt="QR-код для приложения" src="/api/lan/qr?host=${encodeURIComponent(lanHost)}&v=${encodeURIComponent(s.password + s.port + s.user)}">` : ''}
        <div class="mute">Наведите камеру iPhone — откроется servstat и сам заполнит адрес, логин и пароль, а сертификат хаба запомнит. Если приложение стоит в LiveContainer — отсканируйте из самого приложения (Настройки → «Сканировать QR-код хаба») или скопируйте ссылку и вставьте там.</div>
        ${lanHost ? `<button class="btn xs" data-lancp="${esc(d.hosts.find(h => h.host === lanHost)?.link || '')}">копировать ссылку для приложения</button>` : ''}</div>
    </div>
    <div class="mute st-note">В браузере телефона откройте адрес и введите логин и пароль. Браузер предупредит, что сертификат не проверен: его выдал сам хаб — сверьте отпечаток в подробностях и продолжайте. При первом включении macOS может спросить, разрешить ли входящие подключения для srvhub, — разрешите. Пароль даёт полный доступ ко всем серверам: не включайте в общественных Wi-Fi. Адрес по имени компьютера не меняется, когда роутер выдаёт новый IP.</div>`;
  $$('#lan-body [name=lan-h]').forEach(r => r.onchange = () => { lanHost = r.value; lanDraw() });
  $$('#lan-body [data-lancp]').forEach(b => b.onclick = e => { e.preventDefault(); navigator.clipboard.writeText(b.dataset.lancp).then(() => toast('скопировано'), () => toast('не удалось скопировать', true)) });
  $('#lan-eye').onclick = () => { lanShowPass = !lanShowPass; lanDraw() };
  $('#lan-newpass').onclick = async () => {
    if (!await ask('Создать новый пароль? Телефонам придётся войти заново или отсканировать новый QR.')) return;
    try { lanSt = await send('POST', '/api/lan/password'); lanShowPass = true; lanDraw(); toast('пароль изменён') } catch (e) { toast(e.message, true) }
  };
  $('#lan-user').onchange = () => lanPut({user: $('#lan-user').value});
  $('#lan-port').onchange = () => lanPut({port: +$('#lan-port').value});
}
async function lanPut(patch){
  const s = lanSt.settings;
  try { lanSt = await send('PUT', '/api/lan', {enabled: s.enabled, port: s.port, user: s.user, ...patch}); lanDraw(); if (lanSt.err) toast(lanSt.err, true) } catch (e) { toast(e.message, true); lanDraw() }
}
$('#lan-on').onchange = e => lanPut({enabled: e.target.checked});

// ---------- резервная копия хаба ----------
async function hbLoad(srv){
  let r; try { r = await api('/api/hubbackup' + (srv ? '?server=' + encodeURIComponent(srv) : '')) } catch (e) { $('#hb-st').textContent = e.message; return }
  const c = r.cfg, sel = srv || c.server;
  $('#hb-on').checked = c.on; $('#hb-time').value = c.time || '04:30';
  $('#hb-srv').innerHTML = '<option value="">— выберите —</option>' + (S.fleet?.servers || []).map(s => `<option value="${s.id}"${s.id === sel ? ' selected' : ''}>${esc(s.name)}</option>`).join('');
  $('#hb-passst').innerHTML = r.hasPass ? '<span class="ok">задан</span> — оставьте поле пустым, чтобы не менять' : '<span class="warn">не задан</span>';
  $('#hb-st').innerHTML = r.running ? 'делаю копию…' : c.last ? (c.lastErr ? `<span class="bad">последняя попытка ${fAgo(c.last)}: ${esc(c.lastErr)}</span>` : `<span class="ok">последняя копия ${fAgo(c.last)}</span>${c.lastSize ? ' · ' + fB(c.lastSize) : ''}`) : 'копий ещё не было';
  const fs = r.remote?.files || [];
  $('#hb-list').innerHTML = sel ? (r.remoteErr ? `<div class="mute st-note">копии на сервере: ${esc(r.remoteErr)}</div>` : fs.length ? `<table class="hb-t"><tbody>${fs.map(f => `<tr><td class="mono">${esc(f.name)}</td><td class="mute">${new Date(f.mtime).toLocaleString('ru-RU')}</td><td class="mute">${fB(f.size)}</td>
    <td><a class="btn xs" href="/api/hubbackup/file?server=${encodeURIComponent(sel)}&name=${encodeURIComponent(f.name)}" download>Скачать</a> <button class="btn xs" data-hbres="${esc(f.name)}">Восстановить</button></td></tr>`).join('')}</tbody></table>` : '<div class="mute st-note">на этом сервере копий пока нет</div>') : '';
}
$('#hb-srv').onchange = e => hbLoad(e.target.value);
$('#hb-save').onclick = async () => {
  const pass = $('#hb-pass').value;
  try { await send('POST', '/api/hubbackup', {on: $('#hb-on').checked, server: $('#hb-srv').value, time: $('#hb-time').value, pass: pass || null}); $('#hb-pass').value = ''; toast('сохранено'); hbLoad() } catch (e) { toast(e.message, true) }
};
$('#hb-now').onclick = async () => {
  const b = $('#hb-now'); b.disabled = true; $('#hb-st').textContent = 'делаю копию…';
  try { const r = await send('POST', '/api/hubbackup/now'); toast(`копия отправлена: ${fB(r.size)}`) } catch (e) { toast(e.message, true) }
  b.disabled = false; hbLoad($('#hb-srv').value);
};
async function hbRestore(body, q){
  const pass = await askPass('Пароль копии'); if (!pass) return;
  if (!await ask('Заменить нынешние данные хаба данными из копии? Нынешние отложатся в папку before-restore-…, хаб перезапустится.')) return;
  toast('проверяю копию…');
  try {
    const r = await api('/api/hubbackup/restore' + (q || ''), {method: 'POST', headers: {'X-Agent': '1', 'X-Backup-Pass': encodeURIComponent(pass)}, body});
    toast(`копия верная (${r.files} файлов) — хаб перезапускается…`);
    setTimeout(() => location.reload(), 6000);
  } catch (e) { toast(e.message, true) }
}
document.addEventListener('click', e => { const b = e.target.closest('[data-hbres]'); if (b) hbRestore(null, `?server=${encodeURIComponent($('#hb-srv').value)}&name=${encodeURIComponent(b.dataset.hbres)}`) });
$('#hb-file').onclick = () => $('#hb-fin').click();
$('#hb-fin').onchange = e => { const f = e.target.files[0]; e.target.value = ''; if (f) hbRestore(f) };

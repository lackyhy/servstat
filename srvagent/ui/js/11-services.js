// ---------- СЕРВИСЫ ----------
function renderServices(){
  const mode = segVal('#sv-seg'), q = $('#sv-q').value.trim().toLowerCase();
  let rows = S.services.filter(s => mode === 'all' || (mode === 'active' && s.active === 'active') || (mode === 'failed' && s.active === 'failed') || (mode === 'enabled' && s.enabled === 'enabled'));
  if (q) rows = rows.filter(s => (s.unit + ' ' + s.desc + ' ' + (s.pkg || '')).toLowerCase().includes(q));
  const orig = $('#sv-orig').value;
  if (orig) rows = rows.filter(s => (s.origin || 'system') === orig);
  const failed = S.services.filter(s => s.active === 'failed').length, mine = rows.filter(s => s.origin === 'user').length;
  $('#sv-n').innerHTML = `${rows.length} из ${S.services.length}${mine && orig !== 'user' ? ` · <span class="svc-usr">${mine} ваших</span>` : ''}${failed ? ` · <span class="bad">${failed} упали</span>` : ''}`;
  $('#sv-tbl').innerHTML = table('svc', [
    {k:'u', t:'Сервис', f: s => `<b class="${s.origin === 'user' ? 'svc-usr' : s.origin === 'system' ? 'svc-sys' : ''}" title="${s.origin === 'user' ? 'поставлен вами' : 'штатный сервис системы'}${s.pkg ? ' · пакет ' + esc(s.pkg) : ''}${s.path ? ' · ' + esc(s.path) : ''}">${esc(s.unit.replace(/\.service$/, ''))}</b>`, s: s => s.unit},
    {k:'a', t:'Состояние', f: s => `<span class="tag ${s.active === 'active' ? 'ok' : s.active === 'failed' ? 'bad' : ''}">${s.active}</span> <span class="mute">${esc(s.sub)}</span>`, s: s => s.active},
    {k:'e', t:'Автозапуск', f: s => `<span class="${s.enabled === 'enabled' ? 'ok' : 'mute'}">${esc(s.enabled || '')}</span>`, s: s => s.enabled},
    {k:'pid', t:'PID', n:1, f: s => s.pid ? `<span class="f" data-pid="${s.pid}">${s.pid}</span>` : '', s: s => s.pid},
    {k:'m', t:'Память', n:1, f: s => s.mem ? fB(s.mem) : '', s: s => s.mem},
    {k:'r', t:'Рестарты', n:1, f: s => s.restarts ? `<span class="warn">${s.restarts}</span>` : '', s: s => s.restarts},
    {k:'since', t:'С', f: s => `<span class="mute">${esc((s.since || '').replace(/^\w+ /, ''))}</span>`},
    {k:'d', t:'Описание', f: s => `<span class="mute">${esc(s.desc)}</span>`, cls:'ell'},
  ], rows, {sort: {k:'u', d:'asc'}, row: s => `class="click" data-unit="${esc(s.unit)}"`});
  $('#lg-units').innerHTML = S.services.filter(s => s.load !== '-').map(s => `<option value="${esc(s.unit)}">`).join('');
}
async function openService(unit){
  drawer(unit, '<div class="empty">загрузка…</div>');
  const btn = (a, cls) => `<button class="btn sm ${cls || ''}" data-act="${a}">${a}</button>`;
  let d; try { d = await api('api/service?unit=' + encodeURIComponent(unit)) } catch (e) { $('#dr-b').innerHTML = `<div class="bad">${esc(e.message)}</div>`; return }
  $('#dr-b').innerHTML = `<div class="tools">${btn('restart', 'pri')}${btn('reload')}${btn('stop', 'danger')}${btn('start')}${btn('enable')}${btn('disable')}<span class="sp"></span><button class="btn sm danger" id="sv-rm" title="остановить, убрать из автозапуска и переложить unit-файл в /var/lib/srvagent/removed-units (можно вернуть)">удалить сервис</button><button class="btn sm" id="sv-logs">логи →</button></div><pre class="log">${hlLog(d.status)}</pre>`;
  $('#sv-logs').onclick = () => { closeDrawer(); setSeg('#lg-seg', 'journal'); $('#lg-unit').value = unit; setTab('logs'); loadLogs() };
  $('#sv-rm').onclick = async () => {
    const s = S.services.find(x => x.unit === unit) || {};
    const pkg = s.pkg ? `\n\nЮнит из пакета ${s.pkg} — агент его не удалит, удаляйте пакетом.` : '';
    if (!await ask(`Удалить сервис ${unit}?\n\nОн будет остановлен и убран из автозапуска, unit-файл переложен в /var/lib/srvagent/removed-units (оттуда можно вернуть). Программа и её данные остаются на диске.${pkg}`)) return;
    try {
      const r = await post('api/service', {unit, action: 'remove'});
      drawer(unit + ' — удалён', `<pre class="log">${esc(r.output || 'готово')}</pre>`);
      toast(`${unit}: удалён`);
      if (typeof loadServices === 'function') loadServices();
    } catch (e) { toast(e.message, true) }
  };
  $$('[data-act]', $('#dr-b')).forEach(b => b.onclick = async () => {
    const a = b.dataset.act;
    const danger = /ssh/.test(unit) && (a === 'stop' || a === 'disable') ? '\n\nВНИМАНИЕ: это SSH — можно потерять доступ к серверу!' : '';
    if (!await ask(`systemctl ${a} ${unit}?${danger}`)) return;
    try { await post('api/service', {unit, action: a}); toast(`${a} ${unit}: ok`); setTimeout(() => openService(unit), 800) } catch (e) { toast(e.message, true) }
  });
}

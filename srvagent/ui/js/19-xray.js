// ---------- XRAY ----------
function fExp(ms){
  if (!ms) return '<span class="dim">бессрочно</span>';
  if (ms < 0) return `<span class="mute">${Math.round(-ms / 86400000)} дн. с первого подключения</span>`;
  const d = Math.floor((ms - Date.now()) / 86400000);
  return d < 0 ? `<span class="bad">истёк ${new Date(ms).toLocaleDateString('ru-RU')}</span>` : `<span class="${d < 3 ? 'warn' : ''}">до ${new Date(ms).toLocaleDateString('ru-RU')} (${d} дн.)</span>`;
}
function renderXray(){
  const r = S.xray, el = $('#xr-body'); if (!r) return;
  if (!r.found){ el.innerHTML = '<div class="card empty">Xray на сервере не запущен</div>'; $('#xr-n').textContent = ''; return }
  const q = $('#xr-q').value.trim().toLowerCase();
  let us = r.users.filter(u => $('#xr-off').checked || u.enable || u.online);
  if ($('#xr-on').checked) us = us.filter(u => u.online);
  if (q) us = us.filter(u => [u.email, ...u.inbounds, ...Object.keys(u.ips || {})].join(' ').toLowerCase().includes(q));
  const tot = r.users.reduce((a, u) => ({t: a.t + u.today, m: a.m + u.month}), {t: 0, m: 0});
  $('#xr-n').textContent = `${us.length} из ${r.users.length} · ${r.panel} · ${r.version || ''}`;
  const kpi = (label, v, sub, cls) => `<div class="card kpi"><h3>${label}</h3><div class="v ${cls || ''}">${v}</div><div class="s">${subParts(sub)}</div></div>`;
  const ins = r.inbounds;
  el.innerHTML = `<div class="grid g-kpi" style="margin-bottom:12px">
      ${kpi('Онлайн', `<span class="${r.online ? 'ok' : ''}">${r.online}</span>`, `из ${r.users.filter(u => u.enable).length} активных · ${r.users.reduce((a, u) => a + (u.sessions || 0), 0)} сессий`)}
      ${kpi('Соединений', fN(ins.reduce((a, x) => a + x.conns, 0)), `с ${ins.reduce((a, x) => a + x.srcIps, 0)} IP на ${ins.length} входящих`)}
      ${kpi('Трафик сегодня', fB(tot.t), `с начала месяца ${fB(tot.m)} · считает агент`)}
      ${kpi('Всего через xray', fB(r.users.reduce((a, u) => a + u.up + u.down, 0)), r.panel === '3x-ui' ? 'по данным 3x-ui' : 'с запуска xray')}
    </div>
    ${r.err || r.hint ? `<div class="card warn" style="margin-bottom:12px;font-size:13px">${esc(r.err || r.hint)}</div>` : ''}
    <div class="card" style="margin-bottom:12px"><h3>Пользователи</h3><div class="tw">${table('xr-u', [
      {k:'e', t:'Пользователь', f: u => `<span class="dot ${u.online ? 'running' : ''}" style="display:inline-block;margin:0 6px 0 0"></span><b class="${u.enable ? '' : 'dim'}">${esc(u.email)}</b>${u.enable ? '' : ' <span class="tag">выкл</span>'}`, s: u => u.email},
      {k:'ip', t:'Онлайн с IP', f: u => u.online ? Object.entries(u.ips || {}).sort((a, b) => b[1] - a[1]).map(([ip, ts]) => `<span class="f" data-f="host ${esc(ip)}" title="последний раз ${fAgo(ts * 1000)}">${priv(ip)}</span><span class="dim"> ${fDur(Date.now() / 1000 - ts)}</span>`).join('<br>') : (u.lastOnline ? `<span class="dim">был ${fAgo(u.lastOnline)}</span>` : '<span class="dim">—</span>'), cls: 'mono'},
      {k:'ss', t:'Сессий', n:1, f: u => u.sessions || '', s: u => u.sessions || 0},
      {k:'in', t:'Входящие', f: u => `<span class="mute" title="${esc(u.inbounds.join(', '))}">${u.inbounds.length || '<span class=dim>—</span>'}</span>`},
      {k:'td', t:'Сегодня', n:1, f: u => u.today ? fB(u.today) : '<span class="dim">0</span>', s: u => u.today},
      {k:'mo', t:'За месяц', n:1, f: u => u.month ? fB(u.month) : '<span class="dim">0</span>', s: u => u.month},
      {k:'tt', t:'Всего ↓ / ↑', n:1, f: u => `${fB(u.down)} <span class="dim">/ ${fB(u.up)}</span>`, s: u => u.up + u.down},
      {k:'lim', t:'Лимит', n:1, f: u => u.total ? `<span class="${(u.up + u.down) / u.total > .9 ? 'warn' : ''}">${fB(u.up + u.down)} из ${fB(u.total)}</span>` : '<span class="dim">∞</span>', s: u => u.total ? (u.up + u.down) / u.total : -1},
      {k:'ex', t:'Срок', f: u => fExp(u.expiry), s: u => u.expiry || 9e15},
    ], us, {sort: {k: 'td', d: 'desc'}, keep: !sorts['xr-u']})}</div></div>
    <div class="card"><h3>Входящие (inbounds)</h3><div class="tw">${table('xr-i', [
      {k:'t', t:'Тег', f: x => `<b>${esc(x.remark || x.tag)}</b>${x.remark ? ` <span class="dim">${esc(x.tag)}</span>` : ''}${x.enable ? '' : ' <span class="tag">выкл</span>'}`},
      {k:'p', t:'Протокол', f: x => esc(x.protocol)},
      {k:'port', t:'Порт', n:1, f: x => fx('port ' + x.port, x.port), s: x => x.port},
      {k:'c', t:'Клиентов', n:1, f: x => x.clients, s: x => x.clients},
      {k:'cn', t:'Соединений', n:1, f: x => x.conns ? `<b>${x.conns}</b> <span class="dim">с ${x.srcIps} IP</span>` : '<span class="dim">0</span>', s: x => x.conns},
      {k:'tr', t:'Трафик ↓ / ↑', n:1, f: x => `${fB(x.down)} <span class="dim">/ ${fB(x.up)}</span>`, s: x => x.up + x.down},
    ], ins, {sort: {k: 'cn', d: 'desc'}})}</div></div>
    <div class="mute" style="font-size:12px;margin-top:8px">«Сегодня» и «за месяц» агент считает сам по счётчикам ${r.panel === '3x-ui' ? '3x-ui' : 'xray'} с момента своего обновления. Клик по IP — фильтр трафика.</div>`;
}
['#xr-q', '#xr-on', '#xr-off'].forEach(sel => $(sel).addEventListener('input', () => renderXray()));

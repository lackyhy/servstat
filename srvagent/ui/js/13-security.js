// ---------- БЕЗОПАСНОСТЬ ----------
// ---------- аудит ----------
const AU_ORDER = {bad: 0, warn: 1, info: 2, ok: 3};
const AU_MARK = {bad: '✗', warn: '!', info: 'i', ok: '✓'};
async function loadAudit(fresh){
  try { S.audit = await api('api/audit' + (fresh ? '?fresh=1' : '')); renderAudit() }
  catch (e) { $('#au').innerHTML = `<div class="bad">${esc(e.message)}</div>` }
}
function renderAudit(){
  const r = S.audit; if (!r) return;
  const cls = r.score >= 85 ? 'ok' : r.score >= 60 ? 'warn' : 'bad';
  $('#au-meta').innerHTML = `оценка <b class="${cls}">${r.score}</b>/100 · проблем ${r.bad} · предупреждений ${r.warn} · ${fAgo(r.t)}`;
  const items = [...r.items].sort((a, b) => AU_ORDER[a.status] - AU_ORDER[b.status]);
  const row = it => `<div class="aurow ${it.status}"><span class="aum">${AU_MARK[it.status]}</span><div class="aub"><div class="aut"><span class="mute">${esc(it.group)} ·</span> ${esc(it.title)}</div>${it.detail ? `<div class="aud">${esc(it.detail)}</div>` : ''}${it.hint && it.status !== 'ok' ? `<div class="auh">${esc(it.hint)}</div>` : ''}</div>${it.fix ? `<button class="btn sm ${it.status === 'bad' ? 'pri' : ''}" data-aufix="${esc(it.fix)}" data-autitle="${esc(it.fixTitle)}">исправить</button>` : ''}</div>`;
  const bad = items.filter(i => i.status !== 'ok'), ok = items.filter(i => i.status === 'ok');
  $('#au').innerHTML = (bad.length ? bad.map(row).join('') : '<div class="ok" style="padding:6px 0">Проблем не найдено.</div>') +
    (ok.length ? `<details class="auok"><summary class="mute">в порядке: ${ok.length}</summary>${ok.map(row).join('')}</details>` : '');
  $$('[data-aufix]', $('#au')).forEach(b => b.onclick = async () => {
    if (!await ask(`${b.dataset.autitle}?\n\nКоманды выполнятся на сервере от root, ход будет виден в окне справа.`)) return;
    try { const j = await post('api/audit/fix', {id: b.dataset.aufix}); auditJob(j.job) } catch (e) { toast(e.message, true) }
  });
}
function auditJob(id){
  drawer('Аудит', '<pre class="log" id="aj-out" style="max-height:none;min-height:50vh"></pre><div class="mute" id="aj-st" style="margin-top:8px"></div>');
  const poll = async () => {
    try {
      const j = await api('api/jobs/' + id);
      $('#dr-t').textContent = j.title;
      const out = $('#aj-out'); if (!out) return;
      out.innerHTML = j.lines.map(l => `<span class="${/✗|error|failed|ошибк|E:/i.test(l) ? 'e' : /✓/.test(l) ? 'ok' : ''}">${esc(l)}</span>`).join('\n');
      out.scrollTop = out.scrollHeight;
      if (j.done){ clearInterval(S.drTimer); $('#aj-st').innerHTML = j.ok ? '<span class="ok">✓ готово</span>' : `<span class="bad">✗ ${esc(j.err || 'ошибка')}</span>`; loadAudit(true) }
    } catch (e) { $('#aj-st').textContent = e.message }
  };
  poll(); S.drTimer = setInterval(poll, 1000);
}
$('#au-go').onclick = () => { $('#au').innerHTML = '<span class="dim">проверяю…</span>'; loadAudit(true) };

async function loadSecurity(){
  if (!S.audit) loadAudit();
  const [ssh, fw, f2] = await Promise.all([api('api/ssh?hours=' + $('#sc-h').value), S.fw ? Promise.resolve(S.fw) : api('api/firewall'), api('api/fail2ban').catch(e => ({available: true, error: e.message, jails: [], banned: [], events: [], days: [], top: []}))]);
  S.ssh = ssh; S.fw = fw; S.f2b = f2; renderSecurity();
}
function fSec(n){ if (n < 0) return 'навсегда'; if (n >= 86400 && n % 86400 === 0) return n / 86400 + 'д'; if (n >= 3600 && n % 3600 === 0) return n / 3600 + 'ч'; if (n >= 60 && n % 60 === 0) return n / 60 + 'м'; return n + 'с' }
function f2bBanned(ip){ return (S.f2b?.banned || []).find(b => b.ip === ip) }
function f2bCell(ip, prefJail){
  const f = S.f2b; if (!f || !f.available || !f.running) return '';
  const b = f2bBanned(ip);
  if (b) return `<span class="tag bad" title="до ${b.until ? new Date(b.until).toLocaleString() : '?'}">в бане · ${esc(b.jail)}</span> <button class="btn xs" data-f2b="unban" data-jail="${esc(b.jail)}" data-ip="${esc(ip)}">разбанить</button>`;
  const jail = f.jails.find(j => j.name === prefJail) || f.jails[0];
  return jail ? `<button class="btn xs danger" data-f2b="ban" data-jail="${esc(jail.name)}" data-ip="${esc(ip)}" title="забанить в ${esc(jail.name)}">бан</button>` : '';
}
async function f2bDo(action, jail, ip, force){
  try { await post('api/fail2ban', {action, jail, ip, force: !!force}); toast(`${ip}: ${action === 'ban' ? 'забанен' : 'разбанен'}`) }
  catch (e) {
    if (/SSH-сессии/.test(e.message) && await ask(e.message + '\n\nВсё равно забанить?')) return f2bDo(action, jail, ip, true);
    toast(e.message, true); return;
  }
  try { S.f2b = await api('api/fail2ban'); renderSecurity() } catch {}
}
document.addEventListener('click', e => { const b = e.target.closest('[data-f2b]'); if (b){ e.stopPropagation(); f2bDo(b.dataset.f2b, b.dataset.jail, b.dataset.ip) } }, true);
function renderF2B(){
  const f = S.f2b, el = $('#f2b'); if (!f) return;
  if (!f.available){ el.innerHTML = '<div class="dim">fail2ban на сервере не установлен</div>'; $('#f2b-meta').textContent = ''; return }
  $('#f2b-meta').innerHTML = f.running ? `<span class="ok">работает</span> · v${esc(f.version)}` : `<span class="bad">не запущен</span>${f.error ? ' · ' + esc(f.error) : ''}`;
  const warns = f.jails.flatMap(j => (j.warnings || []).map(w => `<div class="alertbox"><b>Jail «${esc(j.name)}» не работает как надо.</b> ${esc(w)}</div>`)).join('');
  const kpi = (label, v, sub, cls) => `<div class="card kpi" style="background:var(--panel2)"><h3>${label}</h3><div class="v ${cls || ''}">${v}</div><div class="s">${subParts(sub)}</div></div>`;
  const totalBanned = f.jails.reduce((a, j) => a + j.totalBanned, 0);
  const days = f.days || [], mx = Math.max(1, ...days.map(d => d.bans));
  const banned = table('f2b-banned', [
    {k:'ip', t:'IP', f: b => fx('host ' + b.ip, '<b>' + esc(b.ip) + '</b>'), s: b => b.ip},
    {k:'j', t:'Jail', f: b => `<span class="tag">${esc(b.jail)}</span>`, s: b => b.jail},
    {k:'a', t:'Забанен', f: b => b.at ? `<span class="mute">${fDT(b.at)}</span>` : '', s: b => b.at},
    {k:'u', t:'Осталось', f: b => b.until ? (b.until > Date.now() ? fDur((b.until - Date.now()) / 1000) : 'истекает') : '<span class="dim">навсегда?</span>', s: b => b.until},
    {k:'x', t:'', f: b => `<button class="btn xs" data-f2b="unban" data-jail="${esc(b.jail)}" data-ip="${esc(b.ip)}">разбанить</button>`},
  ], f.banned, {sort: {k:'a', d:'desc'}, empty: 'сейчас никого нет в бане'});
  const jails = table('f2b-jails', [
    {k:'n', t:'Jail', f: j => `<b>${esc(j.name)}</b>${(j.warnings || []).length ? ' <span class="tag bad">не видит логи</span>' : ''}`},
    {k:'r', t:'Правило', f: j => `<span class="mute">${j.maxRetry} попыток за ${fSec(j.findTime)} → бан на ${fSec(j.banTime)}</span>`},
    {k:'f', t:'Неудачи', n:1, f: j => `${j.curFailed} <span class="dim">/ ${fN(j.totalFailed)}</span>`},
    {k:'b', t:'Баны', n:1, f: j => `<b>${j.curBanned}</b> <span class="dim">/ ${fN(j.totalBanned)}</span>`},
    {k:'s', t:'Источник', f: j => `<span class="mute">${esc(j.source)}</span>`, cls:'ell'},
  ], f.jails);
  const top = table('f2b-top', [
    {k:'ip', t:'IP', f: t => fx('host ' + t.ip, esc(t.ip)), s: t => t.ip},
    {k:'b', t:'Банов / попыток', n:1, f: t => `<b>${t.bans}</b> <span class="dim">/ ${t.found}</span>`, s: t => t.bans},
    {k:'l', t:'Последний раз', f: t => `<span class="mute" title="${esc((t.jails || []).join(', '))}">${fAgo(t.last)}</span>`, s: t => t.last},
    {k:'x', t:'', f: t => f2bCell(t.ip, (t.jails || [])[0])},
  ], f.top, {sort: {k:'b', d:'desc'}, empty: 'в логах за 30 дней событий нет'});
  const evs = table('f2b-ev', [
    {k:'t', t:'Когда', f: e => `<span class="mute">${fDT(e.ts)}</span>`},
    {k:'a', t:'', f: e => `<span class="tag ${/Ban/.test(e.action) ? 'bad' : 'ok'}">${esc(e.action)}</span>`},
    {k:'ip', t:'IP', f: e => fx('host ' + e.ip, esc(e.ip))},
    {k:'j', t:'Jail', f: e => `<span class="mute">${esc(e.jail)}</span>`},
  ], f.events, {keep: true, empty: 'событий нет'});
  el.innerHTML = warns + `
    <div class="grid g-kpi">${kpi('В бане сейчас', f.banned.length, f.jails.map(j => `${esc(j.name)}: ${j.curBanned}`).join(' · '), f.banned.length ? 'warn' : '')}${kpi('Банов за 24 ч', f.bans24h, `найдено попыток: ${f.found24h}`)}${kpi('Банов всего', fN(totalBanned), 'с запуска fail2ban')}${kpi('История', days.reduce((a, d) => a + d.bans, 0), 'банов за 14 дней (по логам)')}</div>
    <div class="sec">Банов в день, 14 дней</div>
    <div class="hbars f2" style="height:60px">${days.map(d => `<i style="height:${d.bans / mx * 100}%" title="${d.day}: банов ${d.bans}, попыток ${d.found}"></i>`).join('')}</div>
    <div class="note" style="display:flex;justify-content:space-between"><span>${esc(days[0]?.day || '')}</span><span>макс ${mx} в день</span><span>сегодня</span></div>
    <div class="grid g2" style="margin-top:12px">
      <div><div class="sec" style="margin-top:0">Сейчас в бане</div><div class="tw mid">${banned}</div>
        <div class="tools" style="margin-top:10px"><select id="f2b-jail">${f.jails.map(j => `<option>${esc(j.name)}</option>`).join('')}</select><input type="text" id="f2b-ip" placeholder="IP или подсеть" style="width:200px;font-family:var(--mono)"><button class="btn sm danger" id="f2b-ban">забанить</button></div></div>
      <div><div class="sec" style="margin-top:0">Jail'ы</div><div class="tw">${jails}</div></div>
    </div>
    <div class="grid g2" style="margin-top:12px">
      <div><div class="sec" style="margin-top:0">Кого банят чаще всего (30 дней)</div><div class="tw mid">${top}</div></div>
      <div><div class="sec" style="margin-top:0">Последние баны и разбаны</div><div class="tw mid">${evs}</div></div>
    </div>`;
  $('#f2b-ban').onclick = () => { const ip = $('#f2b-ip').value.trim(); if (ip) f2bDo('ban', $('#f2b-jail').value, ip) };
  $('#f2b-ip').onkeydown = e => { if (e.key === 'Enter') $('#f2b-ban').click() };
}
function renderSecurity(){
  if (S.f2b && S.f2bShown !== S.f2b){ S.f2bShown = S.f2b; renderF2B() }
  const r = S.ssh; if (!r) return;
  const pub = S.ov?.public || [];
  const kpi = (label, v, sub, cls) => `<div class="card kpi"><h3>${label}</h3><div class="v ${cls || ''}">${v}</div><div class="s">${subParts(sub)}</div></div>`;
  $('#sc-kpi').innerHTML =
    kpi('Неудачных SSH', fN(r.failed), `подключений за ${r.hours} ч`, r.failed > 100 ? 'warn' : '') +
    kpi('Уникальных IP', fN(r.uniqueIps), 'пытались войти') +
    kpi('Успешных входов', r.logins.length, r.logins[0] ? `последний ${fAgo(r.logins[0].ts * 1000)}` : '—') +
    kpi('SSH-сессий сейчас', (r.sessions || []).length, 'установленных TCP') +
    kpi('Портов наружу', new Set(pub.map(p => p.proto.replace('6', '') + p.lport)).size, [...new Set(pub.map(p => p.lport))].sort((a, b) => a - b).slice(0, 12).join(' '), pub.length > 10 ? 'warn' : '');
  if (r.err) $('#sc-kpi').innerHTML += kpi('Ошибка', '!', esc(r.err), 'bad');
  const mx = Math.max(1, ...r.buckets);
  $('#sc-hist').innerHTML = r.buckets.map((v, i) => `<i style="height:${v / mx * 100}%" title="${fDT((r.from + i * r.bucketSec) * 1000)}: ${v}"></i>`).join('');
  $('#sc-hist-l').innerHTML = `<span>${fDT(r.from * 1000)}</span><span>макс ${mx} за ${fDur(r.bucketSec)}</span><span>сейчас</span>`;
  $('#sc-att').innerHTML = table('att', [
    {k:'ip', t:'IP', f: a => fx('host ' + a.ip, esc(a.ip)), s: a => a.ip},
    {k:'c', t:'Подкл.', n:1, f: a => `<b>${a.conns}</b>`, s: a => a.conns},
    {k:'u', t:'Логины', f: a => `<span class="mute">${esc((a.users || []).join(', '))}</span>`, cls:'ell'},
    {k:'f', t:'Первый', f: a => `<span class="mute">${fDT(a.first * 1000)}</span>`, s: a => a.first},
    {k:'l', t:'Последний', f: a => `<span class="mute">${fAgo(a.last * 1000)}</span>`, s: a => a.last},
    {k:'b', t:'fail2ban', f: a => f2bCell(a.ip, 'sshd')},
  ], r.attackers, {sort: {k:'c', d:'desc'}, empty: 'никто не ломился'});
  $('#sc-log').innerHTML = table('logins', [
    {k:'t', t:'Когда', f: l => `<span class="mute">${fDT(l.ts * 1000)}</span>`, s: l => l.ts},
    {k:'u', t:'Пользователь', f: l => `<b class="${l.user === 'root' ? 'warn' : ''}">${esc(l.user)}</b>`},
    {k:'ip', t:'С адреса', f: l => fx('host ' + l.ip, esc(l.ip))},
    {k:'m', t:'Метод', f: l => `<span class="tag ${l.method === 'password' ? 'warn' : 'ok'}">${esc(l.method)}</span>`},
  ], r.logins, {sort: {k:'t', d:'desc'}});
  $('#sc-ses').innerHTML = table('ses', [
    {k:'r', t:'Клиент', f: s => fhost(s.remote, s.rport, s.proto)}, {k:'l', t:'Порт', f: s => s.lport},
    {k:'p', t:'Процесс', f: s => `<span class="f" data-pid="${s.pid}">${esc(s.proc)}</span> <span class="dim">${s.pid}</span>`},
  ], r.sessions || []);
  $('#sc-pub').innerHTML = pubTable('sc-pub', pub);
  if (S.fw && S.fwShown !== S.fw){ // перерисовываем только когда правила обновились
    S.fwShown = S.fw;
    const ent = Object.entries(S.fw);
    $('#sc-fw').innerHTML = ent.length ? ent.map(([k, v], i) => `<details data-key="fw:${esc(k)}" ${det('fw:' + k, i === 0)}><summary class="mono">${esc(k)} <span class="dim">(${v.split('\n').length} строк)</span></summary><pre class="log">${esc(v || '(пусто)')}</pre></details>`).join('') : '<div class="dim">nft / iptables / ufw не найдены</div>';
  }
}
$('#sc-go').onclick = () => { S.fw = null; S.f2b = null; loadSecurity().catch(e => toast(e.message, true)) };
$('#sc-h').onchange = () => loadSecurity().catch(e => toast(e.message, true));

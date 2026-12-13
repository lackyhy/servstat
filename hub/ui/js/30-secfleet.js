// ---------- безопасность парка: ядра, обновления с CVE, SSH-ключи ----------
let SF = null;
async function secLoad(fresh){
  fbLoad();
  if (fresh) $('#sf-tiles').insertAdjacentHTML('afterbegin', '<div class="mute" id="sf-busy" style="grid-column:1/-1">опрашиваю серверы…</div>');
  try { SF = await api('/api/security' + (fresh ? '?fresh=1' : '')) } catch (e) { $('#sf-tiles').innerHTML = `<div class="bad">${esc(e.message)}</div>`; return }
  secDraw();
  // CVE подтягиваются на серверах в фоне — обновим, когда будут
  if (SF.servers.some(s => s.report?.cvePending) && S.route.page === 'security'){ clearTimeout(SF.tm); SF.tm = setTimeout(() => S.route.page === 'security' && secLoad(), 20000) }
}
const cveLink = c => `<a class="tag cve" href="https://ubuntu.com/security/${c}" target="_blank" rel="noopener">${c}</a>`;
function secKeyName(fp, comment){
  if (SF.hub[fp]) return {name: SF.hub[fp], kind: 'hub'};
  if (SF.known[fp]) return {name: SF.known[fp], kind: 'known'};
  return {name: comment || 'без подписи', kind: 'unknown'};
}
function secDraw(){
  const srv = SF.servers, ok = srv.filter(s => s.report);
  // ключи по отпечатку
  const keys = {};
  for (const s of ok) for (const k of s.report.keys || []){
    const x = keys[k.fp] ||= {fp: k.fp, comment: k.comment, at: [], last: 0, from: ''};
    if (x.at.some(a => a.id === s.id && a.user === k.user)) continue; // один ключ дважды в файле
    x.at.push({id: s.id, name: s.name, user: k.user, last: k.lastUsed, from: k.lastFrom, uses: k.uses, mtime: k.mtime, days: s.report.logDays});
    if (k.lastUsed > x.last){ x.last = k.lastUsed; x.from = k.lastFrom }
    if (!x.comment || x.comment.endsWith(')') && !k.comment.endsWith(')')) x.comment = k.comment;
  }
  const kl = Object.values(keys).map(k => ({...k, ...secKeyName(k.fp, k.comment)}));
  const unknown = kl.filter(k => k.kind === 'unknown'), stale = kl.filter(k => !k.last);
  // обновления по исходному пакету
  const ups = {};
  for (const s of ok) for (const u of s.report.updates || []){
    const g = ups[u.src || u.pkg] ||= {name: u.src || u.pkg, pkgs: new Set(), at: new Map(), cves: new Set()};
    g.pkgs.add(u.pkg); g.at.set(s.name, {id: s.id, cur: u.cur, new: u.new}); (u.cves || []).forEach(c => g.cves.add(c));
  }
  const ul = Object.values(ups).sort((a, b) => b.cves.size - a.cves.size || b.at.size - a.at.size);
  const allCve = new Set(ul.flatMap(g => [...g.cves])), kCve = new Set(ok.flatMap(s => s.report.kernel.cves || []));
  const reboot = ok.filter(s => s.report.kernel.reboot);
  const tile = (k, v, s, cls = '') => `<div class="stt ${cls}"><div class="stt-k">${k}</div><div class="stt-v">${v}</div><div class="stt-s">${s}</div></div>`;
  const pending = ok.some(s => s.report.cvePending);
  $('#sf-tiles').innerHTML = [
    tile('Нужна перезагрузка', reboot.length, reboot.length ? reboot.map(s => esc(s.name)).join(', ') + (kCve.size ? `<br>новое ядро уже установлено и закрывает ${kCve.size} CVE — до перезагрузки работает старое` : '') : 'все работают на последнем ядре', reboot.length ? 'warnb' : ''),
    tile('Обновления безопасности', ul.length, ul.length ? `пакетов на ${new Set(ul.flatMap(g => [...g.at.keys()])).size} серв.` : 'всё обновлено', ul.length ? 'warnb' : ''),
    tile('Закрывают уязвимостей', allCve.size, pending ? 'номера CVE ещё подтягиваются…' : 'CVE в обновлениях, которые не установлены'),
    tile('Неизвестные SSH-ключи', unknown.length, unknown.length ? 'не этого компьютера и не отмечены своими' : 'все ключи известны', unknown.length ? 'badb' : ''),
    tile('Ключи без входов', stale.length, `ни одного входа за время журнала (до ${Math.max(0, ...ok.map(s => s.report.logDays || 0))} дн.)`),
  ].join('');
  const errs = srv.filter(s => s.err);
  $('#sf-err').innerHTML = errs.length ? `не опрошены: ${errs.map(s => `${esc(s.name)} — ${esc(s.err)}`).join('; ')}` : '';
  // подозрительные процессы — из сводки каждого сервера (агент проверяет раз в минуту)
  const sus = (S.fleet?.servers || []).flatMap(s => (s.sum?.suspect || []).map(p => ({s, p})));
  $('#sf-susp').innerHTML = sus.length ? `<table class="stt-t sf-u"><thead><tr><th>Сервер</th><th>Процесс</th><th>Почему</th><th class="n">CPU</th><th></th></tr></thead><tbody>${sus.map(({s, p}) => `<tr><td><a href="#/s/${s.id}">${esc(s.name)}</a></td>
    <td class="mono">${esc(p.name)} <span class="mute">pid ${p.pid}${p.user ? ' · ' + esc(p.user) : ''}</span>${p.exe ? `<div class="mute sf-pk">${esc(p.exe)}</div>` : ''}</td><td class="bad">${esc(p.why)}</td><td class="n">${p.cpu ? p.cpu.toFixed(0) + '%' : ''}</td>
    <td><a class="btn sm" href="#/s/${s.id}/procs">Процессы</a></td></tr>`).join('')}</tbody></table>` : '<div class="ok">Не найдено: ни майнеров, ни программ из временных каталогов, ни процессов без файла, ни соединений на порты пулов.</div>';
  // ядра
  $('#sf-kern').innerHTML = `<table class="stt-t"><thead><tr><th>Сервер</th><th>Работает ядро</th><th>Новейшее установленное</th><th>Состояние</th></tr></thead><tbody>${ok.map(s => { const k = s.report.kernel; return `<tr><td><a href="#/s/${s.id}/security">${esc(s.name)}</a></td><td class="mono">${esc(k.running)}</td><td class="mono ${k.newest !== k.running ? 'warn' : 'mute'}">${esc(k.newest || '—')}</td>
    <td>${k.reboot ? `<span class="tag warn">нужна перезагрузка</span>${k.cves?.length ? ` <button class="tag cve sf-kc" data-kcve="${s.id}" title="уязвимости, исправленные в установленном ядре после работающего">${k.cves.length} CVE</button>` : ''} <span class="mute">${k.since ? fAgo(k.since) : ''}${k.rebootPkgs?.length ? ' · ' + esc(k.rebootPkgs.slice(0, 4).join(', ')) + (k.rebootPkgs.length > 4 ? ` и ещё ${k.rebootPkgs.length - 4}` : '') : ''}</span>` : '<span class="ok">актуально</span>'}</td></tr>` }).join('')}</tbody></table>
    <div id="sf-kcl"></div><div class="mute st-note">CVE — по журналу изменений установленного ядра (лежит на сервере). Перезагрузку сервис не делает — выберите время сами.</div>`;
  // обновления
  $('#sf-upd').innerHTML = ul.length ? `<table class="stt-t sf-u"><thead><tr><th>Пакет</th><th>Серверы</th><th>Уязвимости</th></tr></thead><tbody>${ul.map(g => `<tr><td><b class="mono">${esc(g.name)}</b>${g.pkgs.size > 1 || !g.pkgs.has(g.name) ? `<div class="mute sf-pk">${esc([...g.pkgs].slice(0, 6).join(', '))}${g.pkgs.size > 6 ? ` +${g.pkgs.size - 6}` : ''}</div>` : ''}</td>
    <td>${[...g.at].map(([n, x]) => `<a class="tag" href="#/s/${x.id}/security" title="${esc(x.cur)} → ${esc(x.new)} · установить — на вкладке «Безопасность» сервера">${esc(n)}</a>`).join(' ')}</td>
    <td class="sf-cv">${g.cves.size ? [...g.cves].slice(0, 8).map(cveLink).join(' ') + (g.cves.size > 8 ? ` <span class="mute">и ещё ${g.cves.size - 8}</span>` : '') : `<span class="mute">${pending ? '…' : 'без номеров'}</span>`}</td></tr>`).join('')}</tbody></table>
    <div class="mute st-note">Список — по последнему apt update на сервере. Установить: вкладка «Безопасность» сервера, кнопка у пункта «Есть обновления безопасности».</div>` : '<div class="ok">Обновлений безопасности нет ни на одном сервере.</div>';
  // ключи
  const order = {unknown: 0, known: 1, hub: 2};
  kl.sort((a, b) => order[a.kind] - order[b.kind] || b.at.length - a.at.length);
  $('#sf-keys').innerHTML = `<table class="stt-t sf-k"><thead><tr><th>Ключ</th><th>Где стоит (пользователь@сервер — последний вход)</th><th>Последний вход</th><th></th></tr></thead><tbody>${kl.map(k => `<tr class="${k.kind}">
    <td><div class="sf-kn">${k.kind === 'hub' ? '<span class="tag ok">этот компьютер</span> ' : k.kind === 'unknown' ? '<span class="tag bad">неизвестный</span> ' : '<span class="tag">свой</span> '}${esc(k.name)}</div>
      <div class="mono mute sf-fp" title="${esc(k.fp)}${k.kind !== 'unknown' && k.comment ? '\n' + esc(k.comment) : ''}">${esc(k.fp.slice(7, 23))}…</div></td>
    <td>${k.at.map(a => `<span class="sf-at${a.last ? '' : ' never'}" title="${a.last ? `последний вход ${new Date(a.last).toLocaleString('ru-RU')} · входов: ${a.uses}` : `входов не было за ${a.days} дн. журнала`} · файл изменён ${new Date(a.mtime).toLocaleDateString('ru-RU')}">${esc(a.user)}@${esc(a.name)} <span class="mute">${a.last ? fAgo(a.last).replace(' назад', '') : 'нет входов'}</span><button class="sf-x" data-krm="${a.id}|${esc(a.user)}|${esc(k.fp)}|${esc(a.name)}" title="удалить ключ с этого сервера">×</button></span>`).join('')}</td>
    <td class="mute">${k.last ? `${fAgo(k.last)}<div>с ${priv(k.from)}</div>` : 'не было'}</td>
    <td>${k.kind !== 'hub' ? `<button class="btn sm" data-kname="${esc(k.fp)}">${k.kind === 'known' ? 'Переименовать' : 'Это мой'}</button>` : ''}</td></tr>`).join('')}</tbody></table>
    <div class="mute st-note">Входы — по журналу sshd на сервере (обычно 30–90 дней). Удаление оставляет копию файла рядом: authorized_keys.servstat-…</div>`;
}
document.addEventListener('click', async e => {
  const kc = e.target.closest('[data-kcve]');
  if (kc){
    const s = SF.servers.find(x => x.id === kc.dataset.kcve), k = s.report.kernel, box = $('#sf-kcl');
    if (box.dataset.id === s.id){ box.innerHTML = ''; box.dataset.id = ''; return }
    box.dataset.id = s.id;
    box.innerHTML = `<div class="sf-kbox"><b>${esc(s.name)}</b>: ${esc(k.running)} → ${esc(k.newest)}, исправлено ${k.cves.length} уязвимостей<div class="sf-cvl">${k.cves.slice(0, 200).map(cveLink).join(' ')}${k.cves.length > 200 ? ` <span class="mute">и ещё ${k.cves.length - 200} — полный список в журнале изменений ядра на сервере</span>` : ''}</div></div>`;
    return;
  }
  const kn = e.target.closest('[data-kname]');
  if (kn){
    const fp = kn.dataset.kname, name = await askText('Как назвать этот ключ? Пусто — снять отметку.', SF.known[fp] || '');
    if (name === null) return;
    await send('POST', '/api/security/known', {fp, name});
    SF.known[fp] = name.trim(); if (!SF.known[fp]) delete SF.known[fp];
    secDraw(); return;
  }
  const rm = e.target.closest('[data-krm]');
  if (rm){
    const [id, user, fp, name] = rm.dataset.krm.split('|');
    if (!await ask(`Удалить SSH-ключ ${fp.slice(7, 23)}… пользователя ${user} с сервера ${name}? Входить этим ключом на ${name} станет нельзя. Копия authorized_keys останется рядом.`)) return;
    const go = async force => {
      const r = await fetch(`/api/servers/${id}/keyremove`, {method: 'POST', headers: {'Content-Type': 'application/json', 'X-Agent': '1'}, body: JSON.stringify({user, fp, force})});
      const j = await r.json().catch(() => ({}));
      if (r.ok){ toast(`ключ удалён с ${name}`); secLoad(true); return }
      if (r.status === 409 && !force && j.error && /всё равно/.test(j.error)){ if (await ask(j.error)) go(true); return }
      toast(j.error || 'не удалось', 'bad');
    };
    go(false);
  }
});

// ---------- общий бан fail2ban на весь парк ----------
async function fbLoad(){
  const box = $('#sf-fban'); if (!box) return;
  let d; try { d = await api('/api/fleetban') } catch (e) { box.innerHTML = `<div class="bad">${esc(e.message)}</div>`; return }
  const log = (d.log || []).slice().reverse();
  box.innerHTML = `<label class="fb-on"><input type="checkbox" id="fb-on" ${d.on ? 'checked' : ''}> <b>Разносить баны fail2ban на все серверы</b></label>
    <div class="mute st-note">Адрес, который fail2ban забанил за попытки входа по SSH (jail sshd или recidive) на одном сервере, раз в 2 минуты банится и на остальных (в jail sshd). Баны 3x-ipl (свои клиенты VPN сверх лимита IP) не разносятся. Не банятся адреса серверов парка, частные сети и адреса открытых SSH-сессий. Снимаются баны сами — по времени бана fail2ban каждого сервера.${d.on ? '' : ' Сейчас выключено.'}</div>
    ${d.on ? `<div class="mute" style="margin:6px 0">${d.last ? 'последний проход ' + fAgo(d.last) + ' назад' : 'первый проход скоро'} · исходных банов ${d.shared || 0} · разнесено ${d.placed || 0}</div>` : ''}
    ${log.length ? `<table class="stt-t"><thead><tr><th>Когда</th><th>Адрес</th><th>Забанен на</th><th>Разнесён на</th><th></th></tr></thead><tbody>${log.slice(0, 40).map(l => `<tr><td class="mute">${fAgo(l.t)}</td><td class="mono">${privIPs(esc(l.ip))}</td><td>${esc(l.from)}</td><td>${esc(l.to)}</td><td>${l.err ? `<span class="bad">${esc(l.err)}</span>` : '<span class="ok">забанен</span>'}</td></tr>`).join('')}</tbody></table>` : ''}`;
  $('#fb-on').onchange = async e => {
    const on = e.target.checked;
    if (on && !await ask('Включить общий бан? Адреса, забаненные fail2ban на одном сервере, будут баниться на всех серверах парка.')) { e.target.checked = false; return }
    try { await send('POST', '/api/fleetban', {on}); toast(on ? 'общий бан включён' : 'общий бан выключен') } catch (err) { toast(err.message, true) }
    fbLoad();
  };
}

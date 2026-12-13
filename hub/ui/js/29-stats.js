// ---------- статистика и рекорды ----------
let stData = null;
const stWhen = t => t ? new Date(t).toLocaleString('ru-RU', {day: 'numeric', month: 'long', year: new Date(t).getFullYear() === new Date().getFullYear() ? undefined : 'numeric', hour: '2-digit', minute: '2-digit'}) : '';
const stDay = d => d ? new Date(d + 'T12:00').toLocaleDateString('ru-RU', {day: 'numeric', month: 'long', year: 'numeric'}) : '—';
const stMon = d => d ? new Date(d + '-15T12:00').toLocaleDateString('ru-RU', {month: 'long', year: 'numeric'}) : '—';
async function statsLoad(){
  try { stData = await api('/api/stats') } catch (e) { $('#stt-tiles').innerHTML = `<div class="bad">${esc(e.message)}</div>`; return }
  statsDraw();
}
function statsDraw(){
  const d = stData; if (!d) return;
  const L = d.live || {}, srv = d.servers || [];
  const tile = (title, big, sub, cls = '') => `<div class="stt ${cls}"><div class="stt-k">${title}</div><div class="stt-v">${big}</div><div class="stt-s">${sub || ''}</div></div>`;
  const up = srv.reduce((m, s) => s.uptime > (m?.uptime || 0) ? s : m, null);
  const cores = srv.reduce((a, s) => a + (s.cores || 0), 0), ram = srv.reduce((a, s) => a + (s.memTotal || 0), 0), users = srv.reduce((a, s) => a + (s.xrayUsers || 0), 0);
  const inc = d.incidents || {}, topSrv = Object.entries(inc.byServer || {}).sort((a, b) => b[1] - a[1])[0];
  $('#stt-since').textContent = `мгновенные пики — с ${stWhen(d.since)}, остальное — по всей истории хаба`;
  $('#stt-tiles').innerHTML = [
    (() => { const b = stBest(L['total.net'], d.minPeak); return tile('Пик трафика всех серверов', b ? fBit(b.v) : '—', b ? `${stWhen(b.at)} · ${b.live ? `мгновенный, ${L['total.net'].n} серв. в сумме` : 'в среднем за минуту'}` : 'нет истории', 'acc') })(),
    tile('Мгновенный пик всех серверов', L['total.net'] ? fBit(L['total.net'].v) : '—', L['total.net'] ? `опрос раз в 3 с · ${stWhen(L['total.net'].at)}<br>отдельно: приём ${fBit(L['total.rx']?.v)}, отдача ${fBit(L['total.tx']?.v)}` : 'копится с этого момента'),
    tile('Больше всего за сутки', d.bestDayV ? fB(d.bestDayV) : '—', `все серверы · ${stDay(d.bestDay)}`),
    tile('Лучший месяц', d.bestMonthV ? fB(d.bestMonthV) : '—', stMon(d.bestMonth)),
    tile('Всего передано', fB(d.allTime), `приём + отдача по данным агентов · в этом месяце ${fB(d.month)}`),
    tile('Пик онлайн в VPN', L['total.xray']?.v ? Math.round(L['total.xray'].v) : '—', L['total.xray']?.v ? `${stWhen(L['total.xray'].at)} · клиентов в xray сейчас ${users}` : `клиентов в xray: ${users}`),
    tile('Самый долгий аптайм', up ? fDur(up.uptime) : '—', up ? esc(up.name) + ' — без перезагрузки' : ''),
    tile('Инцидентов за 30 дней', inc.total ?? 0, inc.longest ? `дольше всех: ${esc(inc.longName || '')} — ${incDur((inc.longest.end || Date.now()) - inc.longest.start)}${topSrv ? `<br>чаще всех: ${esc(topSrv[0])} (${topSrv[1]})` : ''}` : 'спокойно'),
    tile('Быстрее всего между серверами', d.speedFast ? `${d.speedFast.mbps.toFixed(0)} Мбит/с` : '—', d.speedFast ? `${esc(d.speedFast.from)} → ${esc(d.speedFast.to)}` + (d.speedSlow ? `<br>медленнее всего: ${esc(d.speedSlow.from)} → ${esc(d.speedSlow.to)}, ${d.speedSlow.mbps.toFixed(1)} Мбит/с` : '') : 'замеров ещё не было'),
    tile('Парк', `${srv.length} серв.`, `${cores} ядер · ${fB(ram)} памяти`),
  ].join('');
  // трафик по дням за 30 дней
  const days = d.days30 || [], mx = Math.max(1, ...days.map(x => x[1]));
  $('#stt-days').innerHTML = `<div class="stt-bars">${days.map(([dd, v]) => `<div class="stt-bar${dd === d.bestDay ? ' best' : ''}" title="${stDay(dd)}: ${fB(v)}"><i style="height:${Math.max(v ? 2 : 0, v / mx * 100)}%"></i></div>`).join('')}</div>
    <div class="stt-ax"><span>${stDay(days[0]?.[0])}</span><span>макс. ${fB(Math.max(...days.map(x => x[1]), 0))} в сутки</span><span>сегодня</span></div>`;
  // по серверам
  const pk = (k, id, f, hist) => { const b = stBest(L[k + ':' + id], hist); return b ? `<span title="${stWhen(b.at)} · ${b.live ? 'мгновенный (опрос раз в 3 с)' : 'в среднем за минуту'}">${f(b.v)}</span>` : '<span class="mute">—</span>' };
  const hp = (p, f) => p?.v ? `<span title="${stWhen(p.at)}">${f(p.v)}</span>` : '<span class="mute">—</span>';
  $('#stt-srv').innerHTML = `<table class="stt-t"><thead><tr><th>Сервер</th><th class="n" title="больший из мгновенного (раз в 3 с, копится с ${stWhen(d.since)}) и среднего за минуту по истории">пик трафика</th><th class="n" title="в среднем за минуту">за минуту</th><th class="n">пик CPU</th><th class="n">пик памяти</th><th class="n">макс. LA</th><th class="n">макс. диск</th><th class="n">всего</th><th class="n">в этом месяце</th><th>лучший день</th><th class="n">аптайм</th></tr></thead>
    <tbody>${srv.map(s => `<tr><td><a href="#/s/${s.id}">${esc(s.name)}</a></td><td class="n">${pk('net', s.id, fBit, s.net)}</td><td class="n">${hp(s.net, fBit)}</td><td class="n">${pk('cpu', s.id, v => v.toFixed(0) + '%', s.cpu)}</td><td class="n">${pk('mem', s.id, v => v.toFixed(0) + '%', s.mem)}</td>
      <td class="n">${pk('load', s.id, v => v.toFixed(2), s.load)}</td><td class="n">${hp(s.disk, v => v.toFixed(0) + '%')}</td><td class="n">${fB(s.total)}</td><td class="n">${fB(s.month)}</td><td class="mute">${s.bestDay ? `${stDay(s.bestDay)} — ${fB(s.bestDayV)}` : '—'}</td><td class="n mute">${s.uptime ? fDur(s.uptime) : '—'}</td></tr>`).join('')}</tbody></table>`;
  const rules = Object.entries(inc.byRule || {}).sort((a, b) => b[1] - a[1]);
  $('#stt-inc').innerHTML = rules.length ? `<div class="stt-chips">${rules.map(([r, n]) => `<span class="tag">${esc(INC_RULE[r] || r)}: <b>${n}</b></span>`).join(' ')}</div>
    <div class="stt-chips">${Object.entries(inc.byServer || {}).sort((a, b) => b[1] - a[1]).slice(0, 8).map(([n, c]) => `<span class="tag">${esc(n)}: <b>${c}</b></span>`).join(' ')}</div>` : '<div class="mute">инцидентов за 30 дней не было</div>';
}

// больший из мгновенного рекорда и пика по минутной истории
function stBest(live, hist){
  const a = live?.v ? {v: live.v, at: live.at, live: true} : null, b = hist?.v ? {v: hist.v, at: hist.at, live: false} : null;
  return !a ? b : !b ? a : a.v >= b.v ? a : b;
}

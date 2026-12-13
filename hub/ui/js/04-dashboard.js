// ключи сортировки: по умолчанию «худшее сверху»; клик по тому же заголовку таблицы — в обратную сторону
const SORT_KEYS = {
  name: s => s.name.toLowerCase(),
  alerts: s => -((s.alerts || []).length * 1000 + (s.state !== 'online') * 500),
  cpu: s => -(s.sum?.cpu || 0), mem: s => -(s.sum?.mem || 0), disk: s => -(s.sum?.diskMax || 0),
  net: s => -((s.sum?.rx || 0) + (s.sum?.tx || 0)),
  la: s => -(s.sum?.load?.[0] || 0), rx: s => -(s.sum?.rx || 0), tx: s => -(s.sum?.tx || 0),
  pub: s => -(s.sum?.public || 0), traffic: s => -(s.traffic?.used || 0),
  ping: s => s.ping ? (s.ping.loss || 0) * -1000 + (s.ping.icmp || s.ping.tun || 0) * -1 : 1e9,
  ssl: s => s.sum?.certDays ?? 1e9, cc: s => (s.geo?.cc || 'ZZ') + (s.geo?.city || ''),
  up: s => s.sum?.uptime ?? 1e12, os: s => s.sum?.os || '~', ver: s => s.sum?.version || '', state: s => s.state,
};
// ---------- дашборд ----------
function filtered(){
  let sv = S.fleet ? [...S.fleet.servers] : [];
  if (S.tag) sv = sv.filter(s => (s.tags || []).includes(S.tag));
  const q = S.q.toLowerCase();
  if (q) sv = sv.filter(s => [s.name, s.host, s.sum?.hostname, s.sum?.os, ...(s.sum?.ips || []).map(i => i.ip), ...(s.sum?.domains || []).map(d => d.name), ...(s.tags || [])].join(' ').toLowerCase().includes(q));
  const k = SORT_KEYS[S.sort] || SORT_KEYS.name, dir = S.sortRev ? -1 : 1;
  sv.sort((a, b) => { const x = k(a), y = k(b); return (x < y ? -1 : x > y ? 1 : 0) * dir || a.name.localeCompare(b.name) });
  return sv;
}

function renderDash(){
  const f = S.fleet; if (!f) return;
  const tags = [...new Set(f.servers.flatMap(s => s.tags || []))].sort();
  $('#tagchips').innerHTML = tags.length ? [`<button class="chip ${S.tag ? '' : 'on'}" data-tag="">все</button>`, ...tags.map(t => `<button class="chip ${S.tag === t ? 'on' : ''}" data-tag="${esc(t)}">${esc(t)}</button>`)].join('') : '';
  const al = f.servers.flatMap(s => [...(s.alerts || []).map(a => ({s, a})), ...(s.forecast || []).filter(x => x.level === 'warn').map(x => ({s, a: 'прогноз: ' + x.text, fc: 1})), ...(s.rkn?.length ? [{s, a: 'адрес в реестре блокировок РКН'}] : []), ...(s.sum?.suspect || []).map(p => ({s, a: `подозрительный процесс ${p.name}: ${p.why}`}))]);
  $('#alertsCard').style.display = al.length ? '' : 'none';
  $('#alertsCard').classList.toggle('folded', S.alertsFolded);
  $('#alertsCnt').textContent = al.length;
  $('#alerts').innerHTML = al.map(({s, a}) => `<a href="#/s/${s.id}"><span class="dot ${s.state}" style="margin-top:0"></span><b>${esc(s.name)}</b><span class="${a === 'нет связи' ? 'bad' : 'warn'}">${privIPs(a)}</span>${s.err ? `<span class="mute mono">${privIPs(s.err)}</span>` : ''}</a>`).join('');
  const sv = filtered();
  if (!f.servers.length){
    $('#list').innerHTML = `<div class="card empty" style="padding:60px"><div style="font-size:16px;color:var(--text);margin-bottom:8px">Пока ни одного сервера</div><div>Добавьте сервер — хаб подключится по SSH, сам поставит агента и начнёт показывать метрики.</div><div style="margin-top:16px"><button class="btn pri" onclick="openEdit()">+ Добавить сервер</button></div></div>`;
    return;
  }
  if (S.view === 'table' && !isMob()) return renderTable(sv);
  if (isMob()){ $('#list').innerHTML = `<div class="mlist">${sv.map(mcard).join('')}</div>`; return }
  $('#list').innerHTML = `<div class="grid">${sv.map(card).join('')}<div class="card add" onclick="openEdit()"><div class="plus">+</div><div>Добавить сервер</div></div></div>`;
  for (const s of sv) drawSpark($(`#sp-${s.id}`), s.sum);
  if (S.menuOpen) $(`#mn-${S.menuOpen}`)?.classList.add('on');
}

function card(s){
  const x = s.sum, on = s.state === 'online';
  const cls = ['card', 'srv', s.alerts?.length && on ? 'alert' : '', (s.state === 'error' || s.state === 'noagent') ? 'down' : ''].join(' ');
  const subTxt = [x?.os, x && on ? 'up ' + fDur(x.uptime) : ''].filter(Boolean).join(' · ');
  const sub = priv(s.host + (s.port ? ':' + s.port : '')) + (subTxt ? ' · ' + esc(subTxt) : '');
  let body;
  if (x && (on || s.stale)){
    body = `
      <div class="metrics">
        <div class="metric"><div class="k">CPU${x.numCpu > 1 ? ' ×' + x.numCpu : ''}</div><div class="v ${x.cpu > 90 ? 'bad' : ''}">${fPct(x.cpu)}</div>${meter(x.cpu)}</div>
        <div class="metric"><div class="k">Память</div><div class="v ${x.mem > 90 ? 'bad' : ''}">${fPct(x.mem)}</div>${meter(x.mem)}</div>
        <div class="metric"><div class="k">Диск ${esc(x.diskMount || '')}</div><div class="v ${x.diskMax > 90 ? 'bad' : ''}">${fPct(x.diskMax)}</div>${meter(x.diskMax)}</div>
      </div>
      <canvas class="spark" id="sp-${s.id}"></canvas>
      <div class="net"><span class="in">↓ ${fBit(x.rx)}</span><span class="out">↑ ${fBit(x.tx)}</span><span>LA ${x.load.map(v => v.toFixed(2)).join(' ')}</span><span title="портов, открытых наружу">⇄ ${x.public}</span>${x.capture ? '' : '<span class="warn">захват выкл</span>'}${x.xrayOnline != null ? `<span title="клиентов xray онлайн из ${x.xrayUsers}">xray ${x.xrayOnline} онлайн</span>` : ''}${pingInline(s)}</div>
      ${trafficLine(s)}`;
    if (!on) body += `<div class="msg ${s.state === 'error' ? 'bad' : ''}">${esc(STATE[s.state])}${s.err ? ': ' + privIPs(s.err) : ''} · данные ${fAgo(s.lastOk)}</div>`;
  } else {
    body = `<div class="msg ${s.state === 'error' ? 'bad' : ''}">${s.state === 'busy' ? esc(s.busy) + '…' : esc(STATE[s.state])}${s.err ? '<br>' + privIPs(s.err) : ''}</div>`;
    if (s.state === 'error' || s.state === 'noagent') body += `<div class="mute" style="font-size:12px">${s.diag ? 'Идёт диагностика, результат —' : 'Что именно не так — в'} <a style="color:var(--acc);cursor:pointer" onclick="openLog('${s.id}')">подробном логе</a>${s.state === 'error' ? ` · вручную: <code>ssh${s.port ? ' -p ' + s.port : ''} ${priv(s.host)}</code>` : ''}</div>`;
  }
  const alerts = (s.alerts || []).filter(a => a !== 'нет связи').map(a => `<span class="tag warn">${privIPs(a)}</span>`).join(' ');
  const fc = (s.sum?.suspect?.length ? `<span class="tag bad" title="${esc(s.sum.suspect.map(p => p.name + ' (pid ' + p.pid + '): ' + p.why).join('\n'))}">подозрительный процесс</span> ` : '') + (s.rkn?.length ? `<span class="tag bad" title="в реестре блокировок РКН: ${esc(s.rkn.join(', '))} — из России этот адрес может не открываться">реестр РКН</span> ` : '') + (s.forecast || []).map(x => `<span class="tag ${x.level === 'warn' ? 'warn' : 'fc'}" title="прогноз по истории за 1–2 недели">${esc(fcShort(x))}</span>`).join(' ');
  const acts = [];
  if (on || s.stale) acts.push(`<a class="btn sm pri" href="#/s/${s.id}">Открыть</a>`, `<a class="btn sm" href="#/s/${s.id}/traffic">Трафик</a>`, `<a class="btn sm" href="#/s/${s.id}/procs">Процессы</a>`);
  if (s.state === 'noagent') acts.push(`<button class="btn sm pri" onclick="install('${s.id}')">Установить агента</button>`);
  if (s.state === 'error' || s.state === 'noagent') acts.push(`<button class="btn sm" onclick="reconnect('${s.id}')">Переподключить</button>`, `<button class="btn sm" onclick="openLog('${s.id}')">Подробный лог</button>`);
  if (s.outdated && on) acts.push(`<button class="btn sm warn" onclick="install('${s.id}')">↻ обновить агента ${esc(x.version)} → ${esc(S.fleet.agentVersion)}</button>`);
  return `<div class="${cls}">
    <div class="hd"><span class="dot ${s.state}" title="${esc(STATE[s.state])}"></span>
      <div style="min-width:0;flex:1"><div class="nm" onclick="location.hash='#/s/${s.id}'">${esc(s.name)}</div><div class="sub">${sub}</div>${s.sum?.ips?.length ? `<div class="ips">${ipChips(s)}${eyeBtn()}</div>` : ''}${s.sum?.domains?.length ? `<div class="ips">${domChips(s, 4)}</div>` : ''}</div>
      <div class="tags">${s.via ? `<span class="tag warn" title="прямое SSH-подключение не проходит — туннель идёт через сервер ${esc(s.via)}">через ${esc(s.via)}</span>` : ''}${(s.tags || []).map(t => `<span class="tag acc">${esc(t)}</span>`).join('')}</div>
      <button class="btn sm ghost" onclick="toggleMenu(event,'${s.id}')" title="действия">⋯</button>
    </div>
    <div class="menu" id="mn-${s.id}">${menuItems(s)}</div>
    ${body}
    ${alerts || fc ? `<div class="tags">${alerts}${alerts && fc ? ' ' : ''}${fc}</div>` : ''}
    <div class="acts">${acts.join('')}</div>
  </div>`;
}

// трафик тарифа: «1.2 из 3 ТБ · хватит до 24.12»
const fD = d => d ? `${d.slice(8)}.${d.slice(5, 7)}` : '';
function fGB(b){ b = +b || 0; const u = ['Б','КБ','МБ','ГБ','ТБ']; let i = 0; while (b >= 1000 && i < u.length - 1){ b /= 1000; i++ } return (i ? b.toFixed(b < 10 ? 2 : b < 100 ? 1 : 0) : b) + ' ' + u[i] }
function trafficLine(s){
  const t = s.traffic; if (!t) return '';
  const mode = {sum: '', out: ' (исходящий)', in: ' (входящий)', max: ' (большее)'}[t.mode] || '';
  const per = `период ${fD(t.start)}–${fD(t.end)}${t.partial ? `, учёт с ${fD(t.partial)}` : ''}`;
  if (!t.limit) return `<div class="tr"><span>трафик${mode}: <b>${fGB(t.used)}</b> за период · сегодня ${fGB(t.today)} · прогноз ${fGB(t.projected)} <span class="dim" title="${per}">?</span></span></div>`;
  const pct = Math.min(100, t.pct), cls = t.pct >= 90 ? 'b' : t.runsOut ? 'w' : '';
  const sd = new Date(t.start), ed = new Date(t.end), elapsed = Math.min(100, (Date.now() - sd) / (ed - sd) * 100);
  return `<div class="tr" title="${per}; прогноз на конец периода ${fGB(t.projected)}; метка — сколько периода прошло">
    <span>трафик${mode}: <b class="${cls === 'b' ? 'bad' : cls === 'w' ? 'warn' : ''}">${fGB(t.used)}</b> из ${fGB(t.limit)} (${t.pct.toFixed(0)}%) · ${t.runsOut ? `<span class="${cls === 'b' ? 'bad' : 'warn'}">кончится ~${fD(t.runsOut)}</span>` : `хватит до сброса ${fD(t.end)}`}</span>
    <div class="tbar"><i class="${cls}" style="width:${pct}%"></i><s style="left:${elapsed}%"></s></div></div>`;
}
function pingInline(s){
  const p = s.ping; if (!p) return '';
  const v = p.fake || p.icmp < 1 ? (p.tun > 0 ? `туннель ${p.tun.toFixed(0)} мс` : '') : `пинг ${p.icmp.toFixed(0)} мс`;
  if (!v && !p.loss) return '';
  return `<span class="pingl ${p.loss >= 20 ? 'bad' : p.loss > 0 ? 'warn' : ''}" onclick="openPing('${s.id}')" title="пинг и потери за час — клик">${v}${p.loss ? ` · потери ${p.loss.toFixed(0)}%` : ''}</span>`;
}

function menuItems(s){
  return `<button onclick="openEdit('${s.id}')">✎ Изменить</button>
    <button onclick="openBackups('${s.id}')">▤ Бэкапы конфигов</button>
    <button onclick="openPing('${s.id}')">≈ Пинг и потери</button>
    <button onclick="shareSrv('${s.id}')">⇪ Поделиться конфигом</button>
    <button onclick="reconnect('${s.id}')">↻ Переподключить туннель</button>
    <button onclick="openLog('${s.id}')">≡ Лог подключения</button>
    <button onclick="install('${s.id}')">↻ Установить / обновить агента</button>
    <button onclick="toggleDisabled('${s.id}')">${s.disabled ? '▶ Включить мониторинг' : '‖ Отключить мониторинг'}</button>
    <hr>
    <button onclick="removeSrv('${s.id}', true)" class="bad">✕ Удалить агента с сервера и убрать</button>
    <button onclick="removeSrv('${s.id}', false)">− Убрать из списка (агент останется)</button>`;
}

function renderTable(sv){
  const row = s => {
    const x = s.sum || {}, on = s.state === 'online';
    return `<tr class="click" onclick="location.hash='#/s/${s.id}'">
      <td><span class="dot ${s.state}" style="display:inline-block;margin:0 8px 0 0"></span><b>${esc(s.name)}</b> ${(s.tags || []).map(t => `<span class="tag acc">${esc(t)}</span>`).join(' ')}</td>
      <td><div class="ips" style="margin:0;flex-wrap:nowrap">${ipChips(s, {max: 2})}</div></td>
      <td class="mute" title="${esc([s.geo?.city, s.geo?.country, s.geo?.isp].filter(Boolean).join(' · '))}">${s.geo ? `<b class="cc">${esc(s.geo.cc)}</b> ${esc(s.geo.city || '')}` : ''}</td>
      <td class="mute">${on ? esc(STATE[s.state]) : esc(STATE[s.state]) + (s.err ? ': ' + privIPs(s.err) : '')}</td>
      <td class="n ${x.cpu > 90 ? 'bad' : ''}">${x.cpu != null ? fPct(x.cpu) : ''}</td>
      <td class="n ${x.mem > 90 ? 'bad' : ''}">${x.mem != null ? fPct(x.mem) : ''}</td>
      <td class="n ${x.diskMax > 90 ? 'bad' : ''}">${x.diskMax != null ? fPct(x.diskMax) : ''}</td>
      <td class="n">${x.load ? x.load[0].toFixed(2) : ''}</td>
      <td class="n in">${x.rx != null ? fBit(x.rx) : ''}</td>
      <td class="n out">${x.tx != null ? fBit(x.tx) : ''}</td>
      <td class="n">${x.public ?? ''}</td>
      <td class="n">${s.traffic ? `<span class="${s.traffic.pct >= 90 ? 'bad' : s.traffic.runsOut ? 'warn' : ''}" title="за период ${fD(s.traffic.start)}–${fD(s.traffic.end)}">${fGB(s.traffic.used)}${s.traffic.limit ? ' / ' + fGB(s.traffic.limit) : ''}</span>` : ''}</td>
      <td class="n">${s.ping ? `<span class="pingl ${s.ping.loss >= 20 ? 'bad' : s.ping.loss ? 'warn' : ''}" onclick="event.stopPropagation();openPing('${s.id}')">${s.ping.fake || s.ping.icmp < 1 ? (s.ping.tun > 0 ? s.ping.tun.toFixed(0) + ' мс*' : '') : s.ping.icmp.toFixed(0) + ' мс'}${s.ping.loss ? ' · ' + s.ping.loss.toFixed(0) + '%' : ''}</span>` : ''}</td>
      <td class="n">${x.certDays != null ? `<span class="${x.certDays < 0 ? 'bad' : x.certDays < 14 ? 'warn' : 'mute'}" title="${esc(x.certName || '')}">${x.certDays} дн.</span>` : ''}</td>
      <td class="mute">${x.uptime ? fDur(x.uptime) : ''}</td>
      <td class="mute">${esc(x.os || '')}</td>
      <td class="${s.outdated ? 'warn' : 'mute'}">${esc(x.version || '')}</td>
      <td>${(s.alerts || []).map(a => `<span class="tag warn">${esc(a)}</span>`).join(' ')}${(s.forecast || []).map(x => ` <span class="tag ${x.level === 'warn' ? 'warn' : 'fc'}" title="${esc(x.text)}">${esc(fcShort(x))}</span>`).join('')}${s.rkn?.length ? ' <span class="tag bad" title="в реестре блокировок РКН">реестр РКН</span>' : ''}</td></tr>`;
  };
  // прокрутку таблицы (вбок и вниз) не сбрасываем при обновлении; без изменений — не перерисовываем
  const prevTw = $('#list .card.tw'), sl = prevTw ? prevTw.scrollLeft : 0, st = prevTw ? prevTw.scrollTop : 0;
  const th = (k, t, n) => { const c = [n && 'n', k && 'srt', k && S.sort === k && 'on', k && S.sort === k && S.sortRev && 'rev'].filter(Boolean).join(' '); return `<th${c ? ` class="${c}"` : ''}${k ? ` data-sort="${k}"` : ''}>${t}</th>` };
  const tblHtml = `<div class="card tw"><table><thead><tr>${th('name', 'Сервер')}<th>IP${eyeBtn()}</th>${th('cc', 'Страна')}${th('state', 'Состояние')}${th('cpu', 'CPU', 1)}${th('mem', 'RAM', 1)}${th('disk', 'Диск', 1)}${th('la', 'LA', 1)}${th('rx', '↓', 1)}${th('tx', '↑', 1)}${th('pub', 'Наружу', 1)}${th('traffic', 'Трафик', 1)}${th('ping', 'Пинг', 1)}${th('ssl', 'SSL', 1)}${th('up', 'Аптайм')}${th('os', 'ОС')}${th('ver', 'Агент')}${th('alerts', 'Проблемы')}</tr></thead><tbody>${sv.map(row).join('')}</tbody></table></div>`;
  if ($('#list').dataset.h === tblHtml && prevTw) return;
  $('#list').dataset.h = tblHtml;
  // контейнер с полосой прокрутки не пересоздаём — меняем только содержимое таблицы,
  // иначе прокрутка и перетаскивание ползунка сбрасываются при каждом обновлении
  const prevTbl = prevTw && prevTw.querySelector('table');
  if (prevTbl){
    const tmp = document.createElement('div'); tmp.innerHTML = tblHtml;
    const nt = tmp.querySelector('table');
    if (prevTbl.tHead.innerHTML !== nt.tHead.innerHTML) prevTbl.tHead.innerHTML = nt.tHead.innerHTML;
    prevTbl.tBodies[0].innerHTML = nt.tBodies[0].innerHTML;
    if (prevTw.scrollLeft !== sl) prevTw.scrollLeft = sl;
    return;
  }
  $('#list').innerHTML = tblHtml;
  const tw = $('#list .card.tw'); if (tw){ tw.scrollLeft = sl; tw.scrollTop = st }
}

function drawSpark(cv, x){
  if (!cv || !x) return;
  const dpr = devicePixelRatio || 1, w = cv.clientWidth, h = cv.clientHeight;
  cv.width = w * dpr; cv.height = h * dpr;
  const g = cv.getContext('2d'); g.setTransform(dpr, 0, 0, dpr, 0, 0);
  const rx = x.sparkRx || [], tx = x.sparkTx || [], cpu = x.sparkCpu || [];
  const mx = Math.max(1, ...rx, ...tx) * 1.1;
  const line = (v, max, color, fill) => {
    if (v.length < 2) return;
    const X = i => i / (v.length - 1) * w, Y = val => h - 2 - val / max * (h - 4);
    g.beginPath(); v.forEach((val, i) => i ? g.lineTo(X(i), Y(val)) : g.moveTo(X(i), Y(val)));
    g.strokeStyle = color; g.lineWidth = 1.3; g.stroke();
    if (fill){ g.lineTo(w, h); g.lineTo(0, h); g.closePath(); g.globalAlpha = .13; g.fillStyle = color; g.fill(); g.globalAlpha = 1 }
  };
  g.setLineDash([2, 3]); line(cpu, 100, css('--dim'), false); g.setLineDash([]);
  line(rx, mx, css('--in'), true); line(tx, mx, css('--out'), false);
}

// таблица: клик по заголовку — сортировка, повторный — в обратную сторону
$('#list').addEventListener('click', e => {
  const th = e.target.closest('th[data-sort]'); if (!th) return;
  const k = th.dataset.sort;
  if (S.sort === k) S.sortRev = !S.sortRev; else { S.sort = k; S.sortRev = false }
  store.set('sort', S.sort); store.set('sortRev', S.sortRev);
  if (![...$('#sort').options].some(o => o.value === k)) $('#sort').insertAdjacentHTML('beforeend', `<option value="${k}" hidden>по колонке «${esc(th.textContent.trim())}»</option>`);
  $('#sort').value = k;
  renderDash();
});

// короткая подпись прогноза для карточки и таблицы
function fcShort(x){
  if (x.kind === 'disk') return `диск полон ~через ${x.days < 2 ? Math.max(1, Math.round(x.days * 24)) + ' ч' : Math.round(x.days) + ' дн.'}`;
  if (x.kind === 'mem') return `память растёт +${x.rate.toFixed(1)}%/сут`;
  if (x.kind === 'load') return `нагрузка ×${x.rate.toFixed(1)} за 3 дня`;
  return x.text;
}

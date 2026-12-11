// ---------- ПОТОК / ПАКЕТ: подробности ----------
const kvl = rows => '<dl class="kv">' + rows.filter(r => r[1] !== undefined && r[1] !== null && r[1] !== '' && !(Array.isArray(r[1]) && !r[1].length)).map(([k, v]) => `<dt>${k}</dt><dd>${v}</dd>`).join('') + '</dl>';
function appKV(a){
  if (!a) return '';
  const L = {tls: 'TLS', quic: 'QUIC (HTTP/3)', http: 'HTTP/1.x', h2c: 'HTTP/2 без TLS (h2c)', dns: 'DNS', ssh: 'SSH'};
  return kvl([
    ['Протокол', esc(L[a.l7] || a.l7)],
    ['SNI (домен)', a.sni ? fx('sni ' + a.sni, '<b>' + esc(a.sni) + '</b>') : ''],
    ['QUIC', esc(a.quicVersion)],
    ['TLS (клиент предлагает до)', esc(a.tlsOffered)], ['TLS (согласовано)', a.tlsVersion ? '<b>' + esc(a.tlsVersion) + '</b>' : ''],
    ['Шифр', esc(a.cipher)],
    ['ALPN (клиент)', esc((a.alpn || []).join(', '))], ['ALPN (сервер)', esc(a.alpnServer)],
    ['ECH', a.ech ? '<span class="warn">да — настоящий SNI зашифрован, видимый может быть подставным</span>' : ''],
    ['Группы обмена ключами', esc((a.groups || []).join(', '))],
    ['Шифров у клиента', a.ciphers || ''],
    ['JA3', a.ja3 ? `<span class="mono">${esc(a.ja3)}</span>` : ''], ['JA4', a.ja4 ? `<span class="mono">${esc(a.ja4)}</span>` : ''],
    ['HTTP запрос', a.httpMethod ? `<b>${esc(a.httpMethod)}</b> ${esc(a.httpPath)}` : ''], ['HTTP версия', esc(a.httpVersion)],
    ['Host', esc(a.httpHost)], ['User-Agent', esc(a.userAgent)],
    ['HTTP ответ', esc(a.httpStatus)], ['Server', esc(a.httpServer)], ['Content-Type', esc(a.contentType)],
    ['DNS имя', a.dnsName ? `<b>${esc(a.dnsName)}</b>` : ''], ['DNS тип', esc(a.dnsType)], ['DNS код', a.dnsRcode ? `<span class="${a.dnsRcode === 'NOERROR' ? 'ok' : 'bad'}">${esc(a.dnsRcode)}</span>` : ''],
    ['DNS ответы', (a.dnsAnswers || []).map(esc).join('<br>')],
    ['SSH клиент', esc(a.sshClient)], ['SSH сервер', esc(a.sshServer)],
  ]);
}
function pktRows(list){
  if (!list.length) return '<div class="empty">пакетов потока в буфере нет</div>';
  let h = '<table><thead><tr><th>Время</th><th></th><th>Источник</th><th>Назначение</th><th class="n">Длина</th><th>Инфо</th></tr></thead><tbody>';
  for (let i = list.length - 1; i >= 0; i--){
    const p = list[i];
    h += `<tr class="click" data-seq="${p.seq}"><td class="mute">${fT(p.ts)}.${String(p.ts % 1000).padStart(3, '0')}</td><td class="${p.dir === 'in' ? 'in' : p.dir === 'out' ? 'out' : 'lo'}">${p.dir === 'in' ? '←' : p.dir === 'out' ? '→' : '⟲'}</td><td>${esc(hp(p.src, p.sp))}</td><td>${esc(hp(p.dst, p.dp))}</td><td class="n">${p.len}</td><td class="mute">${esc(p.info)}</td></tr>`;
  }
  return h + '</tbody></table>';
}
async function openFlow(key){
  drawer('Поток', '<div class="empty">загрузка…</div>');
  let d; try { d = await api('api/flow?key=' + encodeURIComponent(key)) } catch (e) { $('#dr-b').innerHTML = `<div class="empty bad">${esc(e.message)}</div>`; return }
  const f = d.flow;
  $('#dr-t').textContent = `${f.proto} ${hp(f.l, f.lp)} ⇄ ${hp(f.r, f.rp)}`;
  const flt = `host ${f.r}` + (f.rp ? ` and port ${f.rp}` : '') + (f.lp ? ` and port ${f.lp}` : '');
  $('#dr-b').innerHTML = `
    <div class="tools"><button class="btn sm" data-f="${esc(flt)}">фильтр по потоку</button>${f.domain ? `<button class="btn sm" data-f="sni ${esc(f.domain)}">все потоки ${esc(f.domain)}</button>` : ''}<button class="btn sm" data-f="host ${esc(f.r)}">все с ${esc(f.r)}</button><span class="sp"></span><button class="btn sm" id="fl-rf">обновить</button></div>
    ${kvl([
      ['Направление', dirIcon(f.dir)], ['Наш адрес', esc(hp(f.l, f.lp))], ['Удалённый', esc(hp(f.r, f.rp)) + (f.rname ? ` <span class="dim">${esc(f.rname)}</span>` : '')],
      ['Процесс', f.proc ? `<span class="f" data-pid="${f.pid}">${esc(f.proc)}</span> <span class="dim">${f.pid}</span>` : ''], ['Интерфейс', esc(f.if)],
      ['Получено', `<span class="in">${fB(f.bin)}</span> · ${fN(f.pin)} пак.`], ['Отправлено', `<span class="out">${fB(f.bout)}</span> · ${fN(f.pout)} пак.`],
      ['Скорость сейчас', `<span class="in">↓ ${fBit(f.rin)}</span> · <span class="out">↑ ${fBit(f.rout)}</span>`],
      ['Начало', `${new Date(f.first).toLocaleTimeString()} (${fDur((f.last - f.first) / 1000)} активен)`], ['Последний пакет', fAgo(f.last)],
      ['TCP-флаги за поток', esc(f.flags)], ['Разбор протокола', esc(d.dpi)],
    ])}
    ${d.app ? '<div class="sec">Приложение</div>' + appKV(d.app) : ''}
    <div class="sec">Пакеты потока в буфере (${d.packets.length}) — клик откроет пакет</div>
    <div class="tw" style="max-height:45vh">${pktRows(d.packets)}</div>`;
  $('#fl-rf').onclick = () => openFlow(key);
}
async function openPacket(seq){
  drawer(`Пакет #${seq}`, '<div class="empty">загрузка…</div>');
  let d; try { d = await api('api/packet?seq=' + seq) } catch (e) { $('#dr-b').innerHTML = `<div class="empty bad">${esc(e.message)}</div>`; return }
  const p = d.pkt;
  $('#dr-t').textContent = `Пакет #${seq} · ${d.time}`;
  const lay = d.layers.map((l, i) => `<details class="lay" data-key="lay:${esc(l.name)}" ${det('lay:' + l.name, i === 0 || i >= d.layers.length - 2)}><summary>${esc(l.name)}</summary>${kvl(l.fields.map(([k, v]) => [esc(k), esc(v)]))}</details>`).join('');
  $('#dr-b').innerHTML = `
    <div class="tools">${d.flowKey ? `<button class="btn sm pri" data-flow="${esc(d.flowKey)}">открыть поток</button>` : ''}${p.src ? `<button class="btn sm" data-f="host ${esc(p.src)}">фильтр: ${esc(p.src)}</button><button class="btn sm" data-f="host ${esc(p.dst)}">фильтр: ${esc(p.dst)}</button>` : ''}</div>
    ${kvl([['Направление', p.dir === 'in' ? '<span class="in">← входящий</span>' : p.dir === 'out' ? '<span class="out">→ исходящий</span>' : '<span class="lo">⟲ loopback</span>'], ['Интерфейс', esc(p.if)],
      ['Откуда → куда', `${esc(hp(p.src, p.sp))} → ${esc(hp(p.dst, p.dp))}`], ['Длина в сети', p.len + ' Б'], ['Кратко', esc(p.info)], ['Домен потока', esc(p.domain)], ['Процесс', esc(p.proc)]])}
    <div class="sec">Заголовки по слоям</div>${lay}
    ${d.app ? '<div class="sec">Приложение (по началу потока)</div>' + appKV(d.app) : ''}
    <div class="sec">Байты (${d.rawLen} из ${p.len}, от IP-заголовка)</div><pre class="hex">${esc(d.hex)}</pre>`;
}

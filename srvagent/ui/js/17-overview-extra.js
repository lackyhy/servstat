// ---------- обзор: трафик по дням, сертификаты, IP ----------
function renderUsage(days){
  const el = $('#ov-usage');
  if (!days.length){ el.innerHTML = '<div class="empty">агент начал считать трафик — данные появятся в течение минуты</div>'; return }
  const today = days[days.length - 1], ym = today.d.slice(0, 7);
  const mon = days.filter(d => d.d.startsWith(ym)).reduce((a, d) => ({rx: a.rx + d.rx, tx: a.tx + d.tx}), {rx: 0, tx: 0});
  const last = days.slice(-31), mx = Math.max(1, ...last.map(d => d.rx + d.tx));
  const first = days[0].d;
  el.innerHTML = `<div class="urow"><span>сегодня <b class="in">↓ ${fB(today.rx)}</b> <b class="out">↑ ${fB(today.tx)}</b></span><span>с 1-го числа <b>${fB(mon.rx + mon.tx)}</b> (↓ ${fB(mon.rx)} · ↑ ${fB(mon.tx)})</span></div>
    <div class="ubars">${last.map(d => `<i class="${d === today ? 'today' : ''}" style="height:${Math.max(2, (d.rx + d.tx) / mx * 100)}%" title="${d.d}: ↓ ${fB(d.rx)} · ↑ ${fB(d.tx)} · всего ${fB(d.rx + d.tx)}"></i>`).join('')}</div>
    <div class="mute" style="font-size:11px;margin-top:6px">учёт с ${first} · лимит тарифа и дата сброса задаются в хабе (✎ у сервера)</div>`;
}
function renderCerts(){
  const r = S.certs, el = $('#ov-certs'); if (!r) return;
  if (!r.certs.length){ el.innerHTML = '<div class="empty">сертификатов не найдено (letsencrypt, acme.sh, caddy, конфиги nginx/xray/3x-ui)</div>'; return }
  const live = r.certs.filter(c => c.status !== 'old'), old = r.certs.filter(c => c.status === 'old');
  const row = c => {
    const cls = c.status === 'expired' ? 'bad' : c.status === 'soon' ? 'warn' : c.status === 'old' ? 'dim' : 'ok';
    const d = c.days < 0 ? `истёк ${-c.days} дн. назад` : `${c.days} дн.`;
    const why = c.status === 'old' ? (c.superseded ? 'заменён более новым' : c.foreign ? 'выписан на чужой IP' : c.unused ? 'давно истёк и нигде не используется' : '') : (c.usedBy?.length ? 'используют: ' + c.usedBy.join(', ') : 'в конфигах не найден');
    return `<div class="cert ${c.status === 'old' ? 'old' : ''}"><span class="nm" title="${esc(c.names.join(', '))}">${esc(c.names[0] || '?')}${c.names.length > 1 ? ` <span class="dim">+${c.names.length - 1}</span>` : ''}</span><span class="d ${cls}">${d}</span>
      <span class="sub" title="${esc(c.path)}">${esc(why)} · ${esc(c.issuer)} · до ${new Date(c.notAfter).toLocaleDateString('ru-RU')} · ${esc(c.path)}</span></div>`;
  };
  el.innerHTML = (r.warn ? `<div class="${live.some(c => c.status === 'expired') ? 'bad' : 'warn'}" style="font-size:12px;margin-bottom:6px">${r.warn === 1 ? 'Один сертификат' : r.warn + ' сертификата'} истекает в ближайшие 14 дней или уже истёк — проверьте автопродление (certbot / acme.sh)</div>` : '')
    + live.map(row).join('') + (old.length ? `<details style="margin-top:6px"><summary class="mute" style="font-size:12px;cursor:pointer">старые и заменённые: ${old.length}</summary>${old.map(row).join('')}</details>` : '');
}
function tzOffset(tz){
  try {
    const s = new Date().toLocaleString('en-US', {timeZone: tz, timeZoneName: 'shortOffset'});
    const m = s.match(/GMT([+-]\d+(?::\d+)?)?/); return m ? 'UTC' + (m[1] || '+0') : '';
  } catch { return '' }
}
function tzNow(tz){ try { return new Date().toLocaleTimeString('ru-RU', {timeZone: tz, hour: '2-digit', minute: '2-digit'}) } catch { return '' } }
function renderIPs(){
  const r = S.ipi, el = $('#ov-ips'); if (!r) return;
  if (!r.ips.length){ el.innerHTML = '<div class="empty">публичных IP на интерфейсах нет (сервер за NAT?)</div>' + clockHTML(r); return }
  const row = (k, v) => v ? `<span class="k">${k}</span><span class="v">${v}</span>` : '';
  el.innerHTML = r.ips.map(x => {
    const g = x.geo || {}, n = x.net || {};
    const bad = (x.lists || []).filter(l => l.listed), unk = (x.lists || []).filter(l => l.err);
    const bl = x.v6 ? '<span class="dim">только для IPv4</span>' : !x.at ? '<span class="mute">проверяю…</span>'
      : bad.length ? `<span class="bad">есть: ${bad.map(l => esc(l.list) + ' (' + esc(l.code) + ')').join(', ')}</span>`
      : `<span class="ok">нет</span> <span class="dim">(${x.lists.length - unk.length} из ${x.lists.length}${unk.length ? '; не проверить: ' + unk.map(l => esc(l.list.split('.')[0])).join(', ') : ''})</span>`;
    const flags = [g.hosting && ['хостинг', 'адрес дата-центра'], g.proxy && ['прокси / VPN', 'базы геолокации считают адрес прокси, VPN или Tor-узлом'], g.mobile && ['мобильный', 'адрес мобильного оператора']]
      .filter(Boolean).map(([t, tip]) => `<span class="tag" title="${tip}">${t}</span>`).join(' ');
    let cn = g.country; try { if (g.countryCode) cn = new Intl.DisplayNames(['ru'], {type: 'region'}).of(g.countryCode) || cn } catch {}
    const place = [g.city, g.region !== g.city ? g.region : '', cn].filter(Boolean).map(esc).join(', ');
    const map = g.lat || g.lon ? ` <a class="dim" target="_blank" rel="noopener" href="https://www.openstreetmap.org/?mlat=${g.lat}&mlon=${g.lon}#map=9/${g.lat}/${g.lon}" title="${g.lat}, ${g.lon} — примерное место по базе геолокации">карта</a>` : '';
    const isp = [g.isp, g.org && g.org !== g.isp ? g.org : ''].filter(Boolean).map(esc).join(' · ');
    const as = x.asn ? `AS${esc(x.asn)} ${esc(x.asName || '')}` : g.as ? esc(g.as) : '';
    const netw = [as, x.prefix ? priv(x.prefix) : '', x.registry ? esc(x.registry.toUpperCase()) : ''].filter(Boolean).join(' · ');
    const owner = [n.name, n.owner && n.owner !== n.name ? n.owner : ''].filter(Boolean).map(esc).join(' · ')
      + (n.registered ? ` <span class="dim">· выдана ${esc(n.registered)}${n.changed && n.changed !== n.registered ? `, изменена ${esc(n.changed)}` : ''}</span>` : '');
    const tz = g.tz ? `${esc(g.tz)} <span class="dim">· ${tzOffset(g.tz)} · там сейчас ${tzNow(g.tz)}</span>` : '';
    return `<div class="ipc"><div class="ipc-h"><span class="a">${priv(x.ip)}</span> <span class="dim">${esc(x.iface)}</span> ${x.country ? `<span class="tag">${esc(x.country)}</span>` : ''} ${flags}</div>
      <div class="ipc-g">
        ${row('Где', place ? place + map : '')}
        ${row('Провайдер', isp)}
        ${row('Сеть', netw || (x.at ? '<span class="dim">ASN не определён</span>' : ''))}
        ${row('Владелец', owner)}
        ${row('Диапазон', n.range ? priv(n.range) : '')}
        ${row('Abuse', n.abuse ? `<span class="mono">${esc(n.abuse)}</span>` : '')}
        ${row('Часовой пояс', tz)}
        ${row('PTR', x.ptr ? `<span class="mono">${priv(x.ptr)}</span>` : '')}
        ${row('Спам-листы', bl)}
      </div>
      ${g.source ? `<div class="dim ipc-src">местоположение — ${esc(g.source)}${n.source ? `, владелец — ${esc(n.source)}` : ''}; базы геолокации ошибаются, особенно для адресов VPS</div>` : ''}</div>`;
  }).join('') + clockHTML(r) + (r.checking ? '<div class="mute" style="font-size:12px;margin-top:6px">проверяю…</div>' : '');
}
// часы сервера: системный пояс, синхронизация, расхождение с этим устройством
function clockHTML(r){
  const c = r.clock; if (!c) return '';
  const off = c.offset / 3600, offs = 'UTC' + (off >= 0 ? '+' : '') + (Number.isInteger(off) ? off : off.toFixed(1));
  const drift = r._rx ? Math.round((c.now - r._rx) / 1000) : null;
  const ntp = c.ntp === 'yes' ? '<span class="ok">синхронизированы (NTP)</span>' : c.ntp === 'no' ? '<span class="warn">не синхронизированы — включите NTP: timedatectl set-ntp true</span>' : '';
  const geoTZ = (r.ips || []).map(x => x.geo?.tz).find(Boolean);
  const diff = geoTZ && tzOffset(geoTZ) !== offs.replace('+0', '+0') && c.tz && c.tz !== geoTZ
    ? `<div class="dim">по IP сервер в поясе ${esc(geoTZ)} (${tzOffset(geoTZ)}), а в системе стоит ${esc(c.tz)} — для логов и cron это нормально, если так задумано</div>` : '';
  return `<div class="ipc clock"><div class="ipc-h"><b>Часы сервера</b></div><div class="ipc-g">
    <span class="k">Пояс системы</span><span class="v">${esc(c.tz || c.abbr || '?')} <span class="dim">· ${offs} · на сервере сейчас ${new Date(c.now).toLocaleTimeString('ru-RU', {timeZone: c.tz || undefined, hour: '2-digit', minute: '2-digit'})}</span></span>
    ${ntp ? `<span class="k">Время</span><span class="v">${ntp}</span>` : ''}
    ${drift !== null && Math.abs(drift) >= 3 ? `<span class="k">Расхождение</span><span class="v ${Math.abs(drift) > 30 ? 'bad' : 'warn'}">${drift > 0 ? 'спешат' : 'отстают'} на ${Math.abs(drift)} с относительно этого устройства</span>` : ''}
  </div>${diff}</div>`;
}
$('#ov-rng').addEventListener('click', e => { const b = e.target.closest('button'); if (!b) return; S.ovZoom = null; S.zhist = null; S.ovRange = b.dataset.v; store.set('ovRange', S.ovRange); setSeg('#ov-rng', S.ovRange); S.histT = 0; S.hist = null; refreshNow() });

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
    const why = c.status === 'old' ? (c.superseded ? 'заменён более новым' : c.foreign ? 'выписан на чужой IP' : '') : (c.usedBy?.length ? 'используют: ' + c.usedBy.join(', ') : 'в конфигах не найден');
    return `<div class="cert ${c.status === 'old' ? 'old' : ''}"><span class="nm" title="${esc(c.names.join(', '))}">${esc(c.names[0] || '?')}${c.names.length > 1 ? ` <span class="dim">+${c.names.length - 1}</span>` : ''}</span><span class="d ${cls}">${d}</span>
      <span class="sub" title="${esc(c.path)}">${esc(why)} · ${esc(c.issuer)} · до ${new Date(c.notAfter).toLocaleDateString('ru-RU')} · ${esc(c.path)}</span></div>`;
  };
  el.innerHTML = (r.warn ? `<div class="${live.some(c => c.status === 'expired') ? 'bad' : 'warn'}" style="font-size:12px;margin-bottom:6px">${r.warn === 1 ? 'Один сертификат' : r.warn + ' сертификата'} истекает в ближайшие 14 дней или уже истёк — проверьте автопродление (certbot / acme.sh)</div>` : '')
    + live.map(row).join('') + (old.length ? `<details style="margin-top:6px"><summary class="mute" style="font-size:12px;cursor:pointer">старые и заменённые: ${old.length}</summary>${old.map(row).join('')}</details>` : '');
}
function renderIPs(){
  const r = S.ipi, el = $('#ov-ips'); if (!r) return;
  if (!r.ips.length){ el.innerHTML = '<div class="empty">публичных IP на интерфейсах нет (сервер за NAT?)</div>'; return }
  el.innerHTML = r.ips.map(x => {
    const bad = (x.lists || []).filter(l => l.listed), unk = (x.lists || []).filter(l => l.err);
    const bl = x.v6 ? '<span class="dim">спам-листы проверяются только для IPv4</span>' : !x.at ? '<span class="mute">проверяю…</span>'
      : bad.length ? `<span class="bad">в спам-листах: ${bad.map(l => esc(l.list) + ' (' + esc(l.code) + ')').join(', ')}</span>`
      : `<span class="ok">в спам-листах нет</span> <span class="dim">(${x.lists.length - unk.length} из ${x.lists.length} списков${unk.length ? '; не проверить: ' + unk.map(l => esc(l.list.split('.')[0])).join(', ') : ''})</span>`;
    return `<div class="ipc"><span class="a">${priv(x.ip)}</span> <span class="dim">${esc(x.iface)}</span> ${x.country ? `<span class="tag">${esc(x.country)}</span>` : ''}
      <div class="mute">${x.asn ? `AS${esc(x.asn)} · ${esc(x.asName || '')}` : x.at ? 'ASN не определён' : ''}${x.prefix ? ` · ${priv(x.prefix)}` : ''}</div>
      ${x.ptr ? `<div class="dim" style="font-family:var(--mono)">PTR ${priv(x.ptr)}</div>` : ''}<div>${bl}</div></div>`;
  }).join('') + (r.checking ? '<div class="mute" style="font-size:12px;margin-top:6px">проверяю…</div>' : '');
}
$('#ov-rng').addEventListener('click', e => { const b = e.target.closest('button'); if (!b) return; S.ovZoom = null; S.zhist = null; S.ovRange = b.dataset.v; store.set('ovRange', S.ovRange); setSeg('#ov-rng', S.ovRange); S.histT = 0; S.hist = null; refreshNow() });

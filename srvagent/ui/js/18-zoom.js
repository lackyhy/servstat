// ---------- масштаб графиков обзора ----------
function ovZoom(a, b){
  if (a == null){ S.ovZoom = null; S.zhist = null; setSeg('#ov-rng', S.ovRange); renderOverview(); return }
  S.ovZoom = {t0: a, t1: b, key: a + ':' + b};
  $$('#ov-rng button').forEach(x => x.classList.remove('on'));
  renderOverview();
}
// долгая история для отрезка: до суток — поминутная, глубже — 10-минутная
function zoomHist(Z){
  if ((S.zhist && S.zhist.key === Z.key) || S.zhistLoading === Z.key) return;
  S.zhistLoading = Z.key;
  const range = Date.now() - Z.t0 <= 864e5 ? '24h' : '720h';
  api('api/history?range=' + range).then(d => { if (S.ovZoom?.key === Z.key){ S.zhist = {...d, key: Z.key}; renderOverview() } })
    .catch(e => toast(e.message, true)).finally(() => { if (S.zhistLoading === Z.key) S.zhistLoading = null });
}
$('#ov-zoom-x').onclick = () => ovZoom(null);

$('#ov-cert-re').onclick = async () => { $('#ov-certs').innerHTML = '<div class="empty">проверяю…</div>'; try { S.certs = await api('api/certs?force=1'); S.certT = Date.now(); renderCerts() } catch (e) { toast(e.message, true) } };
function renderDomains(list){
  const el = $('#ov-doms'); if (!list){ return }
  if (!list.length){ el.innerHTML = '<div class="empty">доменов не найдено (сертификаты, nginx server_name, Caddyfile, 3x-ui)</div>'; return }
  el.innerHTML = list.map(d => {
    const st = d.err ? `<span class="bad">${esc(d.err)}</span>` : d.here ? '<span class="ok">указывает на этот сервер</span>' : d.cdn ? '<span class="mute">за CDN (Cloudflare)</span>' : `<span class="warn">указывает на другой адрес</span>`;
    return `<div class="ipc"><span class="a">${priv(d.name)}</span> <span class="dim">${d.sources.map(esc).join(', ')}</span>
      <div>${st}${d.ips?.length && !d.here ? ` <span class="dim">→ ${d.ips.slice(0, 3).map(priv).join(' ')}${d.ips.length > 3 ? ' …' : ''}</span>` : ''}</div></div>`;
  }).join('');
}
$('#ov-dom-re').onclick = async () => { try { renderDomains(await api('api/domains?force=1')) } catch (e) { toast(e.message, true) } };
$('#ov-ip-re').onclick = async () => { try { S.ipi = await api('api/ipinfo?force=1'); S.ipi._rx = Date.now(); S.ipT = Date.now(); renderIPs() } catch (e) { toast(e.message, true) } };

// ---------- шапка ----------
function renderHeader(){
  const f = S.fleet; if (!f) return;
  const sv = f.servers, on = sv.filter(s => s.state === 'online');
  const rx = on.reduce((a, s) => a + (s.sum?.rx || 0), 0), tx = on.reduce((a, s) => a + (s.sum?.tx || 0), 0);
  const al = sv.filter(s => s.alerts && s.alerts.length).length;
  $('#hstats').innerHTML = `<span>серверов <b>${sv.length}</b></span><span>на связи <b class="${on.length < sv.length ? 'warn' : 'ok'}">${on.length}</b></span>${al ? `<span>проблемы <b class="warn">${al}</b></span>` : ''}<span class="in">↓ <b>${fBit(rx)}</b></span><span class="out">↑ <b>${fBit(tx)}</b></span>`;
  const outd = sv.filter(s => s.outdated && s.state === 'online');
  $('#updAll').style.display = outd.length ? '' : 'none';
  $('#updAll').textContent = `⟳ обновить агентов (${outd.length}) до ${f.agentVersion}`;
  document.title = `servstat · ${on.length}/${sv.length}` + (al ? ` · ⚠${al}` : '');
}

// ---------- шапка ----------
function renderHeader(){
  const f = S.fleet; if (!f) return;
  const sv = f.servers, on = sv.filter(s => s.state === 'online');
  const rx = on.reduce((a, s) => a + (s.sum?.rx || 0), 0), tx = on.reduce((a, s) => a + (s.sum?.tx || 0), 0);
  const al = sv.filter(s => s.alerts && s.alerts.length).length;
  $('#hstats').innerHTML = `<span>серверов <b>${sv.length}</b></span><span>на связи <b class="${on.length < sv.length ? 'warn' : 'ok'}">${on.length}</b></span>${al ? `<span>проблемы <b class="warn">${al}</b></span>` : ''}<span class="in">↓ <b>${fBit(rx)}</b></span><span class="out">↑ <b>${fBit(tx)}</b></span>`;
  // сводка для телефона: заголовок и плитки вместо строки цифр в шапке
  const tile = (k, v, cls, sub, act) => `<div class="mt ${cls}"${act ? ` onclick="${act}"` : ''}><div class="mt-v">${v}</div><div class="mt-k">${k}</div>${sub ? `<div class="mt-s">${sub}</div>` : ''}</div>`;
  $('#mhero').innerHTML = `<div class="mh-top"><h1>Серверы</h1><button class="mh-add" onclick="openEdit()" aria-label="добавить сервер">+</button></div>
    <div class="mtiles">${tile('на связи', `${on.length}<small>/${sv.length}</small>`, on.length * 2 < sv.length ? 'bad' : on.length < sv.length ? 'warn' : 'ok')}${tile('проблемы', al, al ? 'warn' : 'ok', '', al ? "S.sort='alerts';$('#sort').value='alerts';renderDash()" : '')}${tile('трафик', `<span class="in">↓</span>${fBit(rx).replace(/ .*/, '')}<small> ${fBit(rx).replace(/^\S+ /, '')}</small>`, '', `<span class="out">↑ ${fBit(tx)}</span>`)}</div>`;
  const outd = sv.filter(s => s.outdated && s.state === 'online');
  $('#updAll').style.display = outd.length ? '' : 'none';
  $('#updAll').textContent = `↻ обновить агентов (${outd.length}) до ${f.agentVersion}`;
  document.title = `servstat · ${on.length}/${sv.length}` + (al ? ` · ⚠${al}` : '');
}

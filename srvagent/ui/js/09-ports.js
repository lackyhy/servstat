// ---------- ПОРТЫ ----------
function sockTable(id, rows, opts = {}){
  return table(id, [
    {k:'p', t:'Прото', f: s => `<span class="mute">${s.proto}</span>`, s: s => s.proto},
    {k:'l', t:'Локальный', f: s => s.listen ? `${esc(s.local.includes(':') ? `[${s.local}]` : s.local)}:${fx((s.proto.startsWith('udp') ? 'udp' : 'tcp') + ' port ' + s.lport, '<b>' + s.lport + '</b>')}` : esc(hp(s.local, s.lport)), s: s => s.lport},
    {k:'r', t:'Удалённый', f: s => s.listen ? '<span class="dim">*</span>' : fhost(s.remote, s.rport, s.proto), s: s => s.remote},
    {k:'st', t:'Состояние', f: s => `<span class="tag ${s.state === 'LISTEN' || s.state === 'UNCONN' ? 'acc' : s.state === 'ESTABLISHED' ? 'ok' : s.state === 'CLOSE_WAIT' ? 'warn' : ''}">${s.state}</span>`, s: s => s.state},
    {k:'x', t:'Доступ', f: s => s.listen ? (s.public ? '<span class="tag warn">наружу</span>' : '<span class="tag">локально</span>') : '', s: s => s.public ? 1 : 0},
    {k:'c', t:'Соед.', n:1, f: s => s.listen ? (s._conns || '<span class="dim">0</span>') : '', s: s => s._conns || 0},
    {k:'pr', t:'Процесс', f: s => s.pid ? `<span class="f" data-pid="${s.pid}">${esc(s.proc)}</span> <span class="dim">${s.pid}</span>` : '<span class="dim">—</span>', s: s => s.proc},
    {k:'u', t:'Польз.', f: s => `<span class="mute">${esc(s.user)}</span>`, s: s => s.user},
    {k:'q', t:'Rx/Tx очередь', n:1, f: s => (s.rxq || s.txq) ? `<span class="warn">${fB(s.rxq)}/${fB(s.txq)}</span>` : '<span class="dim">0</span>', s: s => s.rxq + s.txq},
  ], rows, {sort: opts.sort || {k:'l', d:'asc'}, limit: 3000});
}
function renderPorts(){
  const mode = segVal('#po-seg'), proto = $('#po-proto').value, state = $('#po-state').value, q = $('#po-q').value.trim().toLowerCase(), pub = $('#po-pub').checked;
  const conns = {};
  for (const s of S.socks) if (!s.listen && s.state === 'ESTABLISHED'){ const k = s.proto.replace('6', '') + s.lport; conns[k] = (conns[k] || 0) + 1 }
  let rows = S.socks.map(s => (s._conns = s.listen ? conns[s.proto.replace('6', '') + s.lport] || 0 : 0, s));
  rows = rows.filter(s => (mode === 'all' || (mode === 'listen') === s.listen) && (!proto || s.proto.startsWith(proto)) && (!state || s.state === state) && (!pub || s.public));
  if (q) rows = rows.filter(s => `${s.local}:${s.lport} ${s.remote}:${s.rport} ${s.proc} ${s.pid} ${s.user} ${s.state}`.toLowerCase().includes(q));
  $('#po-n').textContent = `${rows.length} из ${S.socks.length}`;
  $('#po-tbl').innerHTML = sockTable('ports-' + mode, rows, {sort: mode === 'listen' ? {k:'l', d:'asc'} : {k:'st', d:'asc'}});
  const states = Object.entries(S.states).sort((a, b) => b[1] - a[1]);
  $('#po-states').innerHTML = states.map(([k, v]) => `<span class="tag">${k} <b>${v}</b></span>`).join(' ');
  const sel = $('#po-state'), cur = sel.value, uniq = [...new Set(S.socks.map(s => s.state))].sort();
  if (sel.options.length - 1 !== uniq.length){ sel.innerHTML = '<option value="">любое состояние</option>' + uniq.map(s => `<option>${s}</option>`).join(''); sel.value = cur }
}

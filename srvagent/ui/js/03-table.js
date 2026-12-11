// ---------- таблицы ----------
const sorts = store.get('sorts', {});
function table(id, cols, rows, opts = {}){
  const st = sorts[id] || opts.sort || {};
  const col = cols.find(c => c.k === st.k);
  if (col && col.s && !opts.keep){ const d = st.d === 'asc' ? 1 : -1; rows = [...rows].sort((a, b) => { const x = col.s(a), y = col.s(b); return (x > y ? 1 : x < y ? -1 : 0) * d }) }
  if (opts.limit && rows.length > opts.limit) rows = rows.slice(0, opts.limit);
  if (!rows.length) return `<div class="empty">${opts.empty || 'пусто'}</div>`;
  let h = '<table><thead><tr>' + cols.map(c => `<th class="${c.n ? 'n ' : ''}${st.k === c.k ? 'sorted' : ''}" ${c.s ? `data-sort="${c.k}" data-tbl="${id}"` : ''}>${c.t}${st.k === c.k ? (st.d === 'asc' ? ' ↑' : ' ↓') : ''}</th>`).join('') + '</tr></thead><tbody>';
  for (const r of rows){
    h += `<tr${opts.row ? ' ' + opts.row(r) : ''}>` + cols.map(c => `<td class="${c.n ? 'n' : ''} ${c.cls || ''}">${c.f(r)}</td>`).join('') + '</tr>';
  }
  return h + '</tbody></table>';
}
document.addEventListener('click', e => {
  const th = e.target.closest('th[data-sort]');
  if (th){
    const id = th.dataset.tbl, k = th.dataset.sort, cur = sorts[id] || {};
    sorts[id] = {k, d: cur.k === k && cur.d !== 'asc' ? 'asc' : 'desc'};
    store.set('sorts', sorts);
    if (id.startsWith('f2b')) S.f2bShown = null; // таблицы fail2ban перерисовываются не каждый тик — после сортировки обязательно
    render(); return;
  }
  const f = e.target.closest('[data-f]');
  if (f){ e.stopPropagation(); addFilter(f.dataset.f, e.shiftKey); return }
  const tog = e.target.closest('[data-tog]');
  if (tog){ e.stopPropagation(); const v = +tog.dataset.tog; S.collapsed.has(v) ? S.collapsed.delete(v) : S.collapsed.add(v); store.set('collapsed', [...S.collapsed]); render(); return }
  const ca = e.target.closest('[data-cact]');
  if (ca){ e.stopPropagation(); containerAction(ca.dataset.cid, ca.dataset.cact, ca.dataset.cname); return }
  const pid = e.target.closest('[data-pid]');
  if (pid){ openProc(+pid.dataset.pid); return }
  const fl = e.target.closest('[data-flow]');
  if (fl){ openFlow(fl.dataset.flow); return }
  const sq = e.target.closest('[data-seq]');
  if (sq){ openPacket(+sq.dataset.seq); return }
  const cid = e.target.closest('[data-cid]');
  if (cid){ openContainer(cid.dataset.cid); return }
  const unit = e.target.closest('[data-unit]');
  if (unit){ openService(unit.dataset.unit); return }
});

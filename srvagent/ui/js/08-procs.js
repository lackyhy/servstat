// ---------- ПРОЦЕССЫ ----------
function renderProcs(){
  const q = $('#pr-q').value.trim().toLowerCase(), kt = $('#pr-k').checked, net = $('#pr-net').checked, tree = $('#pr-tree').checked;
  let rows = S.procs.filter(p => (kt || !p.kthread) && (!net || (p.ports && p.ports.length) || p.conns));
  if (q) rows = rows.filter(p => String(p.pid) === q || p.name.toLowerCase().includes(q) || p.cmd.toLowerCase().includes(q) || p.user.toLowerCase().includes(q) || (p.unit || '').toLowerCase().includes(q));
  $('#pr-n').textContent = `${rows.length} из ${S.procs.length}`;
  const nameCell = p => {
    if (!p._tree) return `<b>${esc(p.name)}</b>`;
    const tg = p._kids ? `<span class="tg" data-tog="${p.pid}" title="свернуть / развернуть">${p._col ? '▸' : '▾'}</span>` : '<span class="tg"></span>';
    return `<span class="tree">${p._pre}</span>${tg}<b>${esc(p.name)}</b>${p._kids ? ` <span class="dim">(${p._desc})</span>` : ''}`;
  };
  const cols = [
    {k:'pid', t:'PID', n:1, f: p => p.pid, s: p => p.pid},
    {k:'user', t:'Польз.', f: p => `<span class="${p.user === 'root' ? 'warn' : 'mute'}">${esc(p.user)}</span>`, s: p => p.user},
    {k:'name', t:'Имя', f: nameCell, s: p => p.name.toLowerCase()},
    {k:'cpu', t:'CPU', n:1, f: p => `<span class="${p.cpu > 50 ? 'bad' : p.cpu > 10 ? 'warn' : ''}">${fPct(p.cpu)}</span>${p._col && p._kids ? ` <span class="dim" title="вместе с потомками">Σ${fPct(p._scpu)}</span>` : ''}`, s: p => p.cpu},
    {k:'mem', t:'RSS', n:1, f: p => `${fB(p.rss)} <span class="dim">${fPct(p.mem)}</span>${p._col && p._kids ? ` <span class="dim" title="вместе с потомками">Σ${fB(p._srss)}</span>` : ''}`, s: p => p.rss},
    {k:'thr', t:'Пот.', n:1, f: p => p.threads, s: p => p.threads},
    {k:'st', t:'Сост', f: p => `<span class="${p.state === 'R' ? 'ok' : p.state === 'D' ? 'warn' : p.state === 'Z' ? 'bad' : 'dim'}">${p.state}</span>`, s: p => p.state},
    {k:'ports', t:'Слушает', f: p => (p.ports || []).map(x => `<span class="tag acc">${x}</span>`).join(' '), s: p => (p.ports || []).length},
    {k:'conns', t:'Соед.', n:1, f: p => p.conns || '<span class="dim">0</span>', s: p => p.conns || 0},
    {k:'unit', t:'Unit', f: p => `<span class="mute">${esc(p.unit || '')}</span>`, s: p => p.unit || '', cls:'ell'},
    {k:'start', t:'Запущен', f: p => `<span class="mute">${fAgo(p.start * 1000)}</span>`, s: p => p.start},
    {k:'cmd', t:'Команда', f: p => `<span class="mute">${esc(p.cmd)}</span>`, cls:'ell'},
  ];
  if (tree) rows = procTree(rows, cols, !!q);
  $('#pr-tbl').innerHTML = table('procs', cols, rows, {sort: {k:'cpu', d:'desc'}, keep: tree, limit: 3000, row: p => `class="click" data-pid="${p.pid}"`});
}

// procTree раскладывает процессы деревом: братья сортируются по выбранной колонке,
// при поиске показываются и предки найденных, у свёрнутых веток — суммы CPU/RSS.
function procTree(rows, cols, searching){
  const byPid = new Map(S.procs.map(p => [p.pid, p]));
  const inc = new Set(rows.map(p => p.pid));
  if (searching) for (const p of rows){ let a = byPid.get(p.ppid); while (a && !inc.has(a.pid)){ inc.add(a.pid); a = byPid.get(a.ppid) } }
  const kids = new Map(), roots = [];
  for (const pid of inc){
    const p = byPid.get(pid); if (!p) continue;
    if (p.ppid !== p.pid && inc.has(p.ppid)){ if (!kids.has(p.ppid)) kids.set(p.ppid, []); kids.get(p.ppid).push(p) } else roots.push(p);
  }
  const st = sorts.procs || {k:'cpu', d:'desc'}, col = cols.find(c => c.k === st.k), dir = st.d === 'asc' ? 1 : -1;
  const cmp = (a, b) => { if (!col || !col.s) return a.pid - b.pid; const x = col.s(a), y = col.s(b); return (x > y ? 1 : x < y ? -1 : 0) * dir || a.pid - b.pid };
  const agg = new Map();
  const sum = p => { if (agg.has(p.pid)) return agg.get(p.pid); let c = p.cpu, r = p.rss, n = 0; for (const k of kids.get(p.pid) || []){ const s = sum(k); c += s.c; r += s.r; n += s.n + 1 } const v = {c, r, n}; agg.set(p.pid, v); return v };
  const out = [];
  const walk = (list, pre, depth) => {
    list.sort(cmp);
    list.forEach((p, i) => {
      const last = i === list.length - 1, ch = kids.get(p.pid) || [], s = sum(p);
      const col = S.collapsed.has(p.pid);
      out.push({...p, _tree: true, _pre: pre + (depth ? (last ? '└─ ' : '├─ ') : ''), _kids: ch.length, _desc: s.n, _col: col, _scpu: s.c, _srss: s.r});
      if (ch.length && !col) walk(ch, pre + (depth ? (last ? '   ' : '│  ') : ''), depth + 1);
    });
  };
  walk(roots, '', 0);
  return out;
}

async function openProc(pid){
  drawer(`PID ${pid}`, '<div class="empty">загрузка…</div>');
  let d; try { d = await api('api/proc?pid=' + pid) } catch (e) { $('#dr-b').innerHTML = `<div class="empty bad">${esc(e.message)}</div>`; return }
  const p = d.proc || {};
  $('#dr-t').textContent = `${p.name || ''} · PID ${pid}`;
  const st = Object.fromEntries(d.status || []);
  const kv = rows => '<dl class="kv">' + rows.filter(r => r[1] !== undefined && r[1] !== '').map(([k, v]) => `<dt>${k}</dt><dd>${v}</dd>`).join('') + '</dl>';
  const sigBtn = (s, cls) => `<button class="btn sm ${cls || ''}" data-sig="${s}">${s}</button>`;
  $('#dr-b').innerHTML = `
    <div class="tools">${sigBtn('TERM', 'danger')}${sigBtn('KILL', 'danger')}${sigBtn('HUP')}${sigBtn('STOP')}${sigBtn('CONT')}
      <span class="sp"></span><button class="btn sm" data-f="proc ${esc(p.name || '')}">трафик процесса</button>
      ${p.unit && p.unit.endsWith('.service') ? `<button class="btn sm" data-unit="${esc(p.unit)}">сервис</button>` : ''}</div>
    ${kv([
      ['Пользователь', esc(p.user)], ['Состояние', esc(st.State)], ['PPID', p.ppid ? `<span class="f" data-pid="${p.ppid}">${p.ppid}</span>` : ''],
      ['CPU', fPct(p.cpu)], ['RSS', fB(p.rss) + ` (${fPct(p.mem)})`], ['VSZ', fB(p.vsz)], ['Swap', esc(st.VmSwap)],
      ['Потоки', p.threads], ['Nice', p.nice], ['Файловых дескрипторов', d.fds],
      ['Запущен', p.start ? `${new Date(p.start * 1000).toLocaleString()} (${fAgo(p.start * 1000)})` : ''],
      ['Unit', esc(p.unit)], ['Exe', esc(d.exe)], ['Cwd', esc(d.cwd)],
      ['I/O чтение', d.io && d.io.read_bytes != null ? fB(d.io.read_bytes) : ''], ['I/O запись', d.io && d.io.write_bytes != null ? fB(d.io.write_bytes) : ''],
      ['Переключения контекста', `${esc(st.voluntary_ctxt_switches)} / ${esc(st.nonvoluntary_ctxt_switches)}`],
      ['Дети', (d.children || []).map(c => `<span class="f" data-pid="${c}">${c}</span>`).join(' ')],
    ])}
    <div class="sec">Командная строка</div><pre class="log" style="max-height:160px">${esc((d.cmdline || []).join(' '))}</pre>
    <div class="sec">Сокеты (${(d.sockets || []).length})</div>
    <div class="tw">${sockTable('proc-s', d.sockets || [])}</div>
    <div class="sec">cgroup</div><pre class="log" style="max-height:100px">${esc(d.cgroup)}</pre>`;
  $$('[data-sig]', $('#dr-b')).forEach(b => b.onclick = async () => {
    if (!await ask(`Отправить SIG${b.dataset.sig} процессу ${p.name} (${pid})?`)) return;
    try { await post('api/proc/signal', {pid, sig: b.dataset.sig}); toast(`SIG${b.dataset.sig} → ${pid}`); setTimeout(() => openProc(pid), 600) } catch (e) { toast(e.message, true) }
  });
}

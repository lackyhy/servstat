// ---------- просмотр баз SQLite (.db): таблицы, строки, структура; только чтение ----------
let DB = null;
async function dbOpen(p, info){
  DB = {path: p, table: null, off: 0, lim: 100, q: '', tab: 'data'};
  $('#drawer').classList.add('edw', 'wide');
  $('#dr-b').innerHTML = `<div class="tools">${info}<span class="sp"></span><span class="mute" id="db-meta"></span><button class="btn sm" id="db-ref" title="перечитать базу">↻</button><a class="btn sm" href="api/fs/download?path=${encodeURIComponent(p)}" download>Скачать</a></div>
    <div class="db-wrap"><div class="db-side" id="db-side"><div class="empty">читаю базу…</div></div><div class="db-main" id="db-main"></div></div>`;
  $('#db-ref').onclick = () => dbSchema();
  await dbSchema();
}
async function dbSchema(){
  let r;
  try { r = await api('api/sqlite/schema?path=' + encodeURIComponent(DB.path)) } catch (e) { $('#db-side').innerHTML = `<div class="bad">${esc(e.message)}</div>`; return }
  DB.objs = r.objects;
  $('#db-meta').textContent = `SQLite · ${r.encoding} · ${fB(r.pages * r.pageSize)}${r.walCommits ? ` · с журналом -wal: ${r.walCommits} изм.` : ''} · только просмотр`;
  const tables = r.objects.filter(o => o.type === 'table'), other = r.objects.filter(o => o.type !== 'table');
  const user = tables.filter(o => !o.name.startsWith('sqlite_')), sys = tables.filter(o => o.name.startsWith('sqlite_'));
  const item = o => `<div class="db-t${DB.table === o.name ? ' on' : ''}" data-dbt="${esc(o.name)}" title="${esc(o.err || '')}"><span>${esc(o.name)}</span><span class="mute">${o.err ? '!' : o.rows.toLocaleString('ru-RU')}</span></div>`;
  $('#db-side').innerHTML = `<div class="db-h">Таблицы · ${user.length}</div>${user.map(item).join('') || '<div class="mute" style="padding:4px 8px">нет</div>'}
    ${other.length ? `<div class="db-h">Индексы и представления · ${other.length}</div>${other.map(o => `<div class="db-t db-o" data-dbo="${esc(o.name)}"><span>${esc(o.name)}</span><span class="mute">${o.type === 'index' ? 'индекс' : o.type === 'view' ? 'вид' : o.type}</span></div>`).join('')}` : ''}
    <div class="db-h">Служебные</div>${sys.map(item).join('')}`;
  if (!DB.table || !tables.some(o => o.name === DB.table)) DB.table = (user.slice().sort((a, b) => b.rows - a.rows)[0] || tables[0])?.name;
  dbTable();
}
function dbObj(){ return DB.objs?.find(o => o.type === 'table' && o.name === DB.table) }
async function dbTable(){
  const o = dbObj(), box = $('#db-main'); if (!o){ box.innerHTML = ''; return }
  $$('#db-side .db-t').forEach(x => x.classList.toggle('on', x.dataset.dbt === o.name));
  box.innerHTML = `<div class="db-bar"><b class="mono">${esc(o.name)}</b><span class="seg" id="db-tabs"><button data-dbtab="data">Данные</button><button data-dbtab="struct">Структура</button></span>
    <input id="db-q" placeholder="искать во всех столбцах" value="${esc(DB.q)}" spellcheck="false"><span class="sp" style="flex:1"></span><span id="db-pg" class="mute"></span>
    <button class="btn sm" id="db-prev">‹</button><button class="btn sm" id="db-next">›</button></div><div id="db-body" class="db-body"></div>`;
  $$('#db-tabs [data-dbtab]').forEach(b => { b.classList.toggle('on', b.dataset.dbtab === DB.tab); b.onclick = () => { DB.tab = b.dataset.dbtab; dbTable() } });
  let qt; $('#db-q').addEventListener('input', e => { clearTimeout(qt); qt = setTimeout(() => { DB.q = e.target.value.trim(); DB.off = 0; dbRows() }, 300) });
  $('#db-prev').onclick = () => { DB.off = Math.max(0, DB.off - DB.lim); dbRows() };
  $('#db-next').onclick = () => { DB.off += DB.lim; dbRows() };
  const showPg = DB.tab === 'data';
  ['#db-q', '#db-pg', '#db-prev', '#db-next'].forEach(s => $(s).style.display = showPg ? '' : 'none');
  if (DB.tab === 'struct') return dbStruct(o);
  if (o.err && o.noRowid){ $('#db-body').innerHTML = `<div class="empty">${esc(o.err)}</div>`; return }
  dbRows();
}
function dbVal(v, full){
  if (v === null || v === undefined) return '<span class="db-null">NULL</span>';
  if (typeof v === 'number') return `<span class="tn">${v}</span>`;
  if (typeof v === 'string') return esc(v);
  if (v.blob != null) return v.text != null ? dbVal(v.text, full) + ` <span class="mute">(BLOB)</span>` : `<span class="mute">BLOB ${fB(v.blob)}</span>${full ? `<pre class="db-hex">${esc(v.hex)}${v.blob > 48 ? ' …' : ''}</pre>` : ''}`;
  if (v.text != null) return esc(v.text) + `<span class="mute">… (${fB(v.len)})</span>`;
  return esc(JSON.stringify(v));
}
async function dbRows(){
  const o = dbObj(), box = $('#db-body'); if (!o) return;
  box.classList.add('loading');
  let r;
  try { r = await api(`api/sqlite/rows?path=${encodeURIComponent(DB.path)}&table=${encodeURIComponent(o.name)}&offset=${DB.off}&limit=${DB.lim}&q=${encodeURIComponent(DB.q)}`) }
  catch (e) { box.innerHTML = `<div class="bad">${esc(e.message)}</div>`; box.classList.remove('loading'); return }
  box.classList.remove('loading');
  if (DB.off >= r.total && r.total > 0){ DB.off = Math.floor((r.total - 1) / DB.lim) * DB.lim; return dbRows() }
  DB.rows = r;
  $('#db-pg').textContent = r.total ? `${DB.off + 1}–${DB.off + r.rows.length} из ${r.total.toLocaleString('ru-RU')}${DB.q ? ' найдено' : ''}` : (DB.q ? 'не найдено' : 'пусто');
  $('#db-prev').disabled = DB.off === 0; $('#db-next').disabled = DB.off + r.rows.length >= r.total;
  box.innerHTML = r.rows.length ? `<table class="db-grid"><thead><tr>${r.cols.map(c => `<th title="${esc(c.type || 'без типа')}${c.pk ? ' · первичный ключ' : ''}">${esc(c.name)}${c.pk ? ' <span class="db-pk">PK</span>' : ''}<div class="db-ty">${esc(c.type || '')}</div></th>`).join('')}</tr></thead>
    <tbody>${r.rows.map((row, i) => `<tr>${row.map((v, j) => `<td class="${typeof v === 'number' ? 'n' : ''}" data-dbr="${i}" data-dbc="${j}">${dbVal(v)}</td>`).join('')}</tr>`).join('')}</tbody></table>${r.err ? `<div class="bad">${esc(r.err)}</div>` : ''}` : `<div class="empty">${DB.q ? 'ничего не найдено' : 'в таблице нет строк'}</div>`;
}
function dbStruct(o){
  const idx = DB.objs.filter(x => x.type !== 'table' && x.table === o.name && x.sql);
  $('#db-body').innerHTML = `<table class="db-grid db-cols"><thead><tr><th>Столбец</th><th>Тип</th><th>Ключ</th></tr></thead><tbody>${(o.cols || []).map(c => `<tr><td class="mono">${esc(c.name)}</td><td class="mono mute">${esc(c.type || '—')}</td><td>${c.pk ? (c.rowid ? 'PK (rowid)' : 'PK') : ''}</td></tr>`).join('')}</tbody></table>
    <div class="db-h" style="margin-top:12px">Как создана</div><pre class="db-sql">${edLines(o.sql || '', 'sql').join('\n')}</pre>
    ${idx.length ? `<div class="db-h">Индексы и триггеры</div>${idx.map(x => `<pre class="db-sql">${edLines(x.sql, 'sql').join('\n')}</pre>`).join('')}` : ''}
    <div class="mute" style="font-size:12px;margin-top:8px">строк: ${o.rows.toLocaleString('ru-RU')} · корневая страница ${o.root}</div>`;
}
// клик по ячейке — значение целиком; JSON — с отступами и подсветкой
async function dbCell(i, j){
  const o = dbObj(), r = DB.rows, col = r.cols[j], id = r.ids[i];
  let v = r.rows[i][j];
  if (v && typeof v === 'object'){ try { const x = await api(`api/sqlite/rows?path=${encodeURIComponent(DB.path)}&table=${encodeURIComponent(o.name)}&rowid=${id}&limit=1`); v = x.rows[0]?.[j] ?? v } catch {} }
  const raw = typeof v === 'string' ? v : v && typeof v === 'object' && typeof v.text === 'string' ? v.text : null;
  let body = dbVal(v, true), isJ = false;
  if (raw && /^\s*[{[]/.test(raw)){ try { const pretty = JSON.stringify(JSON.parse(raw), null, 2); body = edLines(pretty, 'json').join('\n'); isJ = true } catch {} }
  const ov = document.createElement('div'); ov.className = 'db-ov';
  ov.innerHTML = `<div class="db-dlg"><div class="db-bar"><b class="mono">${esc(o.name)}.${esc(col.name)}</b><span class="mute">rowid ${id}${isJ ? ' · JSON' : ''}${raw ? ' · ' + fB(new TextEncoder().encode(raw).length) : ''}</span><span class="sp" style="flex:1"></span>${raw != null ? '<button class="btn sm" id="db-cp">Скопировать</button>' : ''}<button class="btn sm" id="db-x">✕</button></div>
    <pre class="db-full${isJ ? '' : ' wrap'}">${body}</pre></div>`;
  $('#drawer').appendChild(ov);
  const close = () => { ov.remove(); document.removeEventListener('keydown', esc1, true) };
  const esc1 = e => { if (e.key === 'Escape'){ e.stopPropagation(); close() } };
  document.addEventListener('keydown', esc1, true);
  ov.onclick = e => { if (e.target === ov) close() };
  ov.querySelector('#db-x').onclick = close;
  ov.querySelector('#db-cp')?.addEventListener('click', () => { navigator.clipboard?.writeText(raw); toast('скопировано') });
}
document.addEventListener('click', e => {
  if (!DB || !$('#db-side')) return;
  const t = e.target.closest('[data-dbt]'); if (t){ DB.table = t.dataset.dbt; DB.off = 0; DB.q = ''; dbTable(); return }
  const ob = e.target.closest('[data-dbo]'); if (ob){ const x = DB.objs.find(o => o.name === ob.dataset.dbo); if (x?.table){ DB.table = x.table; DB.tab = 'struct'; dbTable() } return }
  const c = e.target.closest('[data-dbr]'); if (c) dbCell(+c.dataset.dbr, +c.dataset.dbc);
});

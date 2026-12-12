// ---------- ФАЙЛЫ ----------
const fsJoin = (d, n) => (d === '/' ? '' : d) + '/' + n;
const fsParent = p => p === '/' ? '/' : p.replace(/\/[^/]+$/, '') || '/';
async function fsGo(path){
  try {
    S.fs = await api('api/fs/list?path=' + encodeURIComponent(path));
    store.set('fsPath', S.fs.path);
    $('#fs-path').value = S.fs.path;
    renderFiles();
    // размеры папок считает du в фоне — подставляем, когда готовы
    const at = S.fs.path;
    S.fsSizes = null;
    api('api/fs/sizes?path=' + encodeURIComponent(at)).then(d => { if (S.fs?.path === at){ S.fsSizes = d; renderFiles() } }).catch(() => {});
  } catch (e) { toast(e.message, true); if (!S.fs) S.fs = {path: path, entries: [], total: 0}; $('#fs-path').value = S.fs.path }
}
function renderFiles(){
  const r = S.fs; if (!r) return;
  const q = $('#fs-q').value.trim().toLowerCase();
  let es = r.entries;
  if (!$('#fs-hid').checked) es = es.filter(e => !e.name.startsWith('.'));
  if (q) es = es.filter(e => e.name.toLowerCase().includes(q));
  const isDir = e => e.type === 'dir' || e.toDir;
  $('#fs-tbl').innerHTML = (r.path !== '/' ? `<div class="mute" style="padding:4px 2px 8px;font-size:12px">${r.total} шт.${r.total > r.entries.length ? ` (показаны первые ${r.entries.length})` : ''} · ${S.fsSizes ? `всего ${fB(S.fsSizes.total)}${S.fsSizes.partial ? ' (не успело досчитать — часть папок без размера)' : ''}` : 'считаю размер папок…'}</div>` : '') + table('fs-t', [
    {k:'n', t:'Имя', f: e => `${esc(e.name)}${isDir(e) ? '/' : ''}${e.type === 'link' ? ` <span class="dim">→ ${esc(e.target)}</span>` : ''}`, cls: 'nm', s: e => (isDir(e) ? '0' : '1') + e.name.toLowerCase()},
    {k:'s', t:'Размер', n:1, f: e => {
      if (!isDir(e)) return fB(e.size);
      if (!S.fsSizes) return '<span class="dim">…</span>';
      const v = S.fsSizes.sizes[e.name];
      return v == null ? '' : `<span class="mute">${fB(v)}</span>`;
    }, s: e => isDir(e) ? (S.fsSizes?.sizes[e.name] ?? -1) : e.size},
    {k:'m', t:'Права', f: e => `<span class="mute mono">${esc(e.mode)}</span>`},
    {k:'o', t:'Владелец', f: e => `<span class="mute">${esc(e.owner)}${e.group !== e.owner ? ':' + esc(e.group) : ''}</span>`},
    {k:'t', t:'Изменён', f: e => `<span class="mute" title="${new Date(e.mtime).toLocaleString('ru-RU')}">${fAgo(e.mtime)}</span>`, s: e => e.mtime},
    {k:'a', t:'', f: e => `<span style="white-space:nowrap">${isDir(e) ? '' : `<a class="ibtn" href="api/fs/download?path=${encodeURIComponent(fsJoin(r.path, e.name))}" title="скачать" download>⇩</a>`}<button class="ibtn" data-fsren="${esc(e.name)}" title="переименовать">✎</button><button class="ibtn" data-fsdel="${esc(e.name)}" data-fsdir="${isDir(e) && e.type !== 'link' ? 1 : ''}" title="удалить">✕</button></span>`},
  ], es, {row: e => `class="click ${isDir(e) ? 'dir' : ''}" data-fsname="${esc(e.name)}" data-fsd="${isDir(e) ? 1 : ''}"`, empty: 'пусто', keep: !sorts['fs-t']});
  // «..» — всегда первой строкой, на уровень выше
  if (r.path !== '/'){
    const up = `<tr class="click dir" data-fsup title="на уровень выше: ${esc(fsParent(r.path))}"><td class="nm">..</td><td colspan="5"></td></tr>`;
    const t = $('#fs-tbl');
    if (t.querySelector('tbody')) t.querySelector('tbody').insertAdjacentHTML('afterbegin', up);
    else t.insertAdjacentHTML('beforeend', `<table><tbody>${up}</tbody></table>`);
  }
}
document.addEventListener('click', async e => {
  if (S.tab !== 'files') return;
  const ren = e.target.closest('[data-fsren]'), del = e.target.closest('[data-fsdel]');
  if (ren){ e.stopPropagation(); const n = ren.dataset.fsren, to = await askText('Новое имя', n); if (!to || to === n) return;
    try { await post('api/fs/op', {op: 'rename', path: fsJoin(S.fs.path, n), to: fsJoin(S.fs.path, to)}); fsGo(S.fs.path) } catch (er) { toast(er.message, true) } return }
  if (del){ e.stopPropagation(); const n = del.dataset.fsdel, dir = !!del.dataset.fsdir, p = fsJoin(S.fs.path, n);
    if (!await ask(dir ? `Удалить каталог ${p} со всем содержимым?` : `Удалить ${p}?\n\nКопия файла останется в /var/lib/srvagent/backups.`)) return;
    try { await post('api/fs/op', {op: 'delete', path: p, recursive: dir}); toast('удалено'); fsGo(S.fs.path) } catch (er) { toast(er.message, true) } return }
  if (e.target.closest('a,button')) return;
  if (e.target.closest('[data-fsup]')){ fsGo(fsParent(S.fs.path)); return }
  const row = e.target.closest('[data-fsname]'); if (!row) return;
  const p = fsJoin(S.fs.path, row.dataset.fsname);
  row.dataset.fsd ? fsGo(p) : fsOpen(p);
});
$('#fs-path').addEventListener('keydown', e => { if (e.key === 'Enter') fsGo($('#fs-path').value.trim()) });
$('#fs-up').onclick = () => fsGo(fsParent(S.fs?.path || '/'));
$('#fs-bm').onchange = e => { if (e.target.value) fsGo(e.target.value); e.target.value = '' };
['#fs-q', '#fs-hid'].forEach(sel => $(sel).addEventListener('input', () => renderFiles()));
$('#fs-newd').onclick = async () => { const n = await askText('Имя новой папки'); if (!n) return; try { await post('api/fs/op', {op: 'mkdir', path: fsJoin(S.fs.path, n)}); fsGo(S.fs.path) } catch (e) { toast(e.message, true) } };
$('#fs-newf').onclick = async () => { const n = await askText('Имя нового файла'); if (!n) return; const p = fsJoin(S.fs.path, n);
  try { await post('api/fs/write', {path: p, text: '', create: true}); await fsGo(S.fs.path); fsOpen(p) } catch (e) { toast(e.message, true) } };
$('#fs-upl').onclick = () => $('#fs-file').click();
$('#fs-file').onchange = async e => {
  const dir = S.fs.path;
  for (const f of e.target.files){
    if (S.fs.entries.some(x => x.name === f.name) && !await ask(`${f.name} уже есть в ${dir}. Заменить? (старая версия уйдёт в /var/lib/srvagent/backups)`)) continue;
    toast(`загружаю ${f.name}…`);
    try {
      const r = await fetch(`api/fs/upload?dir=${encodeURIComponent(dir)}&name=${encodeURIComponent(f.name)}`, {method: 'POST', headers: {'X-Agent': '1'}, body: f});
      if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || r.statusText);
      toast(`${f.name} загружен`);
    } catch (er) { toast(`${f.name}: ${er.message}`, true) }
  }
  e.target.value = ''; fsGo(dir);
};
async function fsOpen(p){
  drawer(p, '<div class="empty">загружаю…</div>');
  let f;
  try { f = await api('api/fs/read?path=' + encodeURIComponent(p)) } catch (e) { $('#dr-b').innerHTML = `<div class="bad">${esc(e.message)}</div>`; return }
  const dl = `<a class="btn sm" href="api/fs/download?path=${encodeURIComponent(p)}" download>Скачать</a>`;
  const info = `<span class="mute mono" style="font-size:12px">${fB(f.info.size)} · ${esc(f.info.mode)} · ${esc(f.info.owner)}:${esc(f.info.group)} · ${new Date(f.info.mtime).toLocaleString('ru-RU')}</span>`;
  if (f.binary || f.tooBig){
    $('#dr-b').innerHTML = `<div class="tools">${info}<span class="sp"></span>${dl}</div><div class="card empty">${f.tooBig ? 'Файл больше 4 МБ — откройте его скачиванием' : 'Двоичный файл — только скачать'}</div>`;
    return;
  }
  $('#dr-b').innerHTML = `<div class="tools">${info}<span class="sp"></span><span class="mute" id="fs-st"></span>${dl}<button class="btn sm pri" id="fs-save">Сохранить</button></div>
    <textarea id="fs-ed" spellcheck="false" autocomplete="off"></textarea>
    <div class="mute" style="font-size:12px;margin-top:6px">Ctrl/Cmd+S — сохранить. Перед записью старая версия кладётся в /var/lib/srvagent/backups; права и владелец сохраняются.</div>`;
  const ed = $('#fs-ed'); ed.value = f.text; let mtime = f.info.mtime; S.edDirty = false;
  ed.addEventListener('input', () => { S.edDirty = true; $('#fs-st').textContent = 'есть изменения' });
  ed.addEventListener('keydown', e => {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's'){ e.preventDefault(); save() }
    if (e.key === 'Tab'){ e.preventDefault(); const a = ed.selectionStart; ed.setRangeText('\t', a, ed.selectionEnd, 'end'); S.edDirty = true }
  });
  const save = async () => {
    try { const r = await post('api/fs/write', {path: p, text: ed.value, mtime}); mtime = r.mtime; S.edDirty = false; $('#fs-st').textContent = 'сохранено ' + new Date().toLocaleTimeString('ru-RU'); toast('сохранено'); if (S.fs && fsParent(p) === S.fs.path) fsGo(S.fs.path) }
    catch (e) { toast(e.message, true) }
  };
  $('#fs-save').onclick = save;
  ed.focus();
}

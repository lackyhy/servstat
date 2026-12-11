// ---------- ЛОГИ ----------
function hlLog(text, q){
  const qre = q ? (() => { try { return new RegExp(q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'gi') } catch { return null } })() : null;
  return String(text || '').split('\n').map(l => {
    let h = esc(l);
    if (qre) h = h.replace(qre, m => `<mark>${m}</mark>`);
    if (/\b(error|err|fail(ed|ure)?|fatal|panic|crit(ical)?|denied|refused|segfault|oom)\b/i.test(l)) return `<span class="e">${h}</span>`;
    if (/\b(warn(ing)?|timeout|timed out|retry)\b/i.test(l)) return `<span class="w">${h}</span>`;
    return h;
  }).join('\n');
}
async function loadLogs(){
  const src = segVal('#lg-seg');
  const p = new URLSearchParams({n: $('#lg-n').value, q: $('#lg-q').value});
  if (src === 'file'){ if (!$('#lg-file').value) return; p.set('file', $('#lg-file').value) }
  else { p.set('unit', $('#lg-unit').value.trim()); p.set('prio', $('#lg-prio').value); p.set('since', $('#lg-since').value); if ($('#lg-k').checked) p.set('kernel', '1') }
  const out = $('#lg-out');
  const atBottom = out.scrollTop + out.clientHeight >= out.scrollHeight - 30;
  try {
    const d = await api('api/logs?' + p);
    out.innerHTML = d.lines.length ? hlLog(d.lines.join('\n'), $('#lg-q').value) : '<span class="dim">ничего не найдено</span>';
    $('#lg-info').textContent = `${d.lines.length} строк · ${fT(Date.now())}`;
    if (atBottom || !S.logsLoaded) out.scrollTop = out.scrollHeight;
    S.logsLoaded = true;
  } catch (e) { out.innerHTML = `<span class="e">${esc(e.message)}</span>` }
}
async function loadLogFiles(){
  if (S.logFiles) return;
  S.logFiles = await api('api/logfiles');
  $('#lg-file').innerHTML = '<option value="">— файл —</option>' + S.logFiles.map(f => `<option value="${esc(f.path)}">${esc(f.path)} (${fB(f.size)})</option>`).join('');
}
$('#lg-go').onclick = loadLogs;
$('#lg-q').addEventListener('keydown', e => { if (e.key === 'Enter') loadLogs() });
$('#lg-unit').addEventListener('keydown', e => { if (e.key === 'Enter') loadLogs() });
['#lg-prio', '#lg-since', '#lg-n', '#lg-file', '#lg-k'].forEach(s => $(s).addEventListener('change', loadLogs));

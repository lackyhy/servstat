// ---------- команды на нескольких серверах ----------
const CM_PRESETS = [
  ['Нагрузка', 'uptime; free -h | head -2'],
  ['Место на диске', 'df -h -x tmpfs -x devtmpfs -x squashfs -x overlay'],
  ['Что обновится', 'apt-get update -qq 2>/dev/null; apt list --upgradable 2>/dev/null | tail -n +2 | head -100; echo; echo "всего: $(apt list --upgradable 2>/dev/null | tail -n +2 | wc -l)"'],
  ['Нужна перезагрузка?', '[ -f /var/run/reboot-required ] && { echo "НУЖНА"; cat /var/run/reboot-required.pkgs 2>/dev/null | head -20; } || echo "не нужна"'],
  ['Обновить пакеты', 'apt-get update -qq && apt-get -y -o Dpkg::Options::=--force-confold upgrade'],
  ['Перезапустить x-ui', 'systemctl restart x-ui && sleep 2 && systemctl is-active x-ui'],
  ['Упавшие сервисы', 'systemctl --failed --no-legend --plain | awk \'{print $1}\' | sed "s/.service$//" ; echo "—"'],
  ['Почистить журнал', 'journalctl --vacuum-size=200M 2>&1 | tail -2'],
  ['Версия ОС и ядра', '. /etc/os-release; echo "$PRETTY_NAME · $(uname -r)"'],
  ['Перезагрузить', 'systemctl reboot'],
];
// опасное — подтверждение со списком серверов
const CM_DANGER = /\b(reboot|shutdown|poweroff|halt|init\s+[06])\b(?![-.])|\brm\s+-[a-z]*[rf]|\bmkfs|\bdd\s+if=|\bapt(-get)?\s+(-y\s+)?(upgrade|dist-upgrade|full-upgrade|remove|purge|autoremove)|systemctl\s+(stop|restart|disable|mask)|\bkill(all)?\b|iptables\s+-F|ufw\s+(enable|disable|reset)/i;
S.cmSel = new Set(store.get('cmSel', []));
S.cmRuns = [];

function renderCmd(){
  const f = S.fleet; if (!f) return;
  const ok = s => s.state === 'online' && has(s, 'exec');
  const tags = [...new Set(f.servers.flatMap(s => s.tags || []))].sort();
  $('#cm-tags').innerHTML = tags.map(t => `<button class="btn xs" data-cmtag="${esc(t)}">#${esc(t)}</button>`).join(' ');
  const html = f.servers.map(s => {
    const why = s.state !== 'online' ? STATE[s.state] : !has(s, 'exec') ? 'обновите агента' : '';
    return `<label class="${S.cmSel.has(s.id) && !why ? 'on' : ''} ${why ? 'off' : ''}" title="${esc(why || s.host)}"><input type="checkbox" data-cmid="${s.id}" ${S.cmSel.has(s.id) && !why ? 'checked' : ''} ${why ? 'disabled' : ''}>${esc(s.name)}${why ? ` <span class="mute">${esc(why)}</span>` : ''}</label>`;
  }).join('');
  if ($('#cm-srv').dataset.h !== html){ $('#cm-srv').innerHTML = html; $('#cm-srv').dataset.h = html }
  const n = f.servers.filter(s => S.cmSel.has(s.id) && ok(s)).length;
  $('#cm-n').textContent = `выбрано ${n} из ${f.servers.filter(ok).length} на связи`;
  if (!$('#cm-presets').children.length){
    $('#cm-presets').innerHTML = CM_PRESETS.map(([l, c], i) => `<button class="btn xs ${CM_DANGER.test(c) ? 'danger' : ''}" data-cmp="${i}" title="${esc(c)}">${esc(l)}</button>`).join('');
    const hist = store.get('cmHist', []);
    $('#cm-hist').innerHTML = '<option value="">недавние команды…</option>' + hist.map(c => `<option>${esc(c)}</option>`).join('');
  }
}
function cmSelected(){ return (S.fleet?.servers || []).filter(s => S.cmSel.has(s.id) && s.state === 'online' && has(s, 'exec')) }
document.addEventListener('change', e => {
  const c = e.target.closest('[data-cmid]'); if (!c) return;
  c.checked ? S.cmSel.add(c.dataset.cmid) : S.cmSel.delete(c.dataset.cmid);
  store.set('cmSel', [...S.cmSel]); $('#cm-srv').dataset.h = ''; renderCmd();
});
document.addEventListener('click', e => {
  const t = e.target.closest('[data-cmtag]');
  if (t){ (S.fleet?.servers || []).filter(s => (s.tags || []).includes(t.dataset.cmtag)).forEach(s => S.cmSel.add(s.id)); store.set('cmSel', [...S.cmSel]); $('#cm-srv').dataset.h = ''; renderCmd(); return }
  const p = e.target.closest('[data-cmp]');
  if (p){ $('#cm-text').value = CM_PRESETS[+p.dataset.cmp][1]; $('#cm-text').focus(); if (/apt|upgrade/.test($('#cm-text').value)) $('#cm-to').value = '600' }
});
$('#cm-all').onclick = () => { cmSelectable().forEach(s => S.cmSel.add(s.id)); store.set('cmSel', [...S.cmSel]); $('#cm-srv').dataset.h = ''; renderCmd() };
$('#cm-none').onclick = () => { S.cmSel.clear(); store.set('cmSel', []); $('#cm-srv').dataset.h = ''; renderCmd() };
const cmSelectable = () => (S.fleet?.servers || []).filter(s => s.state === 'online' && has(s, 'exec'));
$('#cm-hist').onchange = e => { if (e.target.value){ $('#cm-text').value = e.target.value; e.target.value = '' } };
$('#cm-text').addEventListener('keydown', e => { if ((e.metaKey || e.ctrlKey) && e.key === 'Enter'){ e.preventDefault(); $('#cm-run').click() } });
$('#cm-errs').onchange = () => renderCmdRuns();

$('#cm-run').onclick = async () => {
  const cmd = $('#cm-text').value.trim(), srv = cmSelected();
  if (!cmd){ toast('введите команду', true); return }
  if (!srv.length){ toast('выберите серверы', true); return }
  if (CM_DANGER.test(cmd) && !await ask(`Выполнить на ${srv.length} серверах?\n\n${cmd}\n\n${srv.map(s => '• ' + s.name).join('\n')}`)) return;
  const hist = [cmd, ...store.get('cmHist', []).filter(c => c !== cmd)].slice(0, 30);
  store.set('cmHist', hist);
  $('#cm-hist').innerHTML = '<option value="">недавние команды…</option>' + hist.map(c => `<option>${esc(c)}</option>`).join('');
  $('#cm-run').disabled = true;
  try {
    const r = await send('POST', '/api/fleet/exec', {ids: srv.map(s => s.id), cmd, timeout: +$('#cm-to').value});
    S.cmRuns = r.runs.map(x => ({...x, cmd, lines: [], done: !x.job, ok: false, t0: Date.now()}));
    renderCmdRuns(); pollCmdRuns();
  } catch (e) { toast(e.message, true) }
  $('#cm-run').disabled = false;
};
let cmT = null;
async function pollCmdRuns(){
  clearTimeout(cmT);
  const live = S.cmRuns.filter(r => !r.done);
  await Promise.all(live.map(async r => {
    try {
      const j = await api(`/s/${r.id}/api/jobs/${r.job}`);
      r.lines = j.lines; r.done = j.done; r.ok = j.ok; r.err = j.err || r.err;
      if (j.done) r.t1 = Date.now();
    } catch (e) { r.fails = (r.fails || 0) + 1; if (r.fails > 10){ r.done = true; r.err = e.message } }
  }));
  renderCmdRuns();
  if (S.cmRuns.some(r => !r.done)) cmT = setTimeout(pollCmdRuns, 1000);
}
function renderCmdRuns(){
  const rs = S.cmRuns; $('#cm-bar').style.display = rs.length ? '' : 'none';
  const done = rs.filter(r => r.done), bad = done.filter(r => !r.ok);
  $('#cm-sum').innerHTML = `${esc(rs[0]?.cmd || '')} · готово ${done.length} из ${rs.length}${bad.length ? ` · <span class="bad">ошибок ${bad.length}</span>` : ''}`;
  const show = $('#cm-errs').checked ? rs.filter(r => r.done && !r.ok) : rs;
  const strip = l => l.replace(/^\d\d:\d\d:\d\d  /, '');
  $('#cm-out').innerHTML = show.map((r, i) => {
    const st = !r.job ? `<span class="bad">${esc(r.err)}</span>` : !r.done ? '<span class="warn">выполняется…</span>' : r.ok ? '<span class="ok">✓ готово</span>' : `<span class="bad">✗ ${esc(r.err || 'ошибка')}</span>`;
    const lines = (r.lines || []).map(strip).filter(l => !/^[✓✗] /.test(l)); // итог и так в шапке карточки
    return `<div class="card cm-run ${r.done && !r.ok ? 'fail' : ''}"><div class="hd"><b>${esc(r.name)}</b>${st}<span class="sp"></span><span class="mute" style="font-size:12px">${r.t1 ? ((r.t1 - r.t0) / 1000).toFixed(1) + ' с' : ''}</span>${lines.length ? `<button class="btn xs" data-cmcopy="${i}">копировать</button>` : ''}</div>
      ${lines.length ? `<pre>${esc(lines.join('\n'))}</pre>` : ''}</div>`;
  }).join('');
  $$('#cm-out pre').forEach(p => { p.scrollTop = p.scrollHeight });
}
document.addEventListener('click', e => {
  const b = e.target.closest('[data-cmcopy]'); if (!b) return;
  const show = $('#cm-errs').checked ? S.cmRuns.filter(r => r.done && !r.ok) : S.cmRuns, r = show[+b.dataset.cmcopy];
  navigator.clipboard.writeText((r.lines || []).map(l => l.replace(/^\d\d:\d\d:\d\d  /, '')).join('\n')).then(() => toast('скопировано'));
});

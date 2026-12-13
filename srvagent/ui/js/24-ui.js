// ---------- drawer, сегменты, вкладки ----------
function drawer(title, body){ if (S.edDirty){ ask('В файле есть несохранённые изменения. Закрыть без сохранения?').then(ok => { if (ok){ S.edDirty = false; drawer(title, body) } }); return } S.edDirty = false; clearInterval(S.drTimer); S.drTimer = null; $('#drawer').classList.remove('wide', 'edw'); DB = null; $('#dr-t').textContent = title; $('#dr-b').innerHTML = body; $('#drawer').classList.add('on') }
function closeDrawer(){
  if (S.edDirty && $('#drawer').classList.contains('on')){ ask('В файле есть несохранённые изменения. Закрыть без сохранения?').then(ok => { if (ok){ S.edDirty = false; closeDrawer() } }); return }
  S.edDirty = false; $('#drawer').classList.remove('on'); clearInterval(S.drTimer); S.drTimer = null;
}
$('#dr-x').onclick = closeDrawer;
// клик мимо панели закрывает её; клик по другой строке просто переключит содержимое
const OPENERS = '[data-pid],[data-flow],[data-seq],[data-cid],[data-unit],[data-cact],[data-sig],[data-act],[data-txpane],[data-tx]';
document.addEventListener('mousedown', e => {
  const dr = $('#drawer');
  if (!dr.classList.contains('on') || dr.contains(e.target) || e.target.closest(OPENERS)) return;
  closeDrawer();
});
document.addEventListener('keydown', e => {
  if (e.key === 'Escape') closeDrawer();
  if (e.key === ' ' && !/INPUT|SELECT|TEXTAREA|BUTTON/.test(document.activeElement.tagName)){ e.preventDefault(); togglePause() }
});
function segVal(sel){ return $(sel + ' button.on').dataset.v }
function setSeg(sel, v){ $$(sel + ' button').forEach(b => b.classList.toggle('on', b.dataset.v === v)) }
for (const sel of ['#po-seg', '#tr-seg', '#sv-seg', '#lg-seg', '#ct-seg']){
  $(sel).addEventListener('click', e => {
    const b = e.target.closest('button'); if (!b) return;
    setSeg(sel, b.dataset.v);
    if (sel === '#tr-seg'){ S.trSub = b.dataset.v; store.set('trSub', S.trSub); if (S.trSub === 'pkts' && !S.pk.init) S.pk.since = Math.max(0, (S.traffic?.lastSeq || 0) - 2000); refreshNow(); return }
    if (sel === '#lg-seg'){ const f = b.dataset.v === 'file'; $('#lg-j').style.display = f ? 'none' : 'contents'; $('#lg-file').style.display = f ? '' : 'none'; if (f) loadLogFiles().catch(e => toast(e.message, true)); return }
    render();
  });
}
setSeg('#tr-seg', S.trSub);
setSeg('#ov-rng', S.ovRange);
['#pr-q', '#pr-k', '#pr-net', '#pr-tree', '#ct-q', '#ct-grp', '#po-proto', '#po-state', '#po-q', '#po-pub', '#sv-q', '#sv-orig'].forEach(s => $(s).addEventListener('input', () => render()));
const EMBED = document.documentElement.classList.contains('embed');
function togglePause(){ S.paused = !S.paused; $('#pauseBtn').textContent = EMBED ? (S.paused ? '▶' : '‖') : S.paused ? '▶ продолжить' : '‖ пауза'; $('#pauseBtn').classList.toggle('on', S.paused); if (!S.paused) refreshNow() }
$('#pauseBtn').onclick = togglePause;
if (EMBED){ const p = $('#pauseBtn'); p.classList.add('tabpause'); p.textContent = '‖'; p.title = 'пауза автообновления (пробел)'; $('#tabs').appendChild(p) }
$('#privBtn').onclick = () => { const on = !document.body.classList.contains('showpriv'); document.body.classList.toggle('showpriv', on); try { localStorage.setItem('hub.showPriv', JSON.stringify(on)) } catch {} };
$('#tabs').addEventListener('click', e => { const b = e.target.closest('button[data-tab]'); if (b) setTab(b.dataset.tab) });
const TABS = ['overview','procs','ports','traffic','services','containers','tmux','xray','xui','files','term','logs','security'];
function setTab(t){
  if (!TABS.includes(t)) t = 'overview';
  S.tab = t; store.set('tab', t);
  if (location.hash !== '#' + t) history.replaceState(null, '', '#' + t);
  $$('#tabs button').forEach(b => b.classList.toggle('on', b.dataset.tab === t));
  $$('.tab').forEach(s => s.classList.toggle('on', s.id === 't-' + t));
  if (t === 'logs' && !S.logsLoaded) loadLogs();
  if (t === 'files' && !S.fs) fsGo(store.get('fsPath', '/etc'));
  if (t === 'term') termOpen();
  if (t === 'security' && !S.ssh) loadSecurity().catch(e => toast(e.message, true));
  refreshNow();
}

// вкладки только для того, что есть на сервере (docker, tmux, xray, 3x-ui)
function applyFeatures(f){
  if (!f) return;
  $$('#tabs [data-feat]').forEach(b => { b.hidden = !f[b.dataset.feat] });
  const cur = $(`#tabs [data-tab="${S.tab}"]`);
  if (cur && cur.hidden) setTab('overview');
}
function render(){
  renderHeader();
  switch (S.tab){
    case 'overview': renderOverview(); break;
    case 'procs': renderProcs(); break;
    case 'ports': renderPorts(); break;
    case 'traffic': renderChips(); renderTraffic(); break;
    case 'services': renderServices(); break;
    case 'containers': renderContainers(); break;
    case 'tmux': renderTmux(); break;
    case 'xray': renderXray(); break;
    case 'xui': renderXUI(); break;
    case 'files': renderFiles(); break;
    case 'security': renderSecurity(); break;
  }
}

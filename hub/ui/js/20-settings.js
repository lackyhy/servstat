// ---------- настройки хаба ----------
const ACCENTS = [['', 'по умолчанию'], ['#5aa9ff', 'синий'], ['#45c08a', 'зелёный'], ['#9b8cf2', 'фиолетовый'], ['#f0a04b', 'оранжевый'], ['#ff7eb6', 'розовый'], ['#56b6c2', 'бирюзовый']];
let stSet = null;
async function settingsLoad(){
  // внешний вид — локально
  const th = store.get('theme', 'dark');
  $$('#st-theme button').forEach(b => b.classList.toggle('on', b.dataset.v === th));
  const acc = store.get('accent', '');
  $('#st-acc').innerHTML = ACCENTS.map(([c, n]) => `<button data-acc="${c}" title="${n}" class="${c === acc ? 'on' : ''}" style="background:${c || 'linear-gradient(135deg,#5aa9ff 50%,#1f6fd1 50%)'}"></button>`).join('');
  $('#st-priv').checked = document.body.classList.contains('showpriv');
  try {
    const [r, n] = await Promise.all([api('/api/settings'), api('/api/notify')]);
    stSet = r.settings;
    const i = r.info, f = S.fleet;
    $('#st-hv').textContent = `${i.hubVersion} · интерфейс ${i.ui}`; $('#st-av').textContent = i.agentVersion; $('#st-os').textContent = i.os;
    $('#st-dir').textContent = i.dataDir; $('#st-srvfile').textContent = i.servers;
    $('#st-au').checked = stSet.autoUpdateAgents; $('#st-bk').value = String(stSet.backupHours);
    const old = (f?.servers || []).filter(s => s.outdated);
    $('#st-old').innerHTML = old.length ? `<span class="warn">${old.length}: ${old.map(s => esc(s.name)).join(', ')}</span>` : '<span class="ok">нет — все на ' + esc(i.agentVersion) + '</span>';
    $('#st-upd').disabled = !old.length;
    const ns = n.settings;
    $('#st-nt').innerHTML = ns.enabled ? `<span class="ok">включены</span> · правил: ${Object.values(ns.rules).filter(x => x.on).length}` : '<span class="mute">выключены</span>';
  } catch (e) { toast(e.message, true) }
}
async function stSave(patch){
  try { stSet = {...stSet, ...patch}; await send('PUT', '/api/settings', stSet); toast('сохранено') } catch (e) { toast(e.message, true) }
}
$('#st-theme').addEventListener('click', e => { const b = e.target.closest('button'); if (!b) return; store.set('theme', b.dataset.v); applyTheme(); settingsLoad(); render() });
document.addEventListener('click', e => { const b = e.target.closest('[data-acc]'); if (!b) return; store.set('accent', b.dataset.acc); applyTheme(); settingsLoad(); render() });
$('#st-priv').onchange = e => { document.body.classList.toggle('showpriv', e.target.checked); store.set('showPriv', e.target.checked) };
$('#st-au').onchange = e => stSave({autoUpdateAgents: e.target.checked});
$('#st-bk').onchange = e => stSave({backupHours: +e.target.value});
$('#st-nt-open').onclick = () => openNotify();
$('#st-exp').onclick = () => $('#exportBtn').click();
$('#st-imp').onclick = () => $('#importBtn').click();
$('#st-upd').onclick = () => $('#updAll').click();

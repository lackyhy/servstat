// ---------- действия ----------
function toggleMenu(e, id){
  e.stopPropagation();
  const was = S.menuOpen === id;
  $$('.menu.on').forEach(m => m.classList.remove('on'));
  S.menuOpen = was ? null : id;
  if (!was) $(`#mn-${id}`).classList.add('on');
}
document.addEventListener('click', () => { if (S.menuOpen){ S.menuOpen = null; $$('.menu.on').forEach(m => m.classList.remove('on')) } });
const srvById = id => S.fleet?.servers.find(s => s.id === id);

async function reconnect(id){ try { await send('POST', `/api/servers/${id}/reconnect`); toast('переподключаюсь…'); setTimeout(load, 1500) } catch (e) { toast(e.message, true) } }
async function install(id){
  const s = srvById(id);
  if (!await ask(`Установить / обновить srvagent ${S.fleet.agentVersion} на «${s.name}» (${s.host})?\n\nХаб загрузит бинарник в /opt/srvagent и создаст systemd-сервис srvagent.`)) return;
  try { const r = await send('POST', `/api/servers/${id}/install`); showJob(r.job, `Установка агента: ${s.name}`) } catch (e) { toast(e.message, true) }
}
async function removeSrv(id, uninstall){
  const s = srvById(id);
  const q = uninstall ? `Удалить агента с «${s.name}» (остановить сервис, удалить /opt/srvagent) и убрать сервер из хаба?` : `Убрать «${s.name}» из хаба? Агент на сервере продолжит работать.`;
  if (!await ask(q)) return;
  try {
    const r = await send('DELETE', `/api/servers/${id}` + (uninstall ? '?uninstall=1' : ''));
    if (r.job) showJob(r.job, `Удаление агента: ${s.name}`); else toast('сервер убран');
    if (S.route.id === id) location.hash = '#/';
    load();
  } catch (e) { toast(e.message, true) }
}
async function toggleDisabled(id){ const s = srvById(id); try { await send('PATCH', `/api/servers/${id}`, {disabled: !s.disabled}); load() } catch (e) { toast(e.message, true) } }
$('#updAll').onclick = async () => {
  if (!await ask(`Обновить агента до ${S.fleet.agentVersion} на всех серверах со старой версией?`)) return;
  try { const r = await send('POST', '/api/update-all'); toast(`запущено обновлений: ${r.jobs.length}`); if (r.jobs.length === 1) showJob(r.jobs[0], 'Обновление агента') } catch (e) { toast(e.message, true) }
};

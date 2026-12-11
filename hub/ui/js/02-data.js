// ---------- данные ----------
async function load(){
  try {
    S.fleet = await api('/api/fleet');
    // хаб обновился — подтягиваем новый интерфейс, а не работаем на старом коде из открытой вкладки
    if (S.fleet.ui && S.uiHash && S.fleet.ui !== S.uiHash && !$('.modal.on')){ location.reload(); return }
    S.uiHash = S.uiHash || S.fleet.ui;
    render();
  }
  catch (e) { $('#hstats').innerHTML = `<span class="bad">хаб недоступен: ${esc(e.message)}</span>` }
}
setInterval(() => { if (!document.hidden) load() }, 3000);
document.addEventListener('visibilitychange', () => { if (!document.hidden) load() });
// умеет ли агент сервера функцию (старым агентам предлагаем обновиться)
const has = (srv, cap) => !!(srv?.sum?.caps || []).includes(cap);

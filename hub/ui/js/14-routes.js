// ---------- маршруты ----------
function route(){
  const h = location.hash.replace(/^#\/?/, '');
  const m = h.match(/^s\/([0-9a-f]+)(?:\/(\w+))?/);
  if (m){
    const prev = S.route;
    S.route = {id: m[1], tab: m[2] || ''};
    document.body.classList.add('srvmode'); document.body.classList.remove('cmdmode', 'searchmode', 'fleetmode', 'settingsmode', 'eventsmode', 'statusmode', 'statsmode', 'secmode', 'vpnmode', 'reachmode');
    if (prev.id !== m[1] || (m[2] && prev.tab !== m[2])) $('#frame').src = `/s/${m[1]}/` + (m[2] ? '#' + m[2] : '');
    renderSrv();
  } else if (h === 'events' || h.startsWith('events/')){
    const id = h.split('/')[1] || null;
    S.route = {page: 'events', ev: id};
    document.body.classList.remove('srvmode', 'cmdmode', 'searchmode', 'fleetmode', 'settingsmode', 'statusmode', 'statsmode', 'secmode', 'vpnmode', 'reachmode');
    document.body.classList.add('eventsmode');
    $('#frame').src = 'about:blank';
    evOpen(id);
  } else if (h === 'reach'){
    S.route = {page: 'reach'};
    document.body.classList.remove('srvmode', 'cmdmode', 'searchmode', 'fleetmode', 'settingsmode', 'eventsmode', 'statusmode', 'statsmode', 'secmode', 'vpnmode');
    document.body.classList.add('reachmode');
    $('#frame').src = 'about:blank';
    reachLoad();
  } else if (h === 'vpn'){
    S.route = {page: 'vpn'};
    document.body.classList.remove('srvmode', 'cmdmode', 'searchmode', 'fleetmode', 'settingsmode', 'eventsmode', 'statusmode', 'statsmode', 'secmode', 'reachmode');
    document.body.classList.add('vpnmode');
    $('#frame').src = 'about:blank';
    vpnLoad();
  } else if (h === 'security'){
    S.route = {page: 'security'};
    document.body.classList.remove('srvmode', 'cmdmode', 'searchmode', 'fleetmode', 'settingsmode', 'eventsmode', 'statusmode', 'statsmode', 'vpnmode', 'reachmode');
    document.body.classList.add('secmode');
    $('#frame').src = 'about:blank';
    secLoad();
  } else if (h === 'stats'){
    S.route = {page: 'stats'};
    document.body.classList.remove('srvmode', 'cmdmode', 'searchmode', 'fleetmode', 'settingsmode', 'eventsmode', 'statusmode', 'secmode', 'vpnmode', 'reachmode');
    document.body.classList.add('statsmode');
    $('#frame').src = 'about:blank';
    statsLoad();
  } else if (h === 'status'){
    S.route = {page: 'status'};
    document.body.classList.remove('srvmode', 'cmdmode', 'searchmode', 'fleetmode', 'settingsmode', 'eventsmode', 'statsmode', 'secmode', 'vpnmode', 'reachmode');
    document.body.classList.add('statusmode');
    $('#frame').src = 'about:blank';
    upLoad();
  } else if (h === 'cmd' || h === 'fleet' || h === 'settings' || h.startsWith('search')){
    document.body.classList.remove('eventsmode', 'statusmode', 'statsmode', 'secmode', 'vpnmode', 'reachmode');
    S.route = {page: h === 'cmd' ? 'cmd' : h === 'fleet' ? 'fleet' : h === 'settings' ? 'settings' : 'search'};
    document.body.classList.toggle('settingsmode', h === 'settings');
    if (h === 'settings') settingsLoad();
    document.body.classList.remove('srvmode');
    document.body.classList.toggle('cmdmode', h === 'cmd');
    document.body.classList.toggle('fleetmode', h === 'fleet');
    document.body.classList.toggle('searchmode', h.startsWith('search'));
    if (h === 'fleet') fleetLoad();
    $('#frame').src = 'about:blank';
    if (h === 'cmd') renderCmd();
    else if (h === 'fleet' || h === 'settings') {}
    else { const q = decodeURIComponent(h.replace(/^search\/?/, '')); if (q && q !== S.searchQ) runSearch(q) }
  } else {
    S.route = {};
    document.body.classList.remove('srvmode', 'cmdmode', 'searchmode', 'fleetmode', 'settingsmode', 'eventsmode', 'statusmode', 'statsmode', 'secmode', 'vpnmode', 'reachmode');
    $('#frame').src = 'about:blank';
    if (h === 'add'){ history.replaceState(null, '', '#/'); openEdit() }
    if (h === 'import'){ history.replaceState(null, '', '#/'); openImport() }
    const sh = h.match(/^share\/([0-9a-f]+)/);
    if (sh){ history.replaceState(null, '', '#/'); shareSrv(sh[1]) }
    const im = h.match(/^import\/([A-Za-z0-9_-]+)/);
    if (im){
      history.replaceState(null, '', '#/');
      openEdit().then(() => { $('#ed-code').value = 'servstat:' + im[1]; $('#ed-code').dispatchEvent(new Event('input')) });
    }
    renderDash();
  }
}
window.addEventListener('hashchange', route);
window.addEventListener('hashchange', () => mtabSync());

function render(){
  renderHeader(); mtabSync();
  if (S.route.id) renderSrv(); else if (S.route.page === 'cmd') renderCmd(); else if (!S.route.page) renderDash();
  else if (S.route.page === 'reach' && RC && !$('#rc-m table')) reachDraw();
  else if (S.route.page === 'vpn' && S.fleet && VC && !$('#vc-from')?.options.length) vcDraw(); // список серверов пришёл позже
  else if (S.route.page === 'events' && S.fleet && !evState.named){ evState.named = true; evDraw() } // имена серверов пришли позже ленты
}

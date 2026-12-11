// ---------- маршруты ----------
function route(){
  const h = location.hash.replace(/^#\/?/, '');
  const m = h.match(/^s\/([0-9a-f]+)(?:\/(\w+))?/);
  if (m){
    const prev = S.route;
    S.route = {id: m[1], tab: m[2] || ''};
    document.body.classList.add('srvmode');
    if (prev.id !== m[1] || (m[2] && prev.tab !== m[2])) $('#frame').src = `/s/${m[1]}/` + (m[2] ? '#' + m[2] : '');
    renderSrv();
  } else {
    S.route = {};
    document.body.classList.remove('srvmode');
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

function render(){
  renderHeader();
  if (S.route.id) renderSrv(); else renderDash();
}

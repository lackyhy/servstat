// ---------- тулбар ----------
$('#alertsHead').onclick = () => { S.alertsFolded = !S.alertsFolded; store.set('alertsFolded', S.alertsFolded); $('#alertsCard').classList.toggle('folded', S.alertsFolded) };
$('#q').addEventListener('input', e => { S.q = e.target.value; renderDash() });
$('#sort').value = S.sort;
$('#sort').onchange = e => { S.sort = e.target.value; store.set('sort', S.sort); renderDash() };
$$('#view button').forEach(b => b.classList.toggle('on', b.dataset.v === S.view));
$('#view').onclick = e => { const b = e.target.closest('button'); if (!b) return; S.view = b.dataset.v; store.set('view', S.view); $$('#view button').forEach(x => x.classList.toggle('on', x === b)); renderDash() };
$('#tagchips').onclick = e => { const b = e.target.closest('[data-tag]'); if (!b) return; S.tag = b.dataset.tag; store.set('tag', S.tag); renderDash() };
window.addEventListener('resize', () => { if (!S.route.id) renderDash() });
// старт — в 99-start.js: после того как подключены все модули (страницы «Графики», «Команды», «Настройки»)

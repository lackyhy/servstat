// ---------- поделиться / импорт ----------
// код: servstat:<base64url(JSON {v,name,host,port,agentPort,tags})>; ссылка: …/#/import/<base64url>
function decodeShare(text){
  text = String(text || '').trim();
  let b64 = text;
  const m = text.match(/#\/import\/([A-Za-z0-9_-]+)/);
  if (m) b64 = m[1];
  else if (text.startsWith('servstat:')) b64 = text.slice(9);
  else if (text.startsWith('{')) return JSON.parse(text);
  b64 = b64.replace(/-/g, '+').replace(/_/g, '/');
  while (b64.length % 4) b64 += '=';
  const bytes = Uint8Array.from(atob(b64), c => c.charCodeAt(0));
  const cfg = JSON.parse(new TextDecoder().decode(bytes));
  if (!cfg || !cfg.host) throw new Error('в коде нет адреса сервера');
  return cfg;
}
function fillFromShare(cfg){
  $('#ed-host').value = cfg.host || '';
  $('#ed-port').value = cfg.port || '';
  $('#ed-name').value = cfg.name || '';
  $('#ed-tags').value = (cfg.tags || []).join(', ');
  $('#ed-aport').value = cfg.agentPort || 9300;
  const dup = (S.fleet?.servers || []).find(x => x.host === cfg.host && (x.port || 0) === (cfg.port || 0));
  const h = $('#ed-code-h');
  h.style.display = '';
  h.innerHTML = dup ? `<span class="warn">Такой сервер уже есть: «${esc(dup.name)}».</span>` : `<span class="ok">Заполнено из кода: ${esc(cfg.name || cfg.host)}.</span> Проверьте поля и нажмите «Добавить».`;
}
$('#ed-code').addEventListener('input', e => {
  const v = e.target.value.trim(); if (!v) { $('#ed-code-h').style.display = 'none'; return }
  try { fillFromShare(decodeShare(v)) } catch (er) { const h = $('#ed-code-h'); h.style.display = ''; h.innerHTML = '<span class="bad">Код не распознан — нужен servstat:… или ссылка …#/import/…</span>' }
});

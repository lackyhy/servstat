// ---------- импорт пачкой ----------
function parseImport(text){
  const tokens = String(text || '').split('\n').map(l => l.replace(/(^|\s)#.*$/, '')).join(' ').split(/\s+/).filter(Boolean);
  const out = [], seen = new Set();
  for (const tk of tokens){
    let cfg = null, err = '';
    try { cfg = decodeShare(tk) } catch (e) { err = 'не распознан' }
    if (!cfg){ out.push({raw: tk, err}); continue }
    const key = cfg.host + ':' + (cfg.port || 0) + ':' + (cfg.agentPort || 9300);
    const dup = (S.fleet?.servers || []).find(x => x.host === cfg.host && (x.port || 0) === (cfg.port || 0) && (x.agentPort || 9300) === (cfg.agentPort || 9300));
    if (dup) out.push({cfg, skip: `уже есть: «${dup.name}»`});
    else if (seen.has(key)) out.push({cfg, skip: 'повтор в списке'});
    else { seen.add(key); out.push({cfg}) }
  }
  return out;
}
function renderImport(){
  const items = parseImport($('#im-text').value);
  const ok = items.filter(i => i.cfg && !i.skip);
  $('#im-list').innerHTML = items.map(i => i.err
    ? `<div class="bad">✕ ${esc(i.raw.slice(0, 40))}… — ${i.err}</div>`
    : `<div class="${i.skip ? 'mute' : 'ok'}">${i.skip ? '−' : '+'} <b>${esc(i.cfg.name || i.cfg.host)}</b> <span class="mute mono">${esc(i.cfg.host)}${i.cfg.port ? ':' + i.cfg.port : ''}</span>${i.skip ? ' — ' + esc(i.skip) : ''}</div>`).join('');
  $('#im-go').disabled = !ok.length;
  $('#im-go').textContent = ok.length > 1 ? `Импортировать (${ok.length})` : 'Импортировать';
}
function openImport(prefill){
  $('#im-text').value = prefill || ''; $('#im-inst').checked = false; renderImport();
  $('#m-import').classList.add('on'); setTimeout(() => $('#im-text').focus(), 30);
}
$('#importBtn').onclick = () => openImport();
// файл экспорта: кнопкой или перетаскиванием в поле
const imLoad = async f => {
  if (!f) return;
  if (f.size > 2e6){ toast('файл слишком большой', true); return }
  const t = await f.text();
  const cur = $('#im-text').value.trim();
  $('#im-text').value = (cur ? cur + '\n' : '') + t;
  $('#im-file-n').textContent = f.name;
  renderImport();
};
$('#im-file-btn').onclick = () => $('#im-file').click();
$('#im-file').onchange = e => { imLoad(e.target.files[0]); e.target.value = '' };
$('#im-text').addEventListener('dragover', e => { e.preventDefault(); e.target.style.borderColor = 'var(--acc)' });
$('#im-text').addEventListener('dragleave', e => { e.target.style.borderColor = '' });
$('#im-text').addEventListener('drop', e => { e.preventDefault(); e.target.style.borderColor = ''; imLoad(e.dataTransfer.files[0]) });
$('#exportBtn').onclick = async () => {
  try {
    const r = await api('/api/export');
    if (!r.count){ toast('серверов пока нет', true); return }
    $('#ex-title').textContent = `Экспорт серверов (${r.count})`;
    $('#ex-text').value = r.text;
    $('#m-export').classList.add('on');
    setTimeout(() => $('#ex-text').select(), 30);
  } catch (e) { toast(e.message, true) }
};
$('#ex-copy').onclick = () => navigator.clipboard.writeText($('#ex-text').value).then(() => toast('скопировано — вставьте в «Импорт» на другом компьютере'), () => { $('#ex-text').select(); toast('не удалось скопировать — выделено, нажмите Cmd/Ctrl+C', true) });
$('#im-text').addEventListener('input', renderImport);
$('#im-go').onclick = async () => {
  const items = parseImport($('#im-text').value).filter(i => i.cfg && !i.skip), inst = $('#im-inst').checked;
  const jobs = []; let added = 0, failed = [];
  for (const {cfg} of items){
    try {
      const r = await send('POST', '/api/servers', {name: cfg.name || '', host: cfg.host, port: cfg.port || 0, agentPort: cfg.agentPort || 9300, tags: cfg.tags || [],
        trafficLimitGb: +cfg.trafficLimitGb || 0, trafficResetDay: +cfg.trafficResetDay || 0, trafficMode: cfg.trafficMode || 'sum', install: inst});
      added++; if (r.job) jobs.push([r.job, cfg.name || cfg.host]);
    } catch (e) { failed.push(`${cfg.name || cfg.host}: ${e.message}`) }
  }
  closeModals(); load();
  if (failed.length) toast('не добавлены: ' + failed.join('; '), true); else toast(`добавлено серверов: ${added}`);
  if (jobs.length === 1) showJob(jobs[0][0], `Установка агента: ${jobs[0][1]}`);
};

async function shareSrv(id){
  try {
    const r = await api(`/api/servers/${id}/share`);
    $('#sh-title').textContent = `Поделиться «${r.name}»`;
    $('#sh-code').value = r.code; $('#sh-link').value = r.link;
    $('#m-share').classList.add('on');
    setTimeout(() => $('#sh-code').select(), 30);
  } catch (e) { toast(e.message, true) }
}
async function copyText(el, msg){
  try { await navigator.clipboard.writeText(el.value) } catch { el.select(); document.execCommand('copy') }
  toast(msg);
}
$('#sh-copy').onclick = () => copyText($('#sh-code'), 'код скопирован');
$('#sh-copy-link').onclick = () => copyText($('#sh-link'), 'ссылка скопирована');
$('#ed-save').onclick = async () => {
  const body = {host: $('#ed-host').value.trim(), port: +$('#ed-port').value || 0, name: $('#ed-name').value.trim(), agentPort: +$('#ed-aport').value || 9300, trafficLimitGb: +$('#ed-tlim').value || 0, trafficResetDay: +$('#ed-tday').value || 0, trafficMode: $('#ed-tmode').value, tags: $('#ed-tags').value.split(',').map(t => t.trim()).filter(Boolean)};
  if (!body.host){ toast('укажите SSH-адрес', true); return }
  const inst = $('#ed-inst').checked;
  try {
    let id = editId, job;
    Object.assign(body, authBody());
    const authing = body.genKey || body.publicKey;
    if (authing) { $('#ed-save').disabled = true; $('#ed-save').textContent = 'добавляю ключ на сервер…' }
    let r;
    try {
      if (editId){ r = await send('PATCH', `/api/servers/${editId}`, body); if (inst) job = (await send('POST', `/api/servers/${editId}/install`)).job }
      else { r = await send('POST', '/api/servers', {...body, install: inst}); id = r.server.id; job = r.job }
    } finally { $('#ed-save').disabled = false; $('#ed-save').textContent = editId ? 'Сохранить' : 'Добавить' }
    closeModals();
    if (r?.authErr) toast('сервер сохранён, но ' + r.authErr, true);
    if (job) showJob(job, `Установка агента: ${body.name || body.host}`); else if (!r?.authErr) toast(r?.authNote ? 'сохранено · ' + r.authNote : 'сохранено');
    load();
  } catch (e) { toast(e.message, true) }
};
$('#m-edit').addEventListener('keydown', e => { if (e.key === 'Enter' && e.target.tagName === 'INPUT') $('#ed-save').click() });

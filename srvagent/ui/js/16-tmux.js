// ---------- TMUX ----------
function renderTmux(){
  const r = S.tmux, el = $('#tx-list'); if (!r) return;
  if (!r.available){ el.innerHTML = '<div class="card empty">tmux на сервере не установлен</div>'; $('#tx-n').textContent = ''; return }
  const q = $('#tx-q').value.trim().toLowerCase();
  let ss = r.sessions;
  if (q) ss = ss.filter(s => [s.name, s.user, ...s.windows.flatMap(w => [w.name, ...w.panes.flatMap(p => [p.command, p.path, p.title])])].join(' ').toLowerCase().includes(q));
  $('#tx-n').textContent = `${ss.length} из ${r.sessions.length} сессий · ${r.version || ''}`;
  if (!r.sessions.length){ el.innerHTML = '<div class="card empty">tmux-сессий нет. Создайте новую справа вверху.</div>'; return }
  const btn = (act, s, label, cls) => `<button class="btn xs ${cls || ''}" data-tx="${act}" data-sock="${esc(s.socket)}" data-target="=${esc(s.name)}" data-sname="${esc(s.name)}">${label}</button>`;
  el.innerHTML = ss.map(s => `<div class="card" style="margin-bottom:12px">
    <div style="display:flex;flex-wrap:wrap;gap:8px 14px;align-items:center;margin-bottom:10px">
      <span class="dot ${s.attached ? 'running' : 'paused'}"></span><b style="font:600 15px var(--mono)">${esc(s.name)}</b>
      <span class="tag ${s.user === 'root' ? 'warn' : ''}">${esc(s.user)}</span>
      <span class="${s.attached ? 'ok' : 'mute'}" style="font-size:12px">${s.attached ? 'подключено: ' + s.attached : 'не подключена'}</span>
      <span class="mute" style="font-size:12px">создана ${fAgo(s.created)} · активность ${fAgo(s.activity)}</span>
      <span class="sp"></span>
      ${btn('new-window', s, '+ окно')}${btn('rename', s, 'переименовать')}${s.attached ? btn('detach', s, 'отключить клиентов') : ''}${btn('kill-session', s, 'закрыть', 'danger')}
    </div>
    <div class="tw"><table><thead><tr><th>Окно</th><th>Панель</th><th>Команда</th><th>Папка</th><th class="n">Размер</th><th class="n">PID</th><th></th></tr></thead><tbody>
    ${s.windows.map(w => w.panes.map((p, i) => `<tr class="click" data-txpane="${esc(p.id)}" data-sock="${esc(s.socket)}" data-label="${esc(s.name)}:${w.index}.${p.index}">
      <td>${i ? '' : `<b>${w.index}</b>:${esc(w.name)}${w.active ? ' <span class="dim">*</span>' : ''}`}</td>
      <td class="mute">${p.index}${p.active ? ' <span class="ok">●</span>' : ''} <span class="dim">${esc(p.id)}</span></td>
      <td><b class="${p.dead ? 'bad' : ''}">${esc(p.command)}</b>${p.dead ? ' <span class="tag bad">завершена</span>' : ''}</td>
      <td class="mute ell">${esc(p.path)}</td><td class="n mute">${esc(p.size)}</td>
      <td class="n">${p.pid ? `<span class="f" data-pid="${p.pid}">${p.pid}</span>` : ''}</td>
      <td style="white-space:nowrap"><button class="ibtn" data-tx="split" data-sock="${esc(s.socket)}" data-target="${esc(p.id)}" title="разделить панель">⊟</button><button class="ibtn" data-tx="kill-pane" data-sock="${esc(s.socket)}" data-target="${esc(p.id)}" data-sname="${esc(s.name)}:${w.index}.${p.index}" title="закрыть панель">✕</button></td>
    </tr>`).join('')).join('')}
    </tbody></table></div></div>`).join('');
}
async function txAction(act, sock, target, sname){
  let name = '';
  if (act === 'kill-session' && !await ask(`Закрыть tmux-сессию «${sname}» со всеми окнами и процессами в ней?`)) return;
  if (act === 'kill-pane' && !await ask(`Закрыть панель ${sname} и процесс в ней?`)) return;
  if (act === 'rename'){ name = await askText('Новое имя сессии', sname); if (!name) return }
  try { await post('api/tmux/action', {action: act, socket: sock, target, name}); toast('готово'); refreshNow() } catch (e) { toast(e.message, true) }
}
document.addEventListener('click', e => {
  const b = e.target.closest('[data-tx]');
  if (b){ e.stopPropagation(); txAction(b.dataset.tx, b.dataset.sock, b.dataset.target, b.dataset.sname); return }
  const p = e.target.closest('[data-txpane]');
  if (p && !e.target.closest('[data-pid]')){ e.stopPropagation(); openPane(p.dataset.sock, p.dataset.txpane, p.dataset.label) }
}, true);
$('#tx-q').addEventListener('input', () => renderTmux());
$('#tx-new').onclick = async () => {
  const name = $('#tx-name').value.trim(), cmd = $('#tx-cmd').value.trim();
  if (!name){ toast('укажите имя сессии', true); return }
  try { await post('api/tmux/action', {action: 'new', name, cmd}); toast(`сессия «${name}» создана`); $('#tx-name').value = ''; $('#tx-cmd').value = ''; refreshNow() } catch (e) { toast(e.message, true) }
};
async function openPane(sock, pane, label){
  drawer(`tmux · ${label}`, '');
  const keys = [['Enter', 'Enter'], ['C-c', 'Ctrl+C'], ['C-d', 'Ctrl+D'], ['C-z', 'Ctrl+Z'], ['C-l', 'Ctrl+L'], ['Tab', 'Tab'], ['Escape', 'Esc'], ['Up', '↑'], ['Down', '↓'], ['PageUp', 'PgUp'], ['PageDown', 'PgDn'], ['q', 'q']];
  $('#dr-b').innerHTML = `
    <div class="tools"><select id="tp-n"><option value="200">200 строк истории</option><option value="1000" selected>1000 строк</option><option value="5000">5000 строк</option></select>
      <label class="chk"><input type="checkbox" id="tp-f" checked> обновлять</label><span class="sp"></span>
      <button class="btn sm danger" id="tp-kill">закрыть панель</button></div>
    <pre class="log" id="tp-out" style="max-height:56vh;min-height:30vh;white-space:pre;word-break:normal;overflow:auto"></pre>
    <div class="tools" style="margin-top:10px">
      <input type="text" id="tp-text" placeholder="ввод в панель (как будто печатаете в терминале)" style="flex:1;font-family:var(--mono)" autocomplete="off" spellcheck="false">
      <label class="chk"><input type="checkbox" id="tp-enter" checked> + Enter</label><button class="btn pri" id="tp-send">отправить</button></div>
    <div class="tools">${keys.map(([k, l]) => `<button class="btn xs" data-key="${k}">${l}</button>`).join('')}</div>`;
  const out = $('#tp-out');
  const load = async () => {
    if (!document.body.contains(out)) return;
    const atBottom = out.scrollTop + out.clientHeight >= out.scrollHeight - 30;
    try { const r = await api(`api/tmux/capture?socket=${encodeURIComponent(sock)}&pane=${encodeURIComponent(pane)}&lines=${$('#tp-n').value}`); out.textContent = r.text.replace(/\n+$/, '') }
    catch (e) { out.innerHTML = `<span class="e">${esc(e.message)}</span>`; clearInterval(S.drTimer) }
    if (atBottom || !out.dataset.l){ out.scrollTop = out.scrollHeight; out.dataset.l = 1 }
  };
  const send = async body => { try { await post('api/tmux/send', {socket: sock, pane, ...body}); setTimeout(load, 250) } catch (e) { toast(e.message, true) } };
  $('#tp-send').onclick = () => { const t = $('#tp-text').value; if (!t && !$('#tp-enter').checked) return; send({text: t, enter: $('#tp-enter').checked}); $('#tp-text').value = '' };
  $('#tp-text').onkeydown = e => { if (e.key === 'Enter'){ e.preventDefault(); $('#tp-send').click() } };
  $$('[data-key]', $('#dr-b')).forEach(b => b.onclick = () => send({key: b.dataset.key}));
  $('#tp-kill').onclick = async () => { if (!await ask(`Закрыть панель ${label}?`)) return; try { await post('api/tmux/action', {action: 'kill-pane', socket: sock, target: pane}); closeDrawer(); refreshNow() } catch (e) { toast(e.message, true) } };
  $('#tp-n').onchange = load;
  const follow = () => { clearInterval(S.drTimer); S.drTimer = $('#tp-f').checked ? setInterval(load, 1500) : null };
  $('#tp-f').onchange = follow;
  await load(); follow();
  setTimeout(() => $('#tp-text').focus(), 50);
}

// ---------- ТЕРМИНАЛ ----------
const XTERM = 'https://cdn.jsdelivr.net/npm/xterm@5.3.0', XFIT = 'https://cdn.jsdelivr.net/npm/xterm-addon-fit@0.8.0';
function loadScript(src){ return new Promise((ok, fail) => { const s = document.createElement('script'); s.src = src; s.onload = ok; s.onerror = () => fail(new Error('не загрузился ' + src)); document.head.appendChild(s) }) }
async function termOpen(){
  setTimeout(() => S.term?.fit.fit(), 50);
  if (S.term){ S.term.t.focus(); return }
  $('#tm-tmux').checked = store.get('termTmux', false);
  $('#tm-fs').value = store.get('termFs', '13');
  $('#tm-st').textContent = 'загружаю терминал…';
  try {
    if (!window.Terminal){
      const l = document.createElement('link'); l.rel = 'stylesheet'; l.href = XTERM + '/css/xterm.css'; document.head.appendChild(l);
      await loadScript(XTERM + '/lib/xterm.js'); await loadScript(XFIT + '/lib/xterm-addon-fit.js');
    }
  } catch (e) { $('#tm-st').innerHTML = `<span class="bad">${esc(e.message)} — нужен интернет на этом компьютере (xterm.js с cdn.jsdelivr.net)</span>`; return }
  const t = new Terminal({fontFamily: css('--mono') || 'monospace', fontSize: +$('#tm-fs').value, cursorBlink: true, scrollback: 10000, allowProposedApi: true,
    theme: {background: css('--code'), foreground: css('--text'), cursor: css('--acc'), selectionBackground: 'rgba(90,169,255,.35)'}});
  const fit = new FitAddon.FitAddon(); t.loadAddon(fit);
  t.open($('#term-box')); fit.fit();
  S.term = {t, fit, ws: null};
  t.onData(d => { const ws = S.term.ws; if (ws && ws.readyState === 1) ws.send(new TextEncoder().encode(d)) });
  t.onResize(({cols, rows}) => { const ws = S.term.ws; if (ws && ws.readyState === 1) ws.send(JSON.stringify({t: 'r', c: cols, r: rows})) });
  new ResizeObserver(() => { if (S.tab === 'term') fit.fit() }).observe($('#term-box'));
  termConnect();
}
function termConnect(){
  const T = S.term; if (!T) return;
  if (T.ws){ T.ws.onclose = null; T.ws.close() }
  const u = new URL(`api/term?c=${T.t.cols}&r=${T.t.rows}${$('#tm-tmux').checked ? '&tmux=1' : ''}`, location.href);
  u.protocol = u.protocol === 'https:' ? 'wss:' : 'ws:';
  const ws = new WebSocket(u); ws.binaryType = 'arraybuffer'; T.ws = ws;
  $('#tm-st').textContent = 'подключаюсь…';
  ws.onopen = () => { $('#tm-st').innerHTML = `<span class="ok">подключено</span>${$('#tm-tmux').checked ? ' · tmux servstat-web' : ''}`; T.t.focus() };
  ws.onmessage = e => T.t.write(typeof e.data === 'string' ? e.data : new Uint8Array(e.data));
  ws.onclose = () => { if (T.ws === ws) $('#tm-st').innerHTML = '<span class="mute">соединение закрыто — «Переподключить»</span>' };
}
$('#tm-re').onclick = () => { if (S.term){ S.term.t.reset(); termConnect() } else termOpen() };
$('#tm-tmux').onchange = async e => { store.set('termTmux', e.target.checked); if (S.term && await ask('Переподключиться с новым режимом? Текущий сеанс оболочки закроется' + (e.target.checked ? '' : ' (tmux-сессия останется)') + '.')){ S.term.t.reset(); termConnect() } };
$('#tm-fs').onchange = e => { store.set('termFs', e.target.value); if (S.term){ S.term.t.options.fontSize = +e.target.value; S.term.fit.fit() } };

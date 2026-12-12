'use strict';
// открыта внутри хаба (страница сервера) — имя и адрес уже показаны хабом
try { if (window.top !== window) document.documentElement.classList.add('embed') } catch { document.documentElement.classList.add('embed') }
// ---------- тема (общая для хаба и панели сервера: один origin, один localStorage) ----------
function themeGet(k, d){ try { const v = localStorage.getItem('hub.' + k); return v == null ? d : JSON.parse(v) } catch { return d } }
function applyTheme(){
  const t = themeGet('theme', 'dark'), light = t === 'light' || (t === 'auto' && matchMedia('(prefers-color-scheme: light)').matches);
  document.documentElement.dataset.theme = light ? 'light' : 'dark';
  const acc = themeGet('accent', '');
  if (acc) document.documentElement.style.setProperty('--acc', acc); else document.documentElement.style.removeProperty('--acc');
}
applyTheme();
matchMedia('(prefers-color-scheme: light)').addEventListener('change', applyTheme);
window.addEventListener('storage', e => { if (e.key === 'hub.theme' || e.key === 'hub.accent'){ applyTheme(); if (typeof render === 'function') try { render() } catch {} } });
const $ = (s, el = document) => el.querySelector(s);
const $$ = (s, el = document) => [...el.querySelectorAll(s)];
const esc = s => String(s ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const store = {get(k, d){try{const v = localStorage.getItem('sa.'+location.pathname+k); return v == null ? d : JSON.parse(v)}catch{return d}}, set(k, v){try{localStorage.setItem('sa.'+location.pathname+k, JSON.stringify(v))}catch{}}};

async function api(path, opts){
  const r = await fetch(path, opts);
  let j; try { j = await r.json() } catch { j = {error: r.statusText} }
  if (!r.ok) throw new Error(j && j.error || r.statusText);
  return j;
}
const post = (path, body) => api(path, {method:'POST', headers:{'Content-Type':'application/json','X-Agent':'1'}, body: JSON.stringify(body)});

// ---------- свои диалоги вместо confirm/prompt ----------
// Системные окна браузер может молча блокировать («запретить этой странице создавать диалоги»),
// а встроенные WebView их вовсе не показывают — тогда кнопки «не работают». Поэтому рисуем сами.
function uiDialog(msg, input, def){
  return new Promise(done => {
    const bg = document.createElement('div');
    bg.className = 'askbg';
    const danger = /удал|убить|остановить|kill|stop|disable|reboot|перезагруз|закрыть|УДАЛИТЬ|ВНИМАНИЕ/i.test(msg);
    bg.innerHTML = `<div class="askdlg" role="dialog" aria-modal="true"><div class="askmsg"></div>${input ? '<input type="text" class="askin" spellcheck="false" autocomplete="off">' : ''}
      <div class="askfoot"><button class="btn askno">Отмена</button><button class="btn ${danger && !input ? 'danger' : 'pri'} askok">${input ? 'OK' : 'Да'}</button></div></div>`;
    bg.querySelector('.askmsg').textContent = msg;
    const inp = bg.querySelector('.askin');
    if (inp) inp.value = def ?? '';
    const finish = v => { document.removeEventListener('keydown', key, true); bg.remove(); done(v) };
    const ok = () => finish(input ? inp.value : true), no = () => finish(input ? null : false);
    const key = e => { if (e.key === 'Escape'){ e.preventDefault(); e.stopPropagation(); no() } else if (e.key === 'Enter' && (input || document.activeElement?.closest('.askdlg'))){ e.preventDefault(); e.stopPropagation(); ok() } };
    bg.querySelector('.askok').onclick = ok;
    bg.querySelector('.askno').onclick = no;
    bg.addEventListener('mousedown', e => { if (e.target === bg) no() });
    document.addEventListener('keydown', key, true);
    document.body.appendChild(bg);
    setTimeout(() => (inp || bg.querySelector('.askok')).focus(), 20);
  });
}
const ask = msg => uiDialog(msg, false);
const askText = (msg, def) => uiDialog(msg, true, def);

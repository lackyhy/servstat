'use strict';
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
const IPV4 = /\b\d{1,3}(?:\.\d{1,3}){3}\b/g;
const priv = t => `<span class="priv">${esc(t)}</span>`;
const EYE = `<svg class="off" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4"><path d="M1.5 8s2.4-4.5 6.5-4.5S14.5 8 14.5 8 12.1 12.5 8 12.5 1.5 8 1.5 8z"/><circle cx="8" cy="8" r="2"/><path d="M2.5 13.5l11-11"/></svg><svg class="on" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4"><path d="M1.5 8s2.4-4.5 6.5-4.5S14.5 8 14.5 8 12.1 12.5 8 12.5 1.5 8 1.5 8z"/><circle cx="8" cy="8" r="2"/></svg>`;
const eyeBtn = () => `<button class="eye" data-eye title="показать / скрыть IP-адреса (запоминается)">${EYE}</button>`;
function togglePriv(){ const on = !document.body.classList.contains('showpriv'); document.body.classList.toggle('showpriv', on); store.set('showPriv', on) }
document.addEventListener('click', e => { if (e.target.closest('[data-eye]')){ e.preventDefault(); e.stopPropagation(); togglePriv() } }, true);
const privIPs = t => esc(t).replace(IPV4, m => `<span class="priv">${m}</span>`); // IP внутри текста ошибок
// IP сервера: публичные целиком, внутренние (VPN, LAN) — по умолчанию свёрнуты в «+N внутр.»; клик — скопировать
// домены сервера: зелёные — указывают сюда, жёлтые — на другой адрес, красные — не резолвятся
function domChips(s, max = 99){
  const ds = s.sum?.domains || []; if (!ds.length) return '';
  const chip = d => `<span class="ip dom ${d.err ? 'err' : d.here || d.cdn ? '' : 'no'}" data-ip="${esc(d.name)}" title="${d.err ? esc(d.err) : d.here ? 'указывает на этот сервер' : d.cdn ? 'за CDN' : 'указывает на другой адрес'} — клик, чтобы скопировать"><span class="priv">${esc(d.name)}</span></span>`;
  return ds.slice(0, max).map(chip).join('') + (ds.length > max ? `<span class="ip more" title="${esc(ds.slice(max).map(d => d.name).join(' '))}">+${ds.length - max}</span>` : '');
}
function ipChips(s, opts = {}){
  const ips = s.sum?.ips || [];
  if (!ips.length) return '';
  const pub = ips.filter(i => i.public), inn = ips.filter(i => !i.public);
  const chip = i => `<span class="ip${i.public ? '' : ' in'}" data-ip="${esc(i.ip)}" title="${esc(i.iface)}${i.public ? '' : ' · внутренний'} — клик, чтобы скопировать"><span class="priv">${esc(i.ip)}</span>${opts.ifn ? `<span class="if">${esc(i.iface)}</span>` : ''}</span>`;
  const max = opts.max || 99;
  let html = pub.slice(0, max).map(chip).join('');
  if (pub.length > max) html += `<span class="ip more" title="${esc(pub.slice(max).map(i => i.ip).join(' '))}">+${pub.length - max}</span>`;
  if (opts.all || !pub.length) html += inn.map(chip).join('');
  else if (inn.length) html += `<span class="ip more" title="внутренние: ${esc(inn.map(i => i.ip + ' (' + i.iface + ')').join(', '))}">+${inn.length} внутр.</span>`;
  return html;
}
document.addEventListener('click', e => {
  const c = e.target.closest('[data-ip]'); if (!c) return;
  e.stopPropagation(); e.preventDefault();
  navigator.clipboard.writeText(c.dataset.ip).then(() => toast(`скопировано: ${c.dataset.ip}`), () => toast('не удалось скопировать', true));
}, true);
const store = {get(k, d){try{const v = localStorage.getItem('hub.'+k); return v == null ? d : JSON.parse(v)}catch{return d}}, set(k, v){try{localStorage.setItem('hub.'+k, JSON.stringify(v))}catch{}}};
async function api(path, opts = {}){
  const r = await fetch(path, opts);
  let j; try { j = await r.json() } catch { j = {error: r.statusText} }
  if (!r.ok) throw new Error(j && j.error || r.statusText);
  return j;
}
const send = (method, path, body) => api(path, {method, headers: {'Content-Type': 'application/json', 'X-Agent': '1'}, body: body ? JSON.stringify(body) : undefined});

function fBit(Bps){ let n = (+Bps || 0) * 8; const u = ['бит/с','Кбит/с','Мбит/с','Гбит/с']; let i = 0; while (n >= 1000 && i < u.length-1){ n /= 1000; i++ } return (i ? n.toFixed(n < 10 ? 1 : 0) : Math.round(n)) + ' ' + u[i] }
function fB(n){ n = +n || 0; const u = ['Б','КБ','МБ','ГБ','ТБ']; let i = 0; while (n >= 1024 && i < u.length-1){ n /= 1024; i++ } return (i ? n.toFixed(n < 10 ? 1 : 0) : n) + ' ' + u[i] }
function fPct(v){ return (v ?? 0).toFixed((v ?? 0) < 10 ? 1 : 0) + '%' }
function fDur(s){ s = Math.max(0, Math.floor(s)); const d = Math.floor(s/86400), h = Math.floor(s%86400/3600), m = Math.floor(s%3600/60); if (d) return `${d}д ${h}ч`; if (h) return `${h}ч ${m}м`; return `${m}м` }
function fAgo(ms){ return ms ? fDur((Date.now() - ms) / 1000) + ' назад' : 'никогда' }
const meter = p => `<div class="meter"><i class="${p > 90 ? 'b' : p > 75 ? 'w' : ''}" style="width:${Math.max(0, Math.min(100, p || 0))}%"></i></div>`;
const css = v => getComputedStyle(document.documentElement).getPropertyValue(v).trim();
let toastT;
function toast(msg, bad){ const t = $('#toast'); t.textContent = msg; t.className = bad ? 'bad' : ''; t.style.display = 'block'; clearTimeout(toastT); toastT = setTimeout(() => t.style.display = 'none', bad ? 6000 : 2500) }

const STATE = {online: 'на связи', connecting: 'подключаюсь…', noagent: 'агент не отвечает', error: 'нет SSH', disabled: 'отключён', busy: 'занят'};
const S = {alertsFolded: store.get('alertsFolded', false), fleet: null, view: store.get('view', 'cards'), sort: store.get('sort', 'alerts'), tag: store.get('tag', ''), q: '', menuOpen: null, route: {}};

// ---------- свои диалоги вместо confirm/prompt ----------
// Системные окна браузер может молча блокировать («запретить этой странице создавать диалоги»),
// а встроенные WebView их вовсе не показывают — тогда кнопки «не работают». Поэтому рисуем сами.
function uiDialog(msg, input, def){
  return new Promise(done => {
    const bg = document.createElement('div');
    bg.className = 'askbg';
    const danger = /удал|убить|остановить|kill|stop|disable|reboot|перезагруз|закрыть|УДАЛИТЬ|ВНИМАНИЕ/i.test(msg);
    bg.innerHTML = `<div class="askdlg" role="dialog" aria-modal="true"><div class="askmsg"></div>${input ? `<input type="${input === 'password' ? 'password' : 'text'}" class="askin" spellcheck="false" autocomplete="off">` : ''}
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
const askPass = msg => uiDialog(msg, 'password');

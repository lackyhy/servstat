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
const store = {get(k, d){try{const v = localStorage.getItem('sa.'+location.pathname+k); return v == null ? d : JSON.parse(v)}catch{return d}}, set(k, v){try{localStorage.setItem('sa.'+location.pathname+k, JSON.stringify(v))}catch{}}};

async function api(path, opts){
  const r = await fetch(path, opts);
  let j; try { j = await r.json() } catch { j = {error: r.statusText} }
  if (!r.ok) throw new Error(j && j.error || r.statusText);
  return j;
}
const post = (path, body) => api(path, {method:'POST', headers:{'Content-Type':'application/json','X-Agent':'1'}, body: JSON.stringify(body)});

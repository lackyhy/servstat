// ---------- форматирование ----------
function fB(n){ n = +n || 0; const u = ['Б','КБ','МБ','ГБ','ТБ']; let i = 0; while (n >= 1024 && i < u.length-1){ n /= 1024; i++ } return (i ? n.toFixed(n < 10 ? 1 : 0) : n) + ' ' + u[i] }
function fBit(Bps){ let n = (+Bps || 0) * 8; const u = ['бит/с','Кбит/с','Мбит/с','Гбит/с']; let i = 0; while (n >= 1000 && i < u.length-1){ n /= 1000; i++ } return (i ? n.toFixed(n < 10 ? 1 : 0) : Math.round(n)) + ' ' + u[i] }
function fBs(Bps){ return fB(Bps) + '/с' }
function fN(n){ n = +n || 0; if (n >= 1e9) return (n/1e9).toFixed(1)+'G'; if (n >= 1e6) return (n/1e6).toFixed(1)+'M'; if (n >= 1e4) return (n/1e3).toFixed(0)+'k'; return String(Math.round(n)) }
function fPct(v){ return (v ?? 0).toFixed(v < 10 ? 1 : 0) + '%' }
function fDur(s){ s = Math.max(0, Math.floor(s)); const d = Math.floor(s/86400), h = Math.floor(s%86400/3600), m = Math.floor(s%3600/60); if (d) return `${d}д ${h}ч`; if (h) return `${h}ч ${m}м`; if (m) return `${m}м ${s%60}с`; return `${s}с` }
function fAgo(ms){ return fDur((Date.now() - ms)/1000) + ' назад' }
const pad2 = n => String(n).padStart(2, '0');
function fT(ms){ const d = new Date(ms); return `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}` }
function fTD(ms){ const d = new Date(ms); return `${pad2(d.getDate())}.${pad2(d.getMonth() + 1)} ${pad2(d.getHours())}:${pad2(d.getMinutes())}` }
function fDT(ms){ const d = new Date(ms); return `${pad2(d.getDate())}.${pad2(d.getMonth()+1)} ${pad2(d.getHours())}:${pad2(d.getMinutes())}` }
function hp(ip, port){ if (!ip) return ''; const h = ip.includes(':') ? `[${ip}]` : ip; return port ? `${h}:${port}` : h }
function meter(p){ p = Math.max(0, Math.min(100, p || 0)); return `<div class="meter"><i class="${p > 90 ? 'b' : p > 75 ? 'w' : ''}" style="width:${p}%"></i></div>` }
const fx = (term, html) => `<span class="f" data-f="${esc(term)}">${html ?? esc(term)}</span>`;
const priv = t => `<span class="priv">${esc(t)}</span>`;
// показ адресов: общий ключ с хабом (панель открыта внутри хаба на том же origin), по умолчанию — размыто
const privOn = () => { try { return localStorage.getItem('hub.showPriv') === 'true' } catch { return false } };
document.body.classList.toggle('showpriv', privOn());
window.addEventListener('storage', e => { if (e.key === 'hub.showPriv') document.body.classList.toggle('showpriv', privOn()) });
const fhost = (ip, port, proto) => ip ? `${fx('host '+ip, esc(ip.includes(':') ? `[${ip}]` : ip))}${port ? ':' + fx(((proto||'').startsWith('udp') ? 'udp' : 'tcp') + ' port ' + port, port) : ''}` : '';
function css(v){ return getComputedStyle(document.documentElement).getPropertyValue(v).trim() }

// запоминаем, какие <details> пользователь открыл/закрыл — перерисовка их не сбрасывает
const detOpen = store.get('det', {});
const det = (key, def) => (detOpen[key] ?? def) ? 'open' : '';
document.addEventListener('toggle', e => {
  const k = e.target.dataset && e.target.dataset.key;
  if (k && detOpen[k] !== e.target.open){ detOpen[k] = e.target.open; store.set('det', detOpen) }
}, true);

let toastT;
function toast(msg, bad){ const t = $('#toast'); t.textContent = msg; t.className = bad ? 'bad' : ''; t.style.display = 'block'; clearTimeout(toastT); toastT = setTimeout(() => t.style.display = 'none', bad ? 6000 : 2500) }

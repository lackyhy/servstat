// ---------- страница событий (#/events, #/events/<сервер>) ----------
const EV_KINDS = {all: 'все', link: 'связь', reboot: 'перезагрузки', service: 'сервисы', agent: 'агент', change: 'изменения', ssh: 'безопасность', mesh: 'VPN', cmd: 'команды', notify: 'уведомления'};
const EV_GROUP = {disk: 'service', cert: 'service', tunnel: 'link', backup: 'change', f2b: 'ssh', audit: 'ssh'};
const EV_ICON = {link: '⇄', reboot: '↺', service: '◉', agent: '⇡', cmd: '›_', change: 'Δ', backup: '▤', notify: '✉', ssh: '⌘', f2b: '⌘', disk: '▤', tunnel: '↝', audit: '⚑', mesh: '⇆', cert: '◈'};
const EV_LVL = {all: 'любые', problems: 'проблемы', err: 'ошибки', warn: 'предупреждения', ok: 'восстановления', info: 'обычные'};
const EV_PER = {'24h': ['24 ч', 864e5], '7d': ['7 дней', 7 * 864e5], '30d': ['30 дней', 30 * 864e5], all: ['всё', 0]};
const evState = {id: null, kind: store.get('ev.kind', 'all'), lvl: store.get('ev.lvl', 'all'), per: store.get('ev.per', '7d'), fold: store.get('ev.fold', true), range: null, list: [], t: null, loaded: false};
const evPl = (n, a, b, c) => { const m = n % 100, k = n % 10; return n + ' ' + (m > 10 && m < 20 ? c : k === 1 ? a : k >= 2 && k <= 4 ? b : c) };
const evGroup = e => EV_GROUP[e.kind] || e.kind;
const evSrvName = id => id ? (srvById(id)?.name || 'удалённый сервер') : 'хаб';

// открыть ленту: вся или одного сервера
function openEvents(id){
  closeModals?.(); closeSheet?.();
  location.hash = '#/events' + (id ? '/' + id : '');
}

function evOpen(id){
  const changed = evState.id !== (id || null);
  evState.id = id || null;
  if (changed){ evState.range = null; evState.loaded = false; $('#ev-list').innerHTML = '<div class="empty">загрузка…</div>' }
  const s = id ? srvById(id) : null;
  $('#ev-title').textContent = s ? `События: ${s.name}` : 'События';
  $('#ev-check').style.display = s && has(s, 'snapshot') ? '' : 'none';
  evLoad();
}

async function evLoad(){
  clearTimeout(evState.t);
  if (S.route.page !== 'events') return;
  try {
    const r = await api('/api/events?limit=30000');
    evState.list = r.events || []; evState.loaded = true; evDraw();
  } catch (e) { $('#ev-list').innerHTML = `<div class="bad">${esc(e.message)}</div>` }
  evState.t = setTimeout(evLoad, 20000);
}

function evLvlOk(e, l){
  return l === 'all' || (l === 'problems' ? e.level === 'err' || e.level === 'warn' : e.level === l);
}

function evFilter(skip = ''){
  const st = evState, now = Date.now(), per = EV_PER[st.per]?.[1] || 0;
  const q = $('#ev-q').value.trim().toLowerCase();
  return st.list.filter(e =>
    (!per || e.t >= now - per) &&
    (!st.id || e.id === st.id) &&
    (skip === 'kind' || st.kind === 'all' || evGroup(e) === st.kind) &&
    (skip === 'lvl' || evLvlOk(e, st.lvl)) &&
    (!q || e.text.toLowerCase().includes(q) || evSrvName(e.id).toLowerCase().includes(q)));
}

function evDraw(){
  if (!evState.loaded) return;
  const st = evState;
  // фильтры с числами: сколько будет, если выбрать
  const byKind = {}; for (const e of evFilter('kind')) byKind[evGroup(e)] = (byKind[evGroup(e)] || 0) + 1;
  const kAll = Object.values(byKind).reduce((a, b) => a + b, 0);
  $('#ev-kind').innerHTML = Object.entries(EV_KINDS).filter(([k]) => k === 'all' || k === st.kind || byKind[k])
    .map(([k, v]) => `<button data-evk="${k}" class="chip ${k === st.kind ? 'on' : ''}">${k === 'all' ? '' : `<i>${EV_ICON[k] || '•'}</i>`}${v}<b>${k === 'all' ? kAll : byKind[k] || 0}</b></button>`).join('');
  const lv = evFilter('lvl');
  const lvN = l => lv.filter(e => evLvlOk(e, l)).length;
  $('#ev-lvl').innerHTML = Object.entries(EV_LVL).map(([k, v]) => `<button data-evl="${k}" class="chip lv-${k} ${k === st.lvl ? 'on' : ''}">${v}<b>${lvN(k)}</b></button>`).join('')
    + `<label class="chip tog" title="одинаковые события за день — одной строкой с числом"><input type="checkbox" id="ev-fold" ${st.fold ? 'checked' : ''}>сворачивать повторы</label>`;
  $('#ev-per').innerHTML = Object.entries(EV_PER).map(([k, [v]]) => `<button data-evp="${k}" class="${k === st.per ? 'on' : ''}">${v}</button>`).join('');
  const srvs = [...(S.fleet?.servers || [])].sort((a, b) => a.name.localeCompare(b.name));
  $('#ev-srv').innerHTML = `<option value="">все серверы</option>` + srvs.map(s => `<option value="${s.id}" ${s.id === st.id ? 'selected' : ''}>${esc(s.name)}</option>`).join('');

  const l = evFilter();
  evHist(l);
  // где больше всего проблем
  const top = {}; for (const e of l) if (e.level === 'err' || e.level === 'warn') top[e.id || ''] = (top[e.id || ''] || 0) + 1;
  const tops = Object.entries(top).sort((a, b) => b[1] - a[1]).slice(0, 6);
  $('#ev-top').innerHTML = !st.id && tops.length > 1 ? `<span class="mute">больше всего проблем:</span>` + tops.map(([id, n]) => `<button class="chip" data-evsrv="${id}">${esc(evSrvName(id))}<b>${n}</b></button>`).join('') : '';

  const shown = st.range ? l.filter(e => e.t >= st.range[0] && e.t < st.range[1]) : l;
  const bad = shown.filter(e => e.level === 'err').length, warn = shown.filter(e => e.level === 'warn').length;
  $('#ev-sum').innerHTML = `${evPl(shown.length, 'событие', 'события', 'событий')}${bad ? ` · <span class="bad">${evPl(bad, 'ошибка', 'ошибки', 'ошибок')}</span>` : ''}${warn ? ` · <span class="warn">${evPl(warn, 'предупреждение', 'предупреждения', 'предупреждений')}</span>` : ''}`
    + (st.range ? ` · <button class="chip on" id="ev-unrange">${evRangeLabel(st.range)} ✕</button>` : '');
  evList(shown);
}

function evRangeLabel([a, b]){
  const d1 = new Date(a), d2 = new Date(b - 1), day = d => d.toLocaleDateString('ru-RU', {day: 'numeric', month: 'short'});
  const tm = d => d.toLocaleTimeString('ru-RU', {hour: '2-digit', minute: '2-digit'});
  return d1.toDateString() === d2.toDateString() && b - a < 864e5 ? `${day(d1)} ${tm(d1)}–${tm(new Date(b))}` : d1.toDateString() === d2.toDateString() ? day(d1) : `${day(d1)} – ${day(d2)}`;
}

// гистограмма: столбик — час (24 ч), 6 часов (7 дней) или сутки; клик — показать только этот отрезок
function evHist(l){
  const st = evState, now = Date.now();
  let per = EV_PER[st.per][1];
  if (!per) per = l.length ? Math.max(864e5, now - Math.min(...l.map(e => e.t))) : 7 * 864e5;
  let step = per <= 864e5 ? 36e5 : per <= 7 * 864e5 ? 6 * 36e5 : 864e5;
  while (per / step > 90) step *= 2;
  // границы по местному времени: часы и сутки начинаются ровно
  const end = (() => { const d = new Date(now); if (step >= 864e5){ d.setHours(24, 0, 0, 0) } else { d.setMinutes(0, 0, 0); d.setHours(Math.ceil((d.getHours() + 1) / (step / 36e5)) * (step / 36e5)) } return +d })();
  const n = Math.ceil(per / step), start = end - n * step;
  const b = Array.from({length: n}, () => ({err: 0, warn: 0, other: 0}));
  for (const e of l){ const i = Math.floor((e.t - start) / step); if (i >= 0 && i < n) b[i][e.level === 'err' ? 'err' : e.level === 'warn' ? 'warn' : 'other']++ }
  const max = Math.max(1, ...b.map(x => x.err + x.warn + x.other));
  const lab = t => { const d = new Date(t); return step >= 864e5 ? d.toLocaleDateString('ru-RU', {day: 'numeric', month: 'short'}) : step >= 6 * 36e5 && per > 864e5 ? d.toLocaleDateString('ru-RU', {weekday: 'short', day: 'numeric'}) : d.toLocaleTimeString('ru-RU', {hour: '2-digit', minute: '2-digit'}) };
  $('#ev-hist').innerHTML = `<div class="evh-bars">${b.map((x, i) => {
    const a = start + i * step, tot = x.err + x.warn + x.other, on = st.range && st.range[0] === a;
    const h = v => (v / max * 100).toFixed(1) + '%';
    return `<button class="evh-b ${on ? 'on' : ''} ${tot ? '' : 'z'}" data-evr="${a}|${a + step}" title="${evRangeLabel([a, a + step])}: ${tot}${x.err ? `, ошибок ${x.err}` : ''}${x.warn ? `, предупреждений ${x.warn}` : ''}"><span class="o" style="height:${h(x.other)}"></span><span class="w" style="height:${h(x.warn)}"></span><span class="e" style="height:${h(x.err)}"></span></button>`;
  }).join('')}</div><div class="evh-ax"><span>${lab(start)}</span><span>${lab(start + Math.floor(n / 2) * step)}</span><span>сейчас</span></div>`;
}

function evList(l){
  const st = evState;
  if (!l.length){
    $('#ev-list').innerHTML = `<div class="empty">${st.list.length ? 'ничего не подходит под фильтры' : 'событий пока нет — хаб записывает их с момента обновления'}</div>`;
    return;
  }
  // сворачивание: одинаковые (сервер + тип + текст) за день — одной строкой
  const days = [];
  const now = new Date(), today = now.toDateString(), yest = new Date(Date.now() - 864e5).toDateString();
  let cur = null;
  for (const e of l.slice(0, 3000)){
    const d = new Date(e.t), ds = d.toDateString();
    if (!cur || cur.ds !== ds){ cur = {ds, d, rows: [], keys: {}}; days.push(cur) }
    const k = st.fold ? (e.id || '') + '|' + e.kind + '|' + e.text : null;
    if (k && cur.keys[k]){ const r = cur.keys[k]; r.n++; r.first = e.t; continue }
    const r = {e, n: 1, first: e.t};
    cur.rows.push(r); if (k) cur.keys[k] = r;
  }
  const tm = t => new Date(t).toLocaleTimeString('ru-RU', {hour: '2-digit', minute: '2-digit'});
  let out = '';
  for (const dd of days){
    const label = dd.ds === today ? 'Сегодня' : dd.ds === yest ? 'Вчера' : dd.d.toLocaleDateString('ru-RU', {weekday: 'short', day: 'numeric', month: 'long', year: dd.d.getFullYear() === now.getFullYear() ? undefined : 'numeric'});
    out += `<div class="evday"><span>${label}</span><span class="mute">${dd.rows.reduce((a, r) => a + r.n, 0)}</span></div>`;
    for (const {e, n, first} of dd.rows){
      const who = st.id ? '' : `<button class="evs" data-evsrv="${e.id || ''}" title="только этот сервер">${esc(evSrvName(e.id))}</button>`;
      const go = !st.id && e.id && srvById(e.id) ? `<a class="evgo" href="#/s/${e.id}" title="открыть сервер">↗</a>` : '';
      out += `<div class="evrow ${esc(e.level)}"><span class="evt" title="${new Date(e.t).toLocaleString('ru-RU')}">${tm(e.t)}${n > 1 ? `<small>с ${tm(first)}</small>` : ''}</span><span class="evi" title="${esc(EV_KINDS[evGroup(e)] || e.kind)}">${EV_ICON[e.kind] || '•'}</span>${who}<span class="evx">${esc(e.text)}${n > 1 ? ` <span class="evn" title="повторялось за день">×${n}</span>` : ''}</span>${go}</div>`;
    }
  }
  if (l.length > 3000) out += `<div class="empty">показаны последние 3000 — уточните фильтры</div>`;
  $('#ev-list').innerHTML = out;
}

function evCSV(){
  const st = evState, l = evFilter().filter(e => !st.range || (e.t >= st.range[0] && e.t < st.range[1]));
  const LV = {err: 'ошибка', warn: 'предупреждение', ok: 'восстановление', info: 'обычное'};
  const rows = [['время', 'сервер', 'тип', 'важность', 'событие'], ...l.map(e => [new Date(e.t).toLocaleString('ru-RU'), evSrvName(e.id), EV_KINDS[evGroup(e)] || e.kind, LV[e.level] || e.level, e.text])];
  const d = new Date(), z = x => String(x).padStart(2, '0');
  shareFile(`servstat-events-${d.getFullYear()}-${z(d.getMonth() + 1)}-${z(d.getDate())}.csv`, csvBlob(rows));
}

$('#events').addEventListener('click', e => {
  const t = e.target;
  const k = t.closest('[data-evk]'); if (k){ evState.kind = k.dataset.evk; store.set('ev.kind', evState.kind); return evDraw() }
  const lv = t.closest('[data-evl]'); if (lv){ evState.lvl = lv.dataset.evl; store.set('ev.lvl', evState.lvl); return evDraw() }
  const p = t.closest('[data-evp]'); if (p){ evState.per = p.dataset.evp; evState.range = null; store.set('ev.per', evState.per); return evDraw() }
  const r = t.closest('[data-evr]'); if (r){ const [a, b] = r.dataset.evr.split('|').map(Number); evState.range = evState.range && evState.range[0] === a ? null : [a, b]; return evDraw() }
  if (t.closest('#ev-unrange')){ evState.range = null; return evDraw() }
  const s = t.closest('[data-evsrv]'); if (s){ const id = s.dataset.evsrv; if (id && srvById(id)) openEvents(id); return }
});
$('#events').addEventListener('change', e => {
  if (e.target.id === 'ev-fold'){ evState.fold = e.target.checked; store.set('ev.fold', evState.fold); evDraw() }
  if (e.target.id === 'ev-srv') openEvents(e.target.value || null);
});
$('#ev-q').oninput = () => evDraw();
$('#ev-csv').onclick = () => evCSV();
$('#ev-check').onclick = async () => {
  const b = $('#ev-check'); b.disabled = true; b.textContent = 'снимаю…';
  try {
    const r = await send('POST', `/api/servers/${evState.id}/changes`, {});
    toast(r.count ? `изменений: ${r.count}` : 'изменений нет (или это первый снимок)');
    evLoad();
  } catch (e) { toast(e.message, true) }
  b.disabled = false; b.textContent = 'Δ проверить изменения';
};
$('#eventsBtn').onclick = () => openEvents(null);

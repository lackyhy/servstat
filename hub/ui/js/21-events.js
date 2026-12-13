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
    const [r, inc] = await Promise.all([api('/api/events?limit=30000'), api('/api/incidents').catch(() => null)]);
    evState.list = r.events || []; evState.loaded = true; evState.inc = inc; evDraw(); incDraw();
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

// ---------- инциденты: склеенные тревоги и блокировки ----------
const INC_RULE = {offline: 'нет связи', cpu: 'CPU', mem: 'память', disk: 'диск', service: 'сервис', cert: 'сертификат', traffic: 'трафик', loss: 'потери', mesh: 'блокировка', meshdown: 'порт закрыт', forecast: 'прогноз', rkn: 'реестр РКН', suspect: 'подозрительный процесс', sshnew: 'вход SSH', changes: 'изменения', f2b: 'fail2ban'};
function incDur(ms){
  const m = Math.round(ms / 6e4);
  if (m < 1) return 'меньше минуты';
  if (m < 60) return m + ' мин';
  if (m < 2880) return Math.floor(m / 60) + ' ч' + (m % 60 ? ' ' + m % 60 + ' мин' : '');
  return Math.floor(m / 1440) + ' дн. ' + Math.floor(m % 1440 / 60) + ' ч';
}
function incRow(x, open){
  const now = Date.now(), t = new Date(x.start);
  const when = t.toLocaleString('ru-RU', {day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit'});
  const dur = x.state === 'resolved' ? 'длилось ' + incDur(x.end - x.start) : (x.state === 'calming' ? 'пропало, жду · ' : '') + 'длится ' + incDur(now - x.start);
  const tags = [x.unstable && '<span class="inc-t warn">нестабильно</span>', x.ack && '<span class="inc-t">принято</span>',
    x.muted > now && `<span class="inc-t">тихо до ${new Date(x.muted).toLocaleTimeString('ru-RU', {hour: '2-digit', minute: '2-digit'})}</span>`].filter(Boolean).join('');
  const canIgn = (x.rule === 'service' && x.meta?.svc) || (x.rule === 'cert' && x.meta?.cert);
  const btns = open ? `${canIgn ? `<button class="btn xs ghost" data-inc="${x.id}" data-act="ignore" title="больше не считать это проблемой — вернуть можно в настройках уведомлений">Не следить</button>` : ''}${x.ack ? '' : `<button class="btn xs" data-inc="${x.id}" data-act="ack">Принял</button>`}${x.muted > now ? `<button class="btn xs" data-inc="${x.id}" data-act="unmute">Снять тишину</button>` : `<button class="btn xs" data-inc="${x.id}" data-act="mute" data-min="60">Тихо 1 ч</button>`}` : '';
  const last = x.notes?.length ? ' · ' + esc(x.notes[x.notes.length - 1].replace(/^\S+ \S+ /, '')) : '';
  const who = evState.id ? '' : `<a class="inc-srv" href="#/events/${x.server}">${esc(evSrvName(x.server))}</a> `;
  return `<div class="inc-r lv-${x.level}${open ? '' : ' done'}"><div class="inc-m"><div><span class="inc-k">${INC_RULE[x.rule] || esc(x.rule)}</span> ${who}${privIPs(x.title)} ${tags}</div>
    ${x.cause ? `<div class="inc-cause">общая причина: ${privIPs(x.cause)}</div>` : ''}<div class="mute inc-s">с ${when} · ${dur} · проверок ${x.count}${x.flaps ? ` · возвращалось ${x.flaps} раз` : ''}${last}</div></div><div class="inc-b">${btns}</div></div>`;
}
function incDraw(){
  const box = $('#inc-box'), r = evState.inc;
  if (!r){ box.style.display = 'none'; return }
  const f = x => !evState.id || x.server === evState.id;
  const open = r.open.filter(f), done = r.recent.filter(f);
  if (!open.length && !done.length){ box.style.display = 'none'; return }
  box.style.display = '';
  const showDone = store.get('inc.done', false), all = evState.incAll, lim = all ? open.length : 5;
  const more = open.length > 5 ? `<button class="btn xs ghost inc-more" id="inc-all">${all ? 'свернуть' : 'ещё ' + (open.length - 5)}</button>` : '';
  box.innerHTML = `<div class="inc-h"><b>${open.length ? 'Открытые инциденты: ' + open.length : 'Открытых инцидентов нет'}</b><span class="sp"></span>${done.length ? `<button class="btn xs ghost" id="inc-tg">${showDone ? 'скрыть' : 'показать'} решённые за неделю (${done.length})</button>` : ''}</div>`
    + open.slice(0, lim).map(x => incRow(x, true)).join('') + more + (showDone ? done.map(x => incRow(x, false)).join('') : '');
}
$('#inc-box').addEventListener('click', async e => {
  if (e.target.id === 'inc-all'){ evState.incAll = !evState.incAll; incDraw(); return }
  if (e.target.id === 'inc-tg'){ store.set('inc.done', !store.get('inc.done', false)); incDraw(); return }
  const b = e.target.closest('[data-inc]'); if (!b) return;
  if (b.dataset.act === 'ignore'){
    const x = [...evState.inc.open].find(i => i.id === b.dataset.inc);
    const what = x?.meta?.svc ? `сервис ${x.meta.svc}` : `сертификат ${x?.meta?.cert}`;
    if (!await ask(`Больше не следить: ${what} на ${evSrvName(x?.server)}? Он перестанет попадать в проблемы и уведомления. Вернуть можно в настройках уведомлений.`)) return;
  }
  try {
    await send('POST', `/api/incidents/${b.dataset.inc}/${b.dataset.act}`, {minutes: +b.dataset.min || 0});
    evState.inc = await api('/api/incidents'); incDraw();
  } catch (err) { toast(err.message, true) }
});

// ---------- ТРАФИК ----------
const fltEl = $('#flt');
let flt = store.get('flt', '');
fltEl.value = flt;
function applyFilter(){
  flt = fltEl.value.trim(); store.set('flt', flt);
  S.pk = {since: Math.max(0, (S.traffic?.lastSeq || 0) - 2000), rows: [], paused: S.pk.paused, init: false};
  refreshNow();
}
function addFilter(term, neg){
  if (neg) term = `not ${term}`;
  const cur = fltEl.value.trim();
  fltEl.value = cur ? `${cur.includes(' or ') ? `(${cur})` : cur} and ${term}` : term;
  if (S.tab !== 'traffic') setTab('traffic');
  applyFilter();
}
function sshPort(){ return S.ov?.sshPort || 22 }
function renderChips(){
  const chips = [['входящие', 'in'], ['исходящие', 'out'], ['без loopback', 'not loopback'], ['без SSH', `not port ${sshPort()}`], ['TCP', 'tcp'], ['UDP', 'udp'], ['DNS', 'port 53'], ['HTTP(S)', 'port 80,443'], ['SYN без ответа', 'syn and not ack'], ['RST', 'rst'], ['ICMP', 'icmp or icmp6'], ['большие > 1МБ', 'bytes > 1m']];
  $('#flt-chips').innerHTML = chips.map(([n, f]) => `<button class="chip" data-chip="${esc(f)}" title="${esc(f)}">${n}</button>`).join('') + '<span class="note" style="margin-left:6px">Shift+клик — исключить</span>';
}
$('#flt-chips').addEventListener('click', e => { const c = e.target.closest('[data-chip]'); if (c) addFilter(c.dataset.chip, e.shiftKey) });
fltEl.addEventListener('keydown', e => { if (e.key === 'Enter') applyFilter() });
$('#flt-go').onclick = applyFilter;
$('#flt-clr').onclick = () => { fltEl.value = ''; applyFilter() };
$('#flt-help').onclick = () => $('#help').classList.toggle('on');
async function capCtl(body){ try { await post('api/capture', body); toast(body.clear ? 'данные захвата очищены' : 'захват включён'); S.pk.rows = []; refreshNow() } catch (e) { toast(e.message, true) } }
$('#cap-btn').onclick = async () => {
  const on = !(S.traffic && S.traffic.running);
  try { await post('api/capture', {on}); toast(on ? 'захват включён' : 'захват выключен'); refreshNow() } catch (e) { toast(e.message, true) }
};
$('#cap-if').onchange = async e => { try { await post('api/capture', {iface: e.target.value}); toast('интерфейс: ' + (e.target.value || 'все')); refreshNow() } catch (er) { toast(er.message, true) } };
$('#tr-sort').value = store.get('trSort', 'rate');
$('#tr-sort').onchange = () => { store.set('trSort', $('#tr-sort').value); refreshNow() };
$('#pk-pause').onclick = () => { S.pk.paused = !S.pk.paused; $('#pk-pause').textContent = S.pk.paused ? '▶' : '‖'; $('#pk-pause').classList.toggle('on', S.pk.paused) };
$('#pk-clear').onclick = () => { S.pk.rows = []; renderPkts() };

function renderTraffic(){
  const t = S.traffic; if (!t) return;
  $('#cap-btn').textContent = t.running ? '■ Остановить захват' : '▶ Включить захват';
  const off = $('#tr-off');
  off.style.display = t.running ? 'none' : '';
  if (!t.running){
    const html = `<b>■ Захват выключен${t.stopped ? ' в ' + fT(t.stopped) : ''}.</b> Новые пакеты не ловятся, график стоит. Ниже — ${t.flows ? `потоки, пойманные до остановки (${t.flows}), скорость у них нулевая` : 'данных нет'}. Цифры в шапке (↓ ↑) — счётчики интерфейсов, они от захвата не зависят. <span style="white-space:nowrap"><button class="btn sm pri" onclick="capCtl({on: true})">▶ включить</button> ${t.flows || t.pkts ? '<button class="btn sm" onclick="capCtl({clear: true})">очистить старые данные</button>' : ''}</span>`;
    if (off.dataset.h !== html){ off.innerHTML = html; off.dataset.h = html }
  }
  $('#cap-btn').className = 'btn ' + (t.running ? 'danger' : 'pri');
  const ifs = (S.ov?.sys.ifaces || []).map(i => i.name);
  const sel = $('#cap-if');
  if (sel.options.length !== ifs.length + 1){ sel.innerHTML = '<option value="">все интерфейсы</option>' + ifs.map(n => `<option>${esc(n)}</option>`).join('') }
  sel.value = t.iface || '';
  const h = t.hist || [], last = h[h.length-1] || {};
  const f = S.flows;
  const kpi = (label, v, sub, cls) => `<div class="card kpi"><h3>${label}</h3><div class="v ${cls || ''}">${v}</div><div class="s">${subParts(sub)}</div></div>`;
  $('#tr-kpi').innerHTML =
    kpi('Захват', t.running ? '<span class="ok">идёт</span>' : '<span class="bad">выкл</span>', t.err ? `<span class="bad">${esc(t.err)}</span>` : `${esc(t.mode || '')} · ${t.iface || 'все if'} · ${t.started ? fDur((Date.now() - t.started) / 1000) : ''}`) +
    kpi('Сейчас', `<span class="in">↓${fBit(last.in)}</span>`, `<span class="out">↑ ${fBit(last.out)}</span> · <span class="lo">lo ${fBit(last.lo)}</span>`) +
    kpi('Пакетов/с', fN((last.pin || 0) + (last.pout || 0)), `всего ${fN(t.pkts)} · ${fB(t.bytes)}`) +
    kpi('Потери', fN(t.drops), t.kernPkts ? `${(t.drops / Math.max(1, t.kernPkts) * 100).toFixed(2)}% от ${fN(t.kernPkts)}` : 'ядро не теряло пакеты', t.drops ? 'warn' : '') +
    (f ? kpi('По фильтру', `<span class="in">↓${fBit(f.rateIn)}</span>`, `<span class="out">↑ ${fBit(f.rateOut)}</span> · ${f.matched} из ${f.total} потоков`) : '') +
    (f ? kpi('Объём по фильтру', fB(f.sumIn + f.sumOut), `<span class="in">↓ ${fB(f.sumIn)}</span> · <span class="out">↑ ${fB(f.sumOut)}</span>`) : '');
  // приближение: протяжка мышью по графику, двойной клик — сброс; отрезок держится, пока он есть в живом окне
  let th = h, topt = {onZoom: trZoom, marks: true};
  if (S.trZoom){
    th = h.filter(x => x.t >= S.trZoom[0] && x.t <= S.trZoom[1]);
    if (th.length < 2){ S.trZoom = null; th = h } // отрезок ушёл из живого окна
    else topt = {...topt, t0: S.trZoom[0], t1: S.trZoom[1]};
  }
  $('#tr-zoom').style.display = S.trZoom ? '' : 'none';
  if (S.trZoom) $('#tr-zoom-r').textContent = `${fT(S.trZoom[0])}–${fT(S.trZoom[1])}`;
  chart($('#ch-tr'), th.map(x => x.t), [{n:'вход', c:'--in', v:th.map(x => x.in)}, {n:'выход', c:'--out', v:th.map(x => x.out)}, {n:'loopback', c:'--lo', v:th.map(x => x.lo), fill:false}], fBit, topt);
  const pr = Object.entries(t.proto || {}).sort((a, b) => b[1] - a[1]).slice(0, 10);
  $('#tr-proto').innerHTML = bars(pr.map(([k, v]) => ({k: fx(k.startsWith('eth/') || k.startsWith('ip/') || k === 'other' ? k : k, esc(k)), v})), fB);
  const sub = S.trSub;
  $('#tr-flows').style.display = sub === 'flows' ? '' : 'none';
  $('#tr-top').style.display = sub === 'top' ? '' : 'none';
  $('#tr-pkts').style.display = sub === 'pkts' ? '' : 'none';
  $('#tr-sort').style.display = sub === 'pkts' ? 'none' : '';
  $('#pk-pause').style.display = $('#pk-clear').style.display = sub === 'pkts' ? '' : 'none';
  if (sub === 'flows') renderFlows(); else if (sub === 'top') renderTop(); else renderPkts();
}
const dirIcon = d => d === 'in' ? '<span class="in" title="входящее подключение">⇠ in</span>' : d === 'out' ? '<span class="out" title="исходящее подключение">⇢ out</span>' : '<span class="lo">↺ lo</span>';
function renderFlows(){
  const f = S.flows; if (!f) return;
  $('#tr-n').textContent = `показано ${f.flows.length} · совпало ${f.matched} · всего ${f.total}`;
  $('#tr-ftbl').innerHTML = table('flows', [
    {k:'p', t:'Прото', f: x => fx(x.proto, `<span class="mute">${x.proto}</span>`)},
    {k:'l', t:'Наш адрес', f: x => fhost(x.l, x.lp, x.proto)},
    {k:'d', t:'', f: x => dirIcon(x.dir)},
    {k:'r', t:'Удалённый', f: x => fhost(x.r, x.rp, x.proto) + (x.rname ? ` <span class="dim">${esc(x.rname)}</span>` : ''), cls:'ell'},
    {k:'dm', t:'Домен / протокол', f: x => (x.domain ? fx('sni ' + x.domain, esc(x.domain)) : '') + (x.l7 ? ` <span class="tag acc">${esc(x.l7)}</span>` : ''), cls:'ell'},
    {k:'pr', t:'Процесс', f: x => x.proc ? fx('proc ' + x.proc, esc(x.proc)) : '<span class="dim">—</span>'},
    {k:'if', t:'If', f: x => fx('iface ' + x.if, `<span class="mute">${esc(x.if)}</span>`)},
    {k:'ri', t:'↓ сейчас', n:1, f: x => x.rin ? `<span class="in">${fBit(x.rin)}</span>` : '<span class="dim">·</span>'},
    {k:'ro', t:'↑ сейчас', n:1, f: x => x.rout ? `<span class="out">${fBit(x.rout)}</span>` : '<span class="dim">·</span>'},
    {k:'bi', t:'↓ всего', n:1, f: x => fB(x.bin)},
    {k:'bo', t:'↑ всего', n:1, f: x => fB(x.bout)},
    {k:'pk', t:'Пакеты', n:1, f: x => fN(x.pin + x.pout)},
    {k:'fl', t:'Флаги', f: x => `<span class="dim">${x.flags || ''}</span>`},
    {k:'age', t:'Активен', n:1, f: x => `<span class="mute">${fDur((x.last - x.first) / 1000)}</span>`},
    {k:'last', t:'Посл.', n:1, f: x => `<span class="${Date.now() - x.last < 3000 ? 'ok' : 'dim'}">${fDur((Date.now() - x.last) / 1000)}</span>`},
  ], f.flows, {empty: S.traffic?.running ? 'нет потоков под фильтр' : 'захват выключен', row: x => `class="click" data-flow="${esc(x.key)}"`});
}
function renderTop(){
  const f = S.flows; if (!f) return;
  $('#tr-n').textContent = `по ${f.matched} потокам`;
  const card = (title, items, mk) => `<div class="card"><h3>${title}</h3><div class="bars">${bars(items.map(mk), fB)}</div></div>`;
  $('#tr-top').innerHTML =
    card('Удалённые хосты', f.top.remote || [], i => ({k: fx('host ' + i.key, esc(i.key)) + (i.extra ? ` <span class="dim">${esc(i.extra)}</span>` : ''), v: i.bytes, x: `${i.n} пот.${i.rate ? ' · ' + fBit(i.rate) : ''}`, title: i.extra})) +
    card('Наши сервисы (входящие)', f.top.service || [], i => { const [p, port] = i.key.split('/'); return {k: fx(`${p} port ${port}`, esc(i.key)) + (i.extra ? ` <span class="dim">${esc(i.extra)}</span>` : ''), v: i.bytes, x: `${i.n} пот.`} }) +
    card('Куда ходим (удалённые порты)', f.top.rport || [], i => { const [p, port] = i.key.split('/'); return {k: fx(`${p} remote port ${port}`, esc(i.key)), v: i.bytes, x: `${i.n} пот.`} }) +
    card('Процессы', f.top.proc || [], i => ({k: i.key === '?' ? '<span class="dim">неизвестно</span>' : fx('proc ' + i.key, esc(i.key)), v: i.bytes, x: `${i.n} пот.${i.rate ? ' · ' + fBit(i.rate) : ''}`})) +
    card('Интерфейсы', f.top.iface || [], i => ({k: fx('iface ' + i.key, esc(i.key)), v: i.bytes, x: `${i.n} пот.`}));
}
function renderPkts(){
  const rows = S.pk.rows;
  $('#tr-n').textContent = `${rows.length} пакетов в списке${S.pk.paused ? ' · пауза' : ''}`;
  if (!rows.length){ $('#tr-ptbl').innerHTML = `<div class="empty">${S.traffic?.running ? 'ждём пакеты под фильтр…' : 'захват выключен'}</div>`; return }
  let h = '<table><thead><tr><th>Время</th><th>If</th><th></th><th>Прото</th><th>Источник</th><th></th><th>Назначение</th><th class="n">Длина</th><th>Инфо</th><th>Домен</th><th>Процесс</th></tr></thead><tbody>';
  for (let i = rows.length - 1; i >= 0; i--){
    const p = rows[i], d = p.dir;
    h += `<tr class="click" data-seq="${p.seq}"><td class="mute">${fT(p.ts)}.${String(p.ts % 1000).padStart(3, '0')}</td><td class="mute">${esc(p.if)}</td><td class="${d === 'in' ? 'in' : d === 'out' ? 'out' : 'lo'}">${d === 'in' ? '←' : d === 'out' ? '→' : '↺'}</td><td>${esc(p.proto)}</td><td>${fhost(p.src, p.sp, p.proto)}</td><td class="dim">›</td><td>${fhost(p.dst, p.dp, p.proto)}</td><td class="n">${p.len}</td><td class="mute">${esc(p.info)}</td><td>${p.domain ? fx('sni ' + p.domain, esc(p.domain)) : ''}</td><td>${p.proc ? fx('proc ' + p.proc, esc(p.proc)) : ''}</td></tr>`;
  }
  $('#tr-ptbl').innerHTML = h + '</tbody></table>';
}

function trZoom(a, b){ S.trZoom = a == null ? null : [a, b]; renderTraffic() }
$('#tr-zoom-x').onclick = () => trZoom(null);

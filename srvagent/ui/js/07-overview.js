// ---------- ОБЗОР ----------
function renderOverview(){
  const o = S.ov; if (!o) return;
  const s = o.sys, h = s.history, last = h[h.length-1] || {};
  const memUsed = s.memTotal - s.memAvail;
  const fsMax = s.fs.reduce((m, f) => Math.max(m, f.total ? f.used / f.total * 100 : 0), 0);
  const kpi = (label, v, sub, cls) => `<div class="card kpi"><h3>${label}</h3><div class="v ${cls || ''}">${v}</div><div class="s">${subParts(sub)}</div></div>`;
  $('#ov-kpi').innerHTML =
    kpi('CPU', fPct(s.cpu), `${s.numCpu} ядр. · iowait ${fPct(s.iowait)} · steal ${fPct(s.steal)}`, s.cpu > 85 ? 'bad' : '') +
    kpi('Память', fB(memUsed), `из ${fB(s.memTotal)} · кэш ${fB(s.cached)}${s.swapTotal ? ' · swap ' + fB(s.swapUsed) : ''}`, memUsed / s.memTotal > .9 ? 'bad' : '') +
    kpi('Нагрузка', s.load.map(x => x.toFixed(2)).join(' '), `${s.procs} проц. · ${s.threads} потоков · ${s.running} run`, 'sm' + (s.load[0] > s.numCpu * 1.5 ? ' warn' : '')) +
    kpi('Сеть', `<span class="in">↓${fBit(last.rx)}</span>`, `<span class="out">↑ ${fBit(last.tx)}</span>`) +
    kpi('Диск I/O', fBs((last.dr || 0) + (last.dw || 0)), `чт ${fBs(last.dr)} · зап ${fBs(last.dw)}`) +
    kpi('Диск занят', fPct(fsMax), s.fs.map(f => `${esc(f.mount)} ${fPct(f.used / f.total * 100)}`).join(' · '), fsMax > 90 ? 'bad' : fsMax > 80 ? 'warn' : '');
  // масштаб (протяжка мышью): последние 10 мин — живые точки каждые 2 с, глубже — долгая история
  const Z = S.ovZoom, liveFrom = h.length ? h[0].t : Date.now();
  let long = S.ovRange !== '10m' && S.hist, hh = long ? S.hist.points : h, copt = {group: 'ov', onZoom: ovZoom, marks: true};
  if (Z){
    if (Z.t0 < liveFrom) zoomHist(Z); // отрезок ушёл из живых 10 минут (или был глубже) — нужна долгая история
    const src = Z.t0 >= liveFrom ? h : (S.zhist && S.zhist.key === Z.key ? S.zhist.points : []);
    hh = src.filter(x => x.t >= Z.t0 && x.t <= Z.t1);
    copt = {...copt, t0: Z.t0, t1: Z.t1};
    long = false;
    const step = Z.t0 >= liveFrom ? '2 с' : S.zhist?.step >= 600 ? '10 мин' : 'минуту';
    $('#ov-zoom-r').textContent = `${fTD(Z.t0)}:${pad2(new Date(Z.t0).getSeconds())} – ${fT(Z.t1)} (${fDur((Z.t1 - Z.t0) / 1000)}, точка = ${step})`;
  }
  $('#ov-zoom').classList.toggle('on', !!Z);
  $('#ov-rngh').style.display = Z ? 'none' : '';
  // сколько истории реально есть: агент копит её с момента обновления
  const want = {'1h': 3600e3, '24h': 864e5, '168h': 6048e5, '720h': 2592e6}[S.ovRange] || 0;
  const have = hh.length ? Date.now() - hh[0].t : 0;
  if (!Z) $('#ov-rngh').innerHTML = long ? (hh.length ? `точка = среднее за ${S.hist.step >= 600 ? '10 мин' : 'минуту'}${have < want * .9 ? ` · <span class="warn">есть данные только за ${fDur(have / 1000)}</span> — агент копит историю с момента обновления (${new Date(hh[0].t).toLocaleString('ru-RU', {day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit'})})` : ''}` : '<span class="warn">история ещё копится</span> — агент пишет её с момента обновления') : '';
  const t = hh.map(x => x.t);
  chart($('#ch-cpu'), t, [{n:'CPU', c:'--acc', v:hh.map(x => x.cpu)}, {n:'Память', c:'--lo', v:hh.map(x => x.mem), fill:false}], v => v.toFixed(0) + '%', {max: 100, ...copt});
  chart($('#ch-net'), t, [{n:'приём', c:'--in', v:hh.map(x => x.rx)}, {n:'отдача', c:'--out', v:hh.map(x => x.tx)}], fBit, copt);
  chart($('#ch-disk'), t, [{n:'чтение', c:'--acc', v:hh.map(x => x.dr)}, {n:'запись', c:'--warn', v:hh.map(x => x.dw)}], fBs, copt);
  renderUsage(o.usage || []); renderCerts(); renderIPs(); renderDomains(o.domains);

  $('#ov-if').innerHTML = table('ov-if', [
    {k:'name', t:'Интерфейс', f: i => `${fx('iface ' + i.name, esc(i.name))} ${i.up ? '' : '<span class="tag bad">down</span>'}`, s: i => i.name},
    {k:'addr', t:'Адреса', f: i => `<span class="mute">${(i.addrs || []).filter(a => !a.startsWith('fe80')).map(priv).join(' ')}</span>`, cls: 'ell'},
    {k:'rx', t:'↓ сейчас', n:1, f: i => `<span class="in">${fBit(i.rxRate)}</span>`, s: i => i.rxRate},
    {k:'tx', t:'↑ сейчас', n:1, f: i => `<span class="out">${fBit(i.txRate)}</span>`, s: i => i.txRate},
    {k:'rxb', t:'↓ всего', n:1, f: i => fB(i.rxBytes), s: i => i.rxBytes},
    {k:'txb', t:'↑ всего', n:1, f: i => fB(i.txBytes), s: i => i.txBytes},
    {k:'err', t:'ош/дроп', n:1, f: i => { const e = i.rxErr + i.txErr, d = i.rxDrop + i.txDrop; return `<span class="${e ? 'bad' : 'dim'}">${fN(e)}</span>/<span class="${d ? 'warn' : 'dim'}">${fN(d)}</span>` }},
  ], s.ifaces);
  $('#ov-fs').innerHTML = table('ov-fs', [
    {k:'m', t:'Точка', f: f => esc(f.mount)}, {k:'t', t:'ФС', f: f => `<span class="mute">${esc(f.type)}</span>`},
    {k:'u', t:'Занято', f: f => meter(f.used / f.total * 100), s: f => f.used / f.total, cls: 'grow'},
    {k:'v', t:'', n:1, f: f => `${fB(f.used)} / ${fB(f.total)}`},
    {k:'a', t:'Свободно', n:1, f: f => fB(f.avail)},
    {k:'i', t:'inodes', n:1, f: f => fPct(f.inodesPct)},
  ], s.fs);
  $('#ov-cores').innerHTML = s.cpus && s.cpus.length > 1 ? '<div class="sec" style="margin-top:0">Ядра</div><div class="cores">' + s.cpus.map((c, i) => `<div>cpu${i} ${fPct(c)}${meter(c)}</div>`).join('') + '</div>' : '';
  const pcols = [
    {k:'pid', t:'PID', f: p => p.pid}, {k:'n', t:'Процесс', f: p => esc(p.name), cls:'ell'},
    {k:'c', t:'CPU', n:1, f: p => fPct(p.cpu)}, {k:'m', t:'RSS', n:1, f: p => fB(p.rss)}, {k:'u', t:'Польз.', f: p => `<span class="mute">${esc(p.user)}</span>`},
  ];
  $('#ov-tcpu').innerHTML = table('ov-tcpu', pcols, o.topCpu, {row: p => `class="click" data-pid="${p.pid}"`});
  $('#ov-tmem').innerHTML = table('ov-tmem', pcols, o.topMem, {row: p => `class="click" data-pid="${p.pid}"`});
  const pub = o.public || [];
  $('#ov-pubn').textContent = pub.length + ' шт.';
  $('#ov-pub').innerHTML = pubTable('ov-pub', pub);
}
function pubTable(id, pub){
  return table(id, [
    {k:'p', t:'Порт', f: s => `${s.proto.replace('6','')}/${fx((s.proto.startsWith('udp') ? 'udp' : 'tcp') + ' port ' + s.lport, s.lport)}`, s: s => s.lport},
    {k:'a', t:'Адрес', f: s => `<span class="mute">${esc(s.local)}</span>`},
    {k:'pr', t:'Процесс', f: s => s.pid ? `<span class="f" data-pid="${s.pid}">${esc(s.proc)}</span> <span class="dim">${s.pid}</span>` : '<span class="dim">?</span>'},
    {k:'u', t:'Польз.', f: s => `<span class="mute">${esc(s.user)}</span>`},
  ], pub, {sort: {k:'p', d:'asc'}});
}

// ---------- загрузка ----------
let loadT = 0, svcT = 0, imgT = 0, f2bT = Date.now();
async function load(){
  const tab = S.tab, jobs = [];
  jobs.push(api('api/overview').then(d => { S.ov = d; applyFeatures(d.features) }));
  if (tab === 'procs') jobs.push(api('api/procs').then(d => S.procs = d));
  if (tab === 'ports') jobs.push(api('api/sockets').then(d => { S.socks = d.sockets || []; S.states = d.states || {} }));
  if (tab === 'traffic'){
    jobs.push(api('api/traffic').then(d => S.traffic = d));
    const q = encodeURIComponent(flt);
    if (S.trSub === 'pkts'){
      if (!S.pk.paused) jobs.push(api(`api/packets?f=${q}&since=${S.pk.since}&limit=500`).then(d => {
        S.pk.init = true; S.pk.since = d.last; S.pk.rows.push(...d.packets);
        if (S.pk.rows.length > 1000) S.pk.rows = S.pk.rows.slice(-1000);
      }));
    } else jobs.push(api(`api/flows?f=${q}&sort=${$('#tr-sort').value}&limit=400`).then(d => S.flows = d));
  }
  if (tab === 'services' && Date.now() - svcT > 5000){ svcT = Date.now(); jobs.push(api('api/services').then(d => S.services = d)) }
  if (tab === 'tmux') jobs.push(api('api/tmux').then(d => S.tmux = d));
  if (tab === 'xray') jobs.push(api('api/xray').then(d => S.xray = d));
  if (tab === 'xui' && Date.now() - S.xuiT > 15000){ S.xuiT = Date.now(); jobs.push(api('api/xui').then(d => S.xui = d)) }
  if (tab === 'overview'){
    if (S.ovRange !== '10m' && Date.now() - S.histT > 30000){ S.histT = Date.now(); jobs.push(api('api/history?range=' + S.ovRange).then(d => S.hist = d)) }
    if (Date.now() - S.certT > 60000){ S.certT = Date.now(); jobs.push(api('api/certs').then(d => S.certs = d)) }
    if (!S.ipi || S.ipi.checking ? Date.now() - S.ipT > 5000 : Date.now() - S.ipT > 300000){ S.ipT = Date.now(); jobs.push(api('api/ipinfo').then(d => { d._rx = Date.now(); S.ipi = d })) }
  }
  if (tab === 'containers'){ jobs.push(api('api/docker').then(d => S.docker = d)); if (S.showImages && Date.now() - imgT > 10000){ imgT = Date.now(); jobs.push(api('api/docker/images').then(d => S.images = d)) } }
  if (tab === 'logs' && $('#lg-follow').checked) jobs.push(loadLogs());
  if (tab === 'security' && S.f2b && Date.now() - f2bT > 30000){ f2bT = Date.now(); jobs.push(api('api/fail2ban').then(d => S.f2b = d)) }
  const res = await Promise.allSettled(jobs);
  const err = res.find(r => r.status === 'rejected');
  if (tab === 'traffic'){
    const fe = res.slice(2).find(r => r.status === 'rejected' && /^фильтр/.test(r.reason.message));
    $('#flt-err').textContent = fe ? fe.reason.message : '';
    fltEl.classList.toggle('err', !!fe);
  }
  if (err && !/^фильтр/.test(err.reason.message)) throw err.reason;
}
let timer, busy = false;
async function tick(){
  clearTimeout(timer);
  if (!S.paused && !document.hidden && !busy){
    busy = true;
    try { await load(); render(); $('#live').style.opacity = 1 }
    catch (e) { $('#live').className = 'off'; $('#live').title = 'нет связи: ' + e.message; console.warn(e) }
    busy = false;
  }
  const iv = S.tab === 'traffic' && S.trSub === 'pkts' ? 1000 : S.tab === 'logs' ? 3000 : 2000;
  timer = setTimeout(tick, iv);
}
function refreshNow(){ if (!busy) tick() }
document.addEventListener('visibilitychange', () => { if (!document.hidden) refreshNow() });
window.addEventListener('resize', () => render());
window.addEventListener('hashchange', () => { const h = location.hash.slice(1); if (TABS.includes(h) && h !== S.tab) setTab(h) });
setTab(TABS.includes(location.hash.slice(1)) ? location.hash.slice(1) : S.tab);

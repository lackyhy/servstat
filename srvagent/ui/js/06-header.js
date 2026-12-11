// ---------- шапка ----------
function renderHeader(){
  const o = S.ov; if (!o) return;
  const s = o.sys;
  const hh = `${priv(s.hostname)} · ${esc(s.os)} · up ${fDur(s.uptime)}`;
  if ($('#hhost').dataset.h !== hh){ $('#hhost').innerHTML = hh; $('#hhost').dataset.h = hh }
  const rx = s.history.length ? s.history[s.history.length-1] : {};
  const mem = s.memTotal ? (s.memTotal - s.memAvail) / s.memTotal * 100 : 0;
  $('#hstats').innerHTML = `<span>CPU <b>${fPct(s.cpu)}</b></span><span>RAM <b>${fPct(mem)}</b></span><span>LA <b>${s.load[0].toFixed(2)}</b></span><span class="in">↓ <b>${fBit(rx.rx)}</b></span><span class="out">↑ <b>${fBit(rx.tx)}</b></span>`;
  const cap = o.capture;
  $('#live').className = cap.running ? '' : 'off';
  $('#live').title = cap.running ? 'захват трафика идёт' : 'захват трафика выключен';
}

// подпись KPI из частей через « · »: перенос только между частями, точка остаётся в конце строки
const subParts = sub => !String(sub ?? '').includes(' · ') ? String(sub ?? '') : String(sub ?? '').split(' · ').map((x, i, a) => `<span class="nw">${x}${i < a.length - 1 ? ' ·' : ''}</span>`).join(' ');

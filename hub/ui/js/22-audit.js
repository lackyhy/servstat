// ---------- сводный аудит безопасности ----------
async function openAudit(fresh){
  S.menuOpen = null; $$('.menu.on').forEach(m => m.classList.remove('on'));
  $('#m-audit').classList.add('on');
  $('#au-list').innerHTML = `<div class="empty">${fresh ? 'проверяю все серверы заново — до минуты…' : 'собираю аудит со всех серверов — первый раз до минуты…'}</div>`;
  try {
    const r = await api('/api/audit' + (fresh ? '?fresh=1' : ''));
    const L = r.servers.slice().sort((a, b) => (a.report ? a.report.score : 999) - (b.report ? b.report.score : 999));
    const ok = L.filter(x => x.report);
    $('#au-sum').textContent = ok.length ? `серверов проверено: ${ok.length} · проблем ${ok.reduce((s, x) => s + x.report.bad, 0)} · предупреждений ${ok.reduce((s, x) => s + x.report.warn, 0)}` : '';
    $('#au-list').innerHTML = L.map(x => {
      if (!x.report) return `<div class="aurow2"><a class="evs" href="#/s/${x.id}" onclick="closeModals()">${esc(x.name)}</a><span class="mute">${esc(x.err || 'нет данных')}</span></div>`;
      const r = x.report, cls = r.score >= 85 ? 'ok' : r.score >= 60 ? 'warn' : 'bad';
      const probs = r.items.filter(i => i.status === 'bad' || i.status === 'warn').sort((a, b) => (a.status === 'bad' ? 0 : 1) - (b.status === 'bad' ? 0 : 1));
      return `<div class="aurow2"><a class="evs" href="#/s/${x.id}/security" onclick="closeModals()" title="открыть вкладку «Безопасность»">${esc(x.name)}</a><b class="ausc ${cls}">${r.score}</b><div class="aup">${probs.length ? probs.map(i => `<span class="tag ${i.status === 'bad' ? 'bad' : 'warn'}" title="${esc(i.detail || '')}">${esc(i.title)}${i.fix ? ' ·&nbsp;можно исправить' : ''}</span>`).join(' ') : '<span class="ok">проблем нет</span>'}</div></div>`;
    }).join('');
  } catch (e) { $('#au-list').innerHTML = `<div class="bad">${esc(e.message)}</div>` }
}
$('#auditBtn').onclick = () => openAudit(false);
$('#au-fresh').onclick = () => openAudit(true);

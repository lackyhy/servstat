// ---------- лог задания ----------
let jobT;
function showJob(id, title){
  $('#job-title').textContent = title;
  $('#job-log').textContent = '…';
  $('#job-st').textContent = 'выполняется…';
  $('#m-job').classList.add('on');
  clearTimeout(jobT);
  const poll = async () => {
    try {
      const j = await api('/api/jobs/' + id);
      const pre = $('#job-log');
      pre.innerHTML = j.lines.map(l => `<span class="${l.includes('✗') ? 'bad' : l.includes('✓') ? 'ok' : ''}">${esc(l)}</span>`).join('\n');
      pre.scrollTop = pre.scrollHeight;
      if (j.done){ $('#job-st').innerHTML = j.ok ? '<span class="ok">✓ готово</span>' : '<span class="bad">✗ не получилось — см. лог</span>'; load(); return }
    } catch (e) { $('#job-st').textContent = e.message }
    jobT = setTimeout(poll, 800);
  };
  poll();
}

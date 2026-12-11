// ---------- добавление / редактирование ----------
let editId = null, hostsLoaded = false;
async function openEdit(id){
  editId = id || null;
  const s = id ? srvById(id) : null;
  $('#ed-title').textContent = s ? `Сервер «${s.name}»` : 'Добавить сервер';
  $('#ed-save').textContent = s ? 'Сохранить' : 'Добавить';
  $('#ed-host').value = s ? s.host : '';
  $('#ed-port').value = s && s.port ? s.port : '';
  $('#ed-name').value = s ? s.name : '';
  $('#ed-tags').value = s ? (s.tags || []).join(', ') : '';
  $('#ed-aport').value = s ? s.agentPort : 9300;
  $('#ed-tlim').value = s && s.trafficLimitGb ? s.trafficLimitGb : '';
  $('#ed-tday').value = s && s.trafficResetDay ? s.trafficResetDay : '';
  $('#ed-tmode').value = s && s.trafficMode || 'sum';
  $('#ed-inst').checked = !s;
  $('#ed-code').value = ''; $('#ed-code-h').style.display = 'none';
  $('#ed-code').style.display = $('#ed-code-l').style.display = s ? 'none' : '';
  $('#m-edit').classList.add('on');
  setTimeout(() => $(s ? '#ed-name' : '#ed-host').focus(), 30);
  if (!hostsLoaded){ hostsLoaded = true; try { const h = await api('/api/sshhosts'); $('#sshhosts').innerHTML = h.map(x => `<option value="${esc(x)}">`).join('') } catch {} }
}
$('#addBtn').onclick = () => openEdit();

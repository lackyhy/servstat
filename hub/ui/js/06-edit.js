// ---------- добавление / редактирование ----------
let editId = null, hostsLoaded = false, edDel = {pass: false, key: false};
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
  // доступ: пароль и ключи (сами секреты в браузер не возвращаются — только «сохранено»)
  edDel = {pass: false, key: false};
  $('#ed-pass').value = $('#ed-priv').value = $('#ed-pub').value = ''; $('#ed-gen').checked = false; $('#ed-priv').disabled = false;
  $('#ed-pass-x').style.display = s?.hasPass ? '' : 'none';
  $('#ed-priv-x').style.display = s?.hasKey ? '' : 'none';
  $('#ed-pass').placeholder = s?.hasPass ? 'новый пароль — или оставьте пустым' : 'если на сервере вход по паролю';
  authSummary(s);
  $('#ed-auth').open = !!(s?.hasPass || s?.hasKey);
  $('#m-edit').classList.add('on');
  setTimeout(() => $(s ? '#ed-name' : '#ed-host').focus(), 30);
  if (!hostsLoaded){ hostsLoaded = true; try { const h = await api('/api/sshhosts'); $('#sshhosts').innerHTML = h.map(x => `<option value="${esc(x)}">`).join('') } catch {} }
}
$('#addBtn').onclick = () => openEdit();

function authSummary(s){
  const p = $('#ed-pass').value || (s?.hasPass && !edDel.pass), k = $('#ed-priv').value.trim() || $('#ed-gen').checked || (s?.hasKey && !edDel.key);
  $('#ed-auth-s').textContent = p && k ? 'свой ключ и пароль' : k ? 'свой ключ' : p ? 'пароль' : 'системный SSH (~/.ssh, ssh-agent)';
}
$('#ed-auth').addEventListener('input', () => authSummary(editId ? srvById(editId) : null));
$('#ed-gen').onchange = e => { $('#ed-priv').disabled = e.target.checked; authSummary(editId ? srvById(editId) : null) };
$('#ed-auth').addEventListener('click', e => {
  const d = e.target.closest('[data-del]');
  if (d){ edDel[d.dataset.del] = true; d.parentElement.innerHTML = `<span class="warn">${d.dataset.del === 'pass' ? 'пароль' : 'ключ'} удалится при сохранении</span>`; authSummary(editId ? srvById(editId) : null) }
  const f = e.target.closest('[data-file]');
  if (f){ e.preventDefault(); const inp = $('#ed-file'); inp.value = ''; inp.dataset.to = f.dataset.file; inp.click() }
});
$('#ed-file').onchange = async e => {
  const f = e.target.files[0]; if (!f) return;
  if (f.size > 64 << 10){ toast('файл слишком большой для ключа', true); return }
  const t = await f.text(), to = $('#' + e.target.dataset.to);
  to.value = t.trim(); to.dispatchEvent(new Event('input', {bubbles: true}));
};
// поля доступа для запроса: только то, что меняется
function authBody(){
  const b = {}, pass = $('#ed-pass').value, priv = $('#ed-priv').value.trim(), pub = $('#ed-pub').value.trim();
  if (pass) b.password = pass; else if (edDel.pass) b.password = '';
  if ($('#ed-gen').checked) b.genKey = true;
  else if (priv) b.privateKey = priv; else if (edDel.key) b.privateKey = '';
  if (pub) b.publicKey = pub;
  return b;
}

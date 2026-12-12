// ---------- КОНТЕЙНЕРЫ ----------
function renderContainers(){
  const dk = S.docker;
  if (!dk) return;
  if (!dk.available){ $('#ct-tbl').innerHTML = '<div class="empty">Docker на сервере не найден (/var/run/docker.sock)</div>'; $('#ct-kpi').innerHTML = ''; return }
  if (dk.error){ $('#ct-tbl').innerHTML = `<div class="empty bad">${esc(dk.error)}</div>`; return }
  const all = dk.containers, mode = segVal('#ct-seg'), q = $('#ct-q').value.trim().toLowerCase(), grp = $('#ct-grp').checked;
  let rows = all.filter(c => mode === 'all' || (mode === 'running') === (c.state === 'running'));
  if (q) rows = rows.filter(c => [c.name, c.image, c.project, c.service, c.status, ...(c.ports || [])].join(' ').toLowerCase().includes(q));
  const run = all.filter(c => c.state === 'running');
  const kpi = (label, v, sub, cls) => `<div class="card kpi"><h3>${label}</h3><div class="v ${cls || ''}">${v}</div><div class="s">${subParts(sub)}</div></div>`;
  const unhealthy = all.filter(c => c.health === 'unhealthy').length, exited = all.filter(c => c.state === 'exited').length;
  $('#ct-kpi').innerHTML = kpi('Контейнеры', `${run.length} / ${all.length}`, `работают · Docker ${esc(dk.version)}`) +
    kpi('CPU', fPct(run.reduce((a, c) => a + c.cpu, 0)), 'суммарно по контейнерам') +
    kpi('Память', fB(run.reduce((a, c) => a + c.mem, 0)), 'cgroup memory.current') +
    kpi('Сеть', `<span class="in">↓${fBit(run.reduce((a, c) => a + c.rxRate, 0))}</span>`, `<span class="out">↑ ${fBit(run.reduce((a, c) => a + c.txRate, 0))}</span>`) +
    kpi('Проблемы', unhealthy + exited, `${unhealthy} unhealthy · ${exited} остановлено`, unhealthy ? 'bad' : '') +
    kpi('Образы', dk.images, '<span class="f" id="ct-img2">показать</span>');
  $('#ct-n').textContent = `${rows.length} из ${all.length}`;
  const act = (c, a, icon, title) => `<button class="ibtn" data-cid="${esc(c.id)}" data-cname="${esc(c.name)}" data-cact="${a}" title="${title}">${icon}</button>`;
  const acts = c => c.state === 'running' ? act(c, 'restart', '↻', 'перезапустить') + act(c, 'stop', '■', 'остановить') + act(c, 'pause', '‖', 'пауза')
    : c.state === 'paused' ? act(c, 'unpause', '▶', 'продолжить') + act(c, 'stop', '■', 'остановить') : act(c, 'start', '▶', 'запустить') + act(c, 'remove', '✕', 'удалить');
  const tr = c => `<tr class="click" data-cid="${esc(c.id)}">
    <td><span class="dot ${c.state}"></span><b>${esc(c.name)}</b>${c.service && c.service !== c.name ? ` <span class="dim">${esc(c.service)}</span>` : ''}</td>
    <td class="ell mute">${esc(c.image)}</td>
    <td><span class="${c.state === 'running' ? '' : 'warn'}">${esc(c.status)}</span>${c.health ? ` <span class="tag ${c.health === 'healthy' ? 'ok' : c.health === 'unhealthy' ? 'bad' : 'warn'}">${c.health}</span>` : ''}</td>
    <td class="n">${c.state === 'running' ? fPct(c.cpu) : ''}</td>
    <td class="n">${c.mem ? fB(c.mem) + (c.memLimit ? ` <span class="dim">/ ${fB(c.memLimit)}</span>` : '') : ''}</td>
    <td class="n">${c.state === 'running' ? `<span class="in">${fBit(c.rxRate)}</span> <span class="out">${fBit(c.txRate)}</span>` : ''}</td>
    <td class="mute">${(c.ports || []).map(esc).join('<br>')}</td>
    <td class="n">${c.procs || ''}</td>
    <td style="white-space:nowrap">${acts(c)}</td></tr>`;
  let h = '<table><thead><tr><th>Контейнер</th><th>Образ</th><th>Статус</th><th class="n">CPU</th><th class="n">Память</th><th class="n">Сеть ↓ ↑</th><th>Порты</th><th class="n">Проц.</th><th></th></tr></thead><tbody>';
  if (grp){
    const groups = new Map();
    for (const c of rows){ const k = c.project || ''; if (!groups.has(k)) groups.set(k, []); groups.get(k).push(c) }
    for (const [proj, list] of [...groups].sort((a, b) => (a[0] === '') - (b[0] === '') || a[0].localeCompare(b[0]))){
      const ids = list.map(c => c.id).join(',');
      const r = list.filter(c => c.state === 'running').length;
      h += `<tr class="grp"><td colspan="3">${proj ? '<span class="tag acc" style="margin-right:6px">compose</span>' + esc(proj) : 'без compose-проекта'} <span class="mute" style="font-weight:400">${r}/${list.length} работают</span></td><td class="n">${fPct(list.reduce((a, c) => a + c.cpu, 0))}</td><td class="n">${fB(list.reduce((a, c) => a + c.mem, 0))}</td><td colspan="3"></td><td style="white-space:nowrap">${proj ? `<button class="ibtn" data-cid="${ids}" data-cname="${esc('проект ' + proj)}" data-cact="restart" title="перезапустить весь проект">↻</button><button class="ibtn" data-cid="${ids}" data-cname="${esc('проект ' + proj)}" data-cact="stop" title="остановить весь проект">■</button><button class="ibtn" data-cid="${ids}" data-cname="${esc('проект ' + proj)}" data-cact="start" title="запустить весь проект">▶</button>` : ''}</td></tr>`;
      h += list.map(tr).join('');
    }
  } else h += rows.map(tr).join('');
  $('#ct-tbl').innerHTML = rows.length ? h + '</tbody></table>' : '<div class="empty">нет контейнеров под фильтр</div>';
  const i2 = $('#ct-img2'); if (i2) i2.onclick = toggleImages;
  if (S.showImages) renderImages();
}
const CACT = {start: 'запустить', stop: 'остановить', restart: 'перезапустить', pause: 'приостановить', unpause: 'продолжить', kill: 'убить (SIGKILL)', remove: 'УДАЛИТЬ'};
async function containerAction(ids, action, name){
  const list = ids.split(',');
  if (!await ask(`${CACT[action]} ${name}?` + (action === 'remove' ? '\n\nКонтейнер будет удалён (тома останутся).' : '') + (list.length > 1 ? `\n\nКонтейнеров: ${list.length}` : ''))) return;
  toast(`${CACT[action]}: ${name}…`);
  const res = await Promise.allSettled(list.map(id => post('api/docker/action', {id, action})));
  const bad = res.find(r => r.status === 'rejected');
  if (bad) toast(bad.reason.message, true); else toast(`${name}: готово`);
  refreshNow();
  if ($('#drawer').classList.contains('on') && S.ctOpen && list.includes(S.ctOpen)) setTimeout(() => openContainer(S.ctOpen), 500);
}
function toggleImages(){ S.showImages = !S.showImages; $('#im-card').style.display = S.showImages ? '' : 'none'; imgT = 0; if (S.showImages) refreshNow() }
$('#ct-img').onclick = toggleImages;
$('#im-prune').onclick = async () => { if (!await ask('Удалить все висячие (dangling) образы?')) return; try { const r = await post('api/docker/prune', {}); toast(r.message); imgT = 0; refreshNow() } catch (e) { toast(e.message, true) } };
function renderImages(){
  const im = S.images; if (!im) { $('#im-tbl').innerHTML = '<div class="empty">загрузка…</div>'; return }
  $('#im-tbl').innerHTML = table('images', [
    {k:'t', t:'Образ', f: i => i.tags && i.tags.length ? i.tags.map(t => `<b>${esc(t)}</b>`).join('<br>') : '<span class="dim">&lt;none&gt;</span>', s: i => (i.tags || [''])[0]},
    {k:'id', t:'ID', f: i => `<span class="mute">${esc(i.id.replace('sha256:', '').slice(0, 12))}</span>`},
    {k:'s', t:'Размер', n:1, f: i => fB(i.size), s: i => i.size},
    {k:'u', t:'Контейнеров', n:1, f: i => i.used || '<span class="dim">0</span>', s: i => i.used},
    {k:'c', t:'Создан', f: i => `<span class="mute">${fAgo(i.created * 1000)}</span>`, s: i => i.created},
    {k:'x', t:'', f: i => i.used ? '' : `<button class="ibtn" data-img="${esc(i.id)}" title="удалить образ">✕</button>`},
  ], im, {sort: {k:'c', d:'desc'}});
  $$('[data-img]', $('#im-tbl')).forEach(b => b.onclick = async e => {
    e.stopPropagation();
    if (!await ask('Удалить образ ' + b.dataset.img.slice(7, 19) + '?')) return;
    try { await post('api/docker/image/remove', {id: b.dataset.img.replace('sha256:', '')}); toast('образ удалён'); imgT = 0; refreshNow() } catch (er) { toast(er.message, true) }
  });
}
async function openContainer(id){
  S.ctOpen = id;
  drawer('Контейнер', '<div class="empty">загрузка…</div>');
  let d; try { d = await api('api/docker/inspect?id=' + encodeURIComponent(id)) } catch (e) { $('#dr-b').innerHTML = `<div class="empty bad">${esc(e.message)}</div>`; return }
  const st = d.state, cfg = d.config, hc = d.hostConfig, name = d.name;
  $('#dr-t').textContent = `Контейнер · ${name}`;
  const btn = (a, cls) => `<button class="btn sm ${cls || ''}" data-cid="${esc(id)}" data-cname="${esc(name)}" data-cact="${a}">${CACT[a]}</button>`;
  const acts = st.Running ? (st.Paused ? btn('unpause') : btn('restart', 'pri') + btn('stop') + btn('pause') + btn('kill', 'danger')) : btn('start', 'pri') + btn('remove', 'danger');
  const ports = Object.entries(d.ports || {}).map(([k, v]) => (v || []).map(b => `${esc(b.HostIp || '*')}:${esc(b.HostPort)} → ${esc(k)}`).join('<br>') || `${esc(k)} <span class="dim">(не опубликован)</span>`).join('<br>');
  const nets = Object.entries(d.networks || {}).map(([k, v]) => `<b>${esc(k)}</b> ${esc(v.IPAddress || '')}${v.Gateway ? ` <span class="dim">gw ${esc(v.Gateway)}</span>` : ''}`).join('<br>');
  const mounts = (d.mounts || []).map(m => `${esc(m.Source)} → <b>${esc(m.Destination)}</b> <span class="dim">${esc(m.Type)}${m.RW ? '' : ' ro'}</span>`).join('<br>');
  const secret = /pass|secret|token|key|pwd|auth|credential/i;
  const env = (cfg.Env || []).map(e => { const [k, ...v] = e.split('='); const val = v.join('='); return `<div><b>${esc(k)}</b>=<span class="${secret.test(k) ? 'envv sec' : 'envv'}" data-v="${esc(val)}">${secret.test(k) ? '••••••' : esc(val)}</span></div>` }).join('');
  const health = st.Health ? `<span class="tag ${st.Health.Status === 'healthy' ? 'ok' : st.Health.Status === 'unhealthy' ? 'bad' : 'warn'}">${esc(st.Health.Status)}</span>` + (st.Health.Log && st.Health.Log.length ? ` <span class="dim">${esc(st.Health.Log[st.Health.Log.length - 1].Output || '').slice(0, 160)}</span>` : '') : '';
  $('#dr-b').innerHTML = `
    <div class="tools">${acts}<span class="sp"></span><button class="btn sm" id="ct-procs">процессы</button></div>
    ${kvl([
      ['Состояние', `<span class="dot ${esc(st.Status)}"></span>${esc(st.Status)}${st.OOMKilled ? ' <span class="tag bad">OOM</span>' : ''}${!st.Running && st.ExitCode != null ? ` · код выхода ${st.ExitCode}` : ''}`],
      ['Здоровье', health], ['Ошибка', esc(st.Error)],
      ['Запущен', st.StartedAt && !st.StartedAt.startsWith('0001') ? `${new Date(st.StartedAt).toLocaleString()} (${fAgo(Date.parse(st.StartedAt))})` : ''],
      ['Остановлен', !st.Running && st.FinishedAt && !st.FinishedAt.startsWith('0001') ? new Date(st.FinishedAt).toLocaleString() : ''],
      ['Образ', esc((d.imageTags || [cfg.Image]).join(', ')) + (d.imageSize ? ` <span class="dim">${fB(d.imageSize)}</span>` : '')],
      ['Команда', `<span class="mono">${esc([...(cfg.Entrypoint || []), ...(cfg.Cmd || [])].join(' '))}</span>`],
      ['Рестарт-политика', esc(hc.RestartPolicy.Name || 'no') + (d.restartCount ? ` · перезапусков: <span class="warn">${d.restartCount}</span>` : '')],
      ['Лимиты', [hc.Memory ? 'память ' + fB(hc.Memory) : '', hc.NanoCpus ? 'CPU ' + (hc.NanoCpus / 1e9) : ''].filter(Boolean).join(' · ') || '<span class="dim">нет</span>'],
      ['Привилегированный', hc.Privileged ? '<span class="warn">да</span>' : ''], ['Сеть', esc(hc.NetworkMode)],
      ['PID на хосте', st.Pid ? `<span class="f" data-pid="${st.Pid}">${st.Pid}</span>` : ''],
      ['Порты', ports], ['Сети', nets], ['Тома', mounts], ['Пользователь / workdir', esc([cfg.User, cfg.WorkingDir].filter(Boolean).join(' · '))],
      ['ID', `<span class="mono dim">${esc(d.id.slice(0, 24))}…</span>`],
    ])}
    <div class="sec">Логи</div>
    <div class="tools"><select id="cl-n"><option>100</option><option selected>300</option><option>1000</option><option>3000</option></select>
      <select id="cl-since"><option value="">всё время</option><option value="15m">15 мин</option><option value="1h">1 час</option><option value="24h">24 часа</option></select>
      <input type="search" id="cl-q" placeholder="поиск в логах" style="width:180px"><button class="btn sm" id="cl-go">показать</button><label class="chk"><input type="checkbox" id="cl-f"> следить</label></div>
    <pre class="log" id="cl-out" style="max-height:40vh"><span class="dim">загрузка…</span></pre>
    <div class="sec">Выполнить команду в контейнере</div>
    <div class="tools"><input type="text" id="cx-cmd" placeholder="например: ls -la /app   (sh -c, без интерактива, до 60 с)" style="flex:1;font-family:var(--mono)"><button class="btn sm pri" id="cx-go">выполнить</button></div>
    <pre class="log" id="cx-out" style="max-height:30vh;display:none"></pre>
    ${env ? `<details data-key="ct:env" ${det('ct:env', false)}><summary>Переменные окружения (${(cfg.Env || []).length}) — секреты скрыты, клик показывает</summary><div class="mono" style="font-size:12px;word-break:break-all">${env}</div></details>` : ''}
    ${cfg.Labels && Object.keys(cfg.Labels).length ? `<details data-key="ct:labels" ${det('ct:labels', false)}><summary>Метки (${Object.keys(cfg.Labels).length})</summary>${kvl(Object.entries(cfg.Labels).map(([k, v]) => [esc(k), esc(v)]))}</details>` : ''}`;
  $$('.envv.sec', $('#dr-b')).forEach(el => el.onclick = () => { el.textContent = el.dataset.v; el.classList.remove('sec') });
  $('#ct-procs').onclick = () => { closeDrawer(); $('#pr-q').value = id.slice(0, 12); $('#pr-tree').checked = true; setTab('procs') };
  const logs = async () => {
    const out = $('#cl-out'); if (!out) return;
    const atBottom = out.scrollTop + out.clientHeight >= out.scrollHeight - 30;
    try {
      const r = await api(`api/docker/logs?id=${encodeURIComponent(id)}&n=${$('#cl-n').value}&since=${$('#cl-since').value}&q=${encodeURIComponent($('#cl-q').value)}`);
      out.innerHTML = r.lines.length ? hlLog(r.lines.join('\n'), $('#cl-q').value) : '<span class="dim">пусто</span>';
      if (atBottom || !out.dataset.l){ out.scrollTop = out.scrollHeight; out.dataset.l = 1 }
    } catch (e) { out.innerHTML = `<span class="e">${esc(e.message)}</span>` }
  };
  $('#cl-go').onclick = logs; ['#cl-n', '#cl-since'].forEach(s => $(s).onchange = logs);
  $('#cl-q').onkeydown = e => { if (e.key === 'Enter') logs() };
  $('#cl-f').onchange = e => { clearInterval(S.drTimer); S.drTimer = e.target.checked ? setInterval(logs, 2500) : null };
  const exec = async () => {
    const cmd = $('#cx-cmd').value.trim(); if (!cmd) return;
    const out = $('#cx-out'); out.style.display = ''; out.innerHTML = `<span class="dim">$ ${esc(cmd)}\nвыполняется…</span>`;
    try { const r = await post('api/docker/exec', {id, cmd}); out.innerHTML = `<span class="dim">$ ${esc(cmd)}</span>\n${esc(r.output)}<span class="${r.exitCode ? 'e' : 'dim'}">[код выхода ${r.exitCode}]</span>` } catch (e) { out.innerHTML = `<span class="e">${esc(e.message)}</span>` }
  };
  $('#cx-go').onclick = exec; $('#cx-cmd').onkeydown = e => { if (e.key === 'Enter') exec() };
  logs();
}

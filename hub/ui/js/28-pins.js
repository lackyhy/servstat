// ---------- шапка: что закреплено кнопками, а что — в меню «⋯» (настраивается, хранится в браузере) ----------
// key: [иконка, полное название, коротко для шапки, только иконка в шапке]
const PIN_ITEMS = {
  fleet: ['▤', 'Графики всех серверов', 'Графики'],
  cmd: ['›_', 'Команды на нескольких серверах', 'Команды'],
  priv: ['', 'Показать / скрыть адреса', '', true],
  notify: ['', 'Уведомления в Telegram', '', true],
  settings: ['', 'Настройки хаба', '', true],
  mesh: ['⇄', 'Связность VPN', 'Связность'],
  status: ['▥', 'Доступность', 'Доступность'],
  stats: ['∑', 'Статистика и рекорды', 'Статистика'],
  security: ['⚿', 'Безопасность парка', 'Безопасность'],
  vpn: ['◎', 'Клиенты VPN', 'Клиенты VPN'],
  reach: ['◇', 'Доступ к сервисам', 'Сервисы'],
  events: ['◷', 'Хронология событий', 'События'],
  audit: ['⚑', 'Аудит безопасности', 'Аудит'],
  export: ['⇪', 'Экспорт серверов', 'Экспорт'],
  import: ['⇩', 'Импорт серверов', 'Импорт'],
};
const PIN_DEFAULT = ['fleet', 'cmd', 'priv', 'notify', 'settings'];
let pins = (store.get('hdr.pins', null) || PIN_DEFAULT).filter(k => PIN_ITEMS[k]);

// подготовить элементы: подписи для шапки и для меню
$$('[data-pin]').forEach(el => {
  const [ic, long, short, iconOnly] = PIN_ITEMS[el.dataset.pin] || [];
  if (!long) return;
  if (iconOnly) el.insertAdjacentHTML('beforeend', `<span class="pt">${esc(long)}</span>`);
  else el.innerHTML = `<span class="pi">${esc(ic)}</span><span class="pt">${esc(long)}</span><span class="ps">${esc(short)}</span>`;
  el.dataset.iconOnly = iconOnly ? '1' : '';
});

function pinLayout(){
  const bar = $('header .bar'), hm = bar.querySelector('.hmenu'), menu = $('#hmenu');
  for (const k of pins){ // закреплённые — кнопками перед «⋯», по порядку
    const el = $(`[data-pin="${k}"]`); if (!el) continue;
    el.classList.add('btn'); el.classList.toggle('icon', !!el.dataset.iconOnly);
    el.querySelector('.pinx')?.remove();
    bar.insertBefore(el, hm);
  }
  menu.querySelectorAll('.pinsec').forEach(e => e.remove());
  for (const k of Object.keys(PIN_ITEMS)){ // остальные — в меню, в своём порядке
    if (pins.includes(k)) continue;
    const el = $(`[data-pin="${k}"]`); if (!el) continue;
    el.classList.remove('btn', 'icon');
    if (!el.querySelector('.pinx')) el.insertAdjacentHTML('beforeend', `<span class="pinx" data-pinadd="${k}" title="закрепить в шапке">закрепить</span>`);
    menu.appendChild(el);
  }
  // внизу меню — что сейчас в шапке, с «открепить» и порядком
  menu.insertAdjacentHTML('beforeend', `<hr class="pinsec"><div class="pinsec pinhd">В шапке</div>${pins.map((k, i) => `<div class="pinsec pinrow"><span>${esc(PIN_ITEMS[k][1])}</span>
    ${i ? `<span class="pinx" data-pinup="${k}" title="левее">←</span>` : ''}<span class="pinx" data-pindel="${k}" title="убрать из шапки в это меню">открепить</span></div>`).join('') || '<div class="pinsec pinrow mute">ничего — всё в этом меню</div>'}
    ${JSON.stringify(pins) !== JSON.stringify(PIN_DEFAULT) ? '<div class="pinsec pinrow"><span class="pinx" data-pinreset="1">как было</span></div>' : ''}`);
}
$('#hmenu').addEventListener('click', e => {
  const x = e.target.closest('[data-pinadd],[data-pindel],[data-pinup],[data-pinreset]'); if (!x) return;
  e.preventDefault(); e.stopPropagation(); // не выполнять пункт меню и не закрывать меню
  const d = x.dataset;
  if (d.pinadd) pins.push(d.pinadd);
  if (d.pindel) pins = pins.filter(k => k !== d.pindel);
  if (d.pinup){ const i = pins.indexOf(d.pinup); if (i > 0) [pins[i - 1], pins[i]] = [pins[i], pins[i - 1]] }
  if (d.pinreset) pins = [...PIN_DEFAULT];
  store.set('hdr.pins', pins); pinLayout(); menuFit($('#hmenu'));
}, true);
// правый клик по кнопке в шапке — открепить
$('header .bar').addEventListener('contextmenu', e => {
  const el = e.target.closest('.bar > [data-pin]'); if (!el) return;
  e.preventDefault();
  pins = pins.filter(k => k !== el.dataset.pin); store.set('hdr.pins', pins); pinLayout();
  toast(`«${PIN_ITEMS[el.dataset.pin][1]}» — теперь в меню ⋯`);
});
pinLayout();

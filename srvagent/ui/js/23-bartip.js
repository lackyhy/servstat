// ---------- подсказки у столбиков (баны, SSH-атаки, трафик по дням) ----------
// срабатывают по всей высоте графика: столбик выбирается по горизонтали, даже если он нулевой
(() => {
  const tip = document.createElement('div'); tip.id = 'bartip'; document.body.appendChild(tip);
  let cur = null;
  const hide = () => { tip.style.display = 'none'; cur?.classList.remove('hov'); cur = null };
  document.addEventListener('mousemove', e => {
    const box = e.target.closest('.hbars, .ubars');
    if (!box || !box.children.length){ if (cur) hide(); return }
    const bars = [...box.children], r = box.getBoundingClientRect();
    // ближайший столбик по X
    let best = bars[0], bd = Infinity;
    for (const b of bars){ const br = b.getBoundingClientRect(), c = br.left + br.width / 2, d = Math.abs(e.clientX - c); if (d < bd){ bd = d; best = b } }
    if (best.title){ best.dataset.tip = best.title; best.removeAttribute('title') } // без медленной системной подсказки
    if (cur !== best){ cur?.classList.remove('hov'); cur = best; cur.classList.add('hov') }
    tip.textContent = best.dataset.tip || '';
    tip.style.display = tip.textContent ? 'block' : 'none';
    const tw = tip.offsetWidth, th = tip.offsetHeight;
    let x = e.clientX + 14, y = r.top - th - 8;
    if (x + tw > innerWidth - 8) x = e.clientX - tw - 14;
    if (y < 4) y = r.bottom + 8;
    tip.style.left = x + 'px'; tip.style.top = y + 'px';
  });
  document.addEventListener('scroll', hide, true);
})();

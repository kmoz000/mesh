(() => {
  const atlas = document.getElementById('feature-atlas');
  if (!atlas) return;
  const views = [...atlas.querySelectorAll('.atlas-view')];
  const menu = atlas.querySelector('.atlas-tabs');
  const reduce = matchMedia('(prefers-reduced-motion: reduce)');
  let current = 0, step = 0, timer = 0, playing = false, visible = false;

  const jump = (index) => {
    const active = views[current], buttons = [...active.querySelectorAll('[data-atlas-step]')];
    step = (index + buttons.length) % buttons.length;
    active.querySelector('.atlas-plate').dataset.stage = String(step);
    buttons.forEach((b,i) => b.setAttribute('aria-pressed', String(i === step)));
    active.querySelectorAll('[data-atlas-note]').forEach((n,i) => { n.hidden = i !== step; });
    active.querySelectorAll('[data-atlas-mark]').forEach(n => n.classList.toggle('active', Number(n.dataset.atlasMark) === step));
    if (active.querySelector('.atlas-air')) {
      const tx = [25, 50, 75][step], time = 100*(tx/2.4)/(tx/2.4+(100-tx)/0.6);
      active.querySelector('[data-atlas-bytes]').textContent = tx+'% TX · '+(100-tx)+'% RX';
      active.querySelector('[data-atlas-time]').textContent = Math.round(time)+'% TX · '+(100-Math.round(time))+'% RX';
      active.querySelector('[data-atlas-bytebar]').style.width = tx+'%';
      active.querySelector('[data-atlas-timebar]').style.width = time+'%';
    }
  };
  const playback = () => {
    clearInterval(timer);
    const running = playing && visible && !document.hidden;
    atlas.classList.toggle('atlas-running', running);
    views.forEach((v,i) => {
      const button = v.querySelector('.atlas-play'), on = playing && i === current;
      button.setAttribute('aria-pressed',String(on));
      button.setAttribute('aria-label',on ? 'Pause sequence' : 'Play sequence');
      button.textContent = on ? 'Ⅱ Pause' : '▶ Play';
    });
    if (running) timer = setInterval(() => jump(step+1), 4000);
  };
  const select = (i) => {
    current = i;
    views.forEach((v,j) => { v.hidden = j !== i; v.open = j === i; });
    [...menu.children].forEach((b,j) => b.setAttribute('aria-pressed', String(j === i)));
    jump(0); playback();
  };
  views.forEach((v,i) => {
    const button = document.createElement('button');
    button.type = 'button'; button.textContent = v.querySelector('summary').textContent;
    button.setAttribute('aria-controls', v.id);
    button.addEventListener('click', () => select(i));
    menu.append(button);
    v.querySelector('.atlas-stepbar').hidden = false;
    v.querySelectorAll('[data-atlas-step]').forEach((b,j) => b.addEventListener('click', () => {
      playing = false; jump(j); playback();
    }));
    v.querySelector('.atlas-play').addEventListener('click', () => { playing = !playing; playback(); });
  });
  atlas.addEventListener('click', () => atlas.classList.add('atlas-interacted'), {once:true, capture:true});
  atlas.classList.add('atlas-ready'); menu.hidden = false;
  // Start in a stable state. Playback is explicitly requested, stays offscreen
  // when the page is hidden, and reduced motion suppresses interpolated travel.
  select(0);
  if ('IntersectionObserver' in window) {
    new IntersectionObserver(entries => {visible = entries[0].isIntersecting; playback();}).observe(atlas);
  } else {visible = true;}
  reduce.addEventListener('change', () => { if (reduce.matches) {playing = false; playback();} });
  document.addEventListener('visibilitychange', playback);
})();

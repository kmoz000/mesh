import gsap from 'gsap';
import { ease, isTouch, motionOn } from './env';

/**
 * Pointer interactions. All gated on html.motion and a real pointer.
 *
 *   data-magnetic="0.3"  the element leans toward the pointer
 *   data-fill            CSS vars --mx/--my record where the pointer entered,
 *                        the stylesheet draws the signal fill from that side
 *
 * The native cursor is always visible. No cursor follower is used here.
 */

let disposers: Array<() => void> = [];

function magnetic(el: HTMLElement) {
  const strength = parseFloat(el.dataset.magnetic || '0.3') || 0.3;
  const xTo = gsap.quickTo(el, 'x', { duration: 0.6, ease: ease.soft });
  const yTo = gsap.quickTo(el, 'y', { duration: 0.6, ease: ease.soft });
  const move = (e: PointerEvent) => {
    const r = el.getBoundingClientRect();
    const dx = e.clientX - (r.left + r.width / 2);
    const dy = e.clientY - (r.top + r.height / 2);
    xTo(dx * strength);
    yTo(dy * strength);
  };
  const leave = () => {
    gsap.to(el, { x: 0, y: 0, duration: 0.9, ease: 'elastic.out(1, 0.4)' });
  };
  el.addEventListener('pointermove', move);
  el.addEventListener('pointerleave', leave);
  disposers.push(() => {
    el.removeEventListener('pointermove', move);
    el.removeEventListener('pointerleave', leave);
    gsap.set(el, { clearProps: 'x,y' });
  });
}

function fillFromPointer(el: HTMLElement) {
  const set = (e: PointerEvent) => {
    const r = el.getBoundingClientRect();
    const mx = ((e.clientX - r.left) / r.width) * 100;
    const my = ((e.clientY - r.top) / r.height) * 100;
    el.style.setProperty('--mx', `${mx.toFixed(1)}%`);
    el.style.setProperty('--my', `${my.toFixed(1)}%`);
  };
  el.addEventListener('pointerenter', set);
  el.addEventListener('pointerleave', set);
  disposers.push(() => {
    el.removeEventListener('pointerenter', set);
    el.removeEventListener('pointerleave', set);
  });
}

export function initInteractions(root: ParentNode = document) {
  if (!motionOn() || isTouch()) return;
  root.querySelectorAll<HTMLElement>('[data-magnetic]').forEach(magnetic);
  root.querySelectorAll<HTMLElement>('[data-fill]').forEach(fillFromPointer);
}

export function disposeInteractions() {
  disposers.splice(0).forEach((d) => d());
}

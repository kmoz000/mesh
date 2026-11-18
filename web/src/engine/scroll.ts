import gsap from 'gsap';
import { ScrollTrigger } from 'gsap/ScrollTrigger';
import Lenis from 'lenis';
import { motionOn } from './env';

let lenis: Lenis | null = null;
let tick: ((time: number) => void) | null = null;

/**
 * Lenis smooth scroll driven by the GSAP ticker (one clock).
 * ScrollTrigger reads Lenis through the scroll event.
 * Under reduced motion the page keeps native scroll and this is a no-op.
 */
export function initScroll(): Lenis | null {
  if (lenis || !motionOn()) return lenis;
  lenis = new Lenis({
    lerp: 0.1,
    wheelMultiplier: 1,
    smoothWheel: true,
    syncTouch: false,
    autoRaf: false,
  });
  lenis.on('scroll', ScrollTrigger.update);
  tick = (time: number) => lenis?.raf(time * 1000);
  gsap.ticker.add(tick);
  gsap.ticker.lagSmoothing(0);
  return lenis;
}

export const getLenis = () => lenis;

export function stopScroll() {
  lenis?.stop();
}

export function startScroll() {
  lenis?.start();
}

export interface ScrollToOptions {
  offset?: number;
  immediate?: boolean;
  duration?: number;
}

/** Scroll to an element, selector or pixel position through the same clock. */
export function scrollToTarget(
  target: HTMLElement | string | number,
  opts: ScrollToOptions = {},
) {
  if (lenis) {
    lenis.scrollTo(target, {
      offset: opts.offset ?? 0,
      immediate: opts.immediate ?? false,
      duration: opts.duration ?? 1.1,
      easing: (t: number) => 1 - Math.pow(2, -10 * t),
      lock: true,
      force: true,
    });
    return;
  }
  const el =
    typeof target === 'string'
      ? document.querySelector<HTMLElement>(target)
      : typeof target === 'number'
        ? null
        : target;
  if (typeof target === 'number') {
    window.scrollTo({ top: target + (opts.offset ?? 0), behavior: 'auto' });
  } else if (el) {
    const top = el.getBoundingClientRect().top + window.scrollY + (opts.offset ?? 0);
    window.scrollTo({ top, behavior: 'auto' });
  }
}

export function scrollTop(immediate = true) {
  if (lenis) {
    lenis.scrollTo(0, { immediate, force: true, lock: immediate });
  } else {
    window.scrollTo({ top: 0, behavior: 'auto' });
  }
}

export function destroyScroll() {
  if (tick) gsap.ticker.remove(tick);
  tick = null;
  lenis?.destroy();
  lenis = null;
}

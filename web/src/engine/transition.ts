import gsap from 'gsap';
import { ease, motionOn } from './env';

/**
 * Page transitions. A transition is a pair of promises; the lifecycle awaits
 * leave() before navigating and enter() after the new page has mounted.
 *
 * Default: a solid panel wipes in. This project overrides it with the
 * spectrum scan line: a thin signal-blue line sweeps across the viewport,
 * the curtain panel follows it; on enter the same line leads the panel out.
 */
export interface Transition {
  leave(): Promise<void>;
  enter(): Promise<void>;
}

let curtain: HTMLDivElement | null = null;
let line: HTMLDivElement | null = null;
let panel: HTMLDivElement | null = null;

export function ensureCurtain() {
  if (curtain) return curtain;
  curtain = document.createElement('div');
  curtain.className = 'curtain';
  curtain.setAttribute('aria-hidden', 'true');
  panel = document.createElement('div');
  panel.className = 'curtain__panel';
  line = document.createElement('div');
  line.className = 'curtain__line';
  curtain.append(panel, line);
  document.body.appendChild(curtain);
  gsap.set(panel, { clipPath: 'inset(0 100% 0 0)' });
  gsap.set(line, { xPercent: -100, x: 0, opacity: 0 });
  return curtain;
}

const instant: Transition = {
  leave: () => Promise.resolve(),
  enter: () => Promise.resolve(),
};

export const panelWipe: Transition = {
  leave() {
    ensureCurtain();
    return new Promise((resolve) => {
      gsap.fromTo(
        panel!,
        { clipPath: 'inset(100% 0 0 0)' },
        { clipPath: 'inset(0% 0 0 0)', duration: 0.6, ease: ease.inOut, onComplete: resolve },
      );
    });
  },
  enter() {
    return new Promise((resolve) => {
      gsap.to(panel!, {
        clipPath: 'inset(0 0 100% 0)',
        duration: 0.6,
        ease: ease.inOut,
        onComplete: () => {
          gsap.set(panel!, { clipPath: 'inset(0 100% 0 0)' });
          resolve();
        },
      });
    });
  },
};

export const scanLine: Transition = {
  leave() {
    ensureCurtain();
    return new Promise((resolve) => {
      const tl = gsap.timeline({ onComplete: resolve, defaults: { ease: ease.inOut } });
      tl.set(line!, { opacity: 1, xPercent: -100 })
        .set(panel!, { clipPath: 'inset(0 100% 0 0)' })
        .to(line!, { xPercent: 0, x: '100vw', duration: 0.6 }, 0)
        .to(panel!, { clipPath: 'inset(0 0% 0 0)', duration: 0.6 }, 0.04);
    });
  },
  enter() {
    return new Promise((resolve) => {
      const tl = gsap.timeline({
        defaults: { ease: ease.inOut },
        onComplete: () => {
          gsap.set(panel!, { clipPath: 'inset(0 100% 0 0)' });
          gsap.set(line!, { opacity: 0, xPercent: -100, x: 0 });
          resolve();
        },
      });
      tl.set(line!, { opacity: 1, xPercent: -100, x: 0 })
        .to(line!, { xPercent: 0, x: '100vw', duration: 0.6 }, 0)
        .to(panel!, { clipPath: 'inset(0 0 0 100%)', duration: 0.6 }, 0.04)
        .to(line!, { opacity: 0, duration: 0.15 }, 0.5);
    });
  },
};

let current: Transition = scanLine;

export function setTransition(t: Transition) {
  current = t;
}

export function leaveTransition() {
  return motionOn() ? current.leave() : instant.leave();
}

export function enterTransition() {
  return motionOn() ? current.enter() : instant.enter();
}

import gsap from 'gsap';
import { ease, dur, motionOn } from './env';

/**
 * First-load sequence with real progress (fonts + critical images).
 * 1.1 s floor, 2.6 s cap. The counter format is customizable.
 *
 * For this site the loader is a frequency readout: it sweeps 5000 → 6595 MHz
 * while assets load, flashes LOCKED, then the panel lifts. The readout itself
 * is handed to `handoff` (the hero flies it into its own chip) so the loader
 * counter becomes the hero readout.
 *
 * Markup lives in index.html so the panel paints before any script runs:
 *   #loader > .loader__panel + .loader__readout (> .loader__label, .loader__value)
 */
export interface LoaderOptions {
  floor?: number;
  cap?: number;
  from?: number;
  to?: number;
  format?: (v: number) => string;
  /** Runs when the lift starts. The loader resolves once both lift and handoff are done. */
  handoff?: ((readout: HTMLElement) => Promise<void> | void) | null;
}

const FONTS = [
  '400 1em "Space Grotesk"',
  '700 1em "Space Grotesk"',
  '400 1em "Space Mono"',
  '700 1em "Space Mono"',
];

function trackAssets(onStep: () => void): number {
  let total = 0;
  const step = () => onStep();
  if ('fonts' in document) {
    for (const f of FONTS) {
      total++;
      document.fonts.load(f).then(step, step);
    }
  }
  document.querySelectorAll<HTMLImageElement>('img[data-critical]').forEach((img) => {
    total++;
    if (img.complete) step();
    else img.decode().then(step, step);
  });
  return total;
}

export function runLoader(opts: LoaderOptions = {}): Promise<void> {
  const root = document.getElementById('loader');
  if (!root) return Promise.resolve();

  const panel = root.querySelector<HTMLElement>('.loader__panel');
  const readout = root.querySelector<HTMLElement>('.loader__readout');
  const label = root.querySelector<HTMLElement>('.loader__label');
  const value = root.querySelector<HTMLElement>('.loader__value');
  const bar = root.querySelector<HTMLElement>('.loader__bar i');

  // Reduced motion or missing gate: no theatrics, remove at once.
  if (!motionOn() || !panel || !readout || !value) {
    root.remove();
    return Promise.resolve();
  }

  const floor = opts.floor ?? 1100;
  const cap = opts.cap ?? 2600;
  const from = opts.from ?? 5000;
  const to = opts.to ?? 6595;
  const format = opts.format ?? ((v: number) => `${Math.round(v)}`);

  return new Promise<void>((resolve) => {
    let done = 0;
    const total = Math.max(1, trackAssets(() => done++));
    const t0 = performance.now();
    let shown = 0;
    let finished = false;

    const tick = () => {
      const elapsed = performance.now() - t0;
      const real = done / total;
      let target = Math.min(elapsed / floor, real < 1 ? Math.max(real, 0.08) : 1);
      if (elapsed >= cap) target = 1;
      shown += (target - shown) * 0.14;
      if (target === 1 && shown > 0.995) shown = 1;
      value.textContent = format(from + (to - from) * shown);
      if (bar) bar.style.transform = `scaleX(${shown.toFixed(4)})`;
      if (shown === 1 && !finished) {
        finished = true;
        gsap.ticker.remove(tick);
        finish();
      }
    };
    gsap.ticker.add(tick);

    const finish = () => {
      const tl = gsap.timeline();
      // Lock flash: the label switches, the bar blinks in lock colour.
      tl.add(() => {
        root.classList.add('is-locked');
        if (label) label.textContent = 'LOCKED';
      })
        .fromTo(bar ?? value, { opacity: 0.4 }, { opacity: 1, duration: 0.12, repeat: 1, yoyo: true }, 0)
        .to({}, { duration: 0.42 });

      // Lift. The panel goes up; the readout stays and is handed to the hero.
      let handoffDone: Promise<void> | void;
      tl.add(() => {
        root.classList.add('is-lifting');
        handoffDone = opts.handoff ? opts.handoff(readout) : undefined;
        if (!opts.handoff) {
          gsap.to(readout, { opacity: 0, y: -24, duration: dur.s, ease: ease.inOut });
        }
      });
      tl.to(panel, { yPercent: -100, duration: dur.m, ease: ease.inOut }, '<');
      if (bar) tl.to(bar, { opacity: 0, duration: 0.2 }, '<');
      tl.add(async () => {
        await handoffDone;
        root.remove();
        resolve();
      });
    };
  });
}

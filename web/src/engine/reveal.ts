import gsap from 'gsap';
import { ScrollTrigger } from 'gsap/ScrollTrigger';
import { SplitText } from 'gsap/SplitText';
import { ease, dur, motionOn } from './env';

/**
 * Data-attribute reveal system.
 *
 *   data-split="lines|words|chars"   masked text reveal (SplitText)
 *   data-reveal="up|fade|clip|scale" block reveal
 *   data-intro                       plays in the page intro instead of on scroll
 *   data-delay="0.2"                 seconds
 *   data-stagger="0.06"              on a parent: children get index * stagger
 *   data-parallax="0.2"              scrub yPercent through the viewport
 *   data-counter="17800"             counts up on enter; data-format="int|float1|raw"
 *
 * Everything is gated on html.motion. Without it, content is simply visible.
 */

type Tween = gsap.core.Tween | gsap.core.Timeline;

const intros: Array<() => void> = [];
const splitHandles: SplitText[] = [];

function delayFor(el: HTMLElement): number {
  let d = parseFloat(el.dataset.delay || '0') || 0;
  const group = el.parentElement?.closest<HTMLElement>('[data-stagger]');
  if (group) {
    const step = parseFloat(group.dataset.stagger || '0.06') || 0.06;
    const items = Array.from(group.querySelectorAll<HTMLElement>('[data-reveal],[data-split]'));
    const i = items.indexOf(el);
    if (i >= 0) d += i * step;
  }
  return d;
}

function playOnEnter(el: HTMLElement, tw: Tween, intro: boolean) {
  if (intro) {
    intros.push(() => tw.play());
    return;
  }
  ScrollTrigger.create({
    trigger: el,
    start: 'top 88%',
    once: true,
    onEnter: () => tw.play(),
  });
}

function splitReveal(el: HTMLElement) {
  const type = (el.dataset.split || 'lines') as 'lines' | 'words' | 'chars';
  const intro = el.hasAttribute('data-intro');
  const delay = delayFor(el);
  const state = { played: false };
  const split = SplitText.create(el, {
    type: type === 'lines' ? 'lines' : `${type},lines`,
    mask: type,
    autoSplit: true,
    linesClass: 'split-line',
    wordsClass: 'split-word',
    charsClass: 'split-char',
    onSplit(self) {
      const targets =
        type === 'lines' ? self.lines : type === 'words' ? self.words : self.chars;
      const tw = gsap.from(targets, {
        yPercent: 110,
        duration: type === 'lines' ? dur.l : dur.m,
        ease: ease.out,
        stagger: type === 'lines' ? 0.08 : type === 'words' ? 0.035 : 0.018,
        delay,
        paused: true,
        onStart: () => {
          state.played = true;
          el.classList.add('is-in');
        },
      });
      if (state.played) tw.progress(1);
      else playOnEnter(el, tw, intro);
      return tw;
    },
  });
  splitHandles.push(split);
  el.classList.add('is-split');
}

function blockReveal(el: HTMLElement) {
  const kind = el.dataset.reveal || 'up';
  const intro = el.hasAttribute('data-intro');
  const delay = delayFor(el);
  const from: gsap.TweenVars = { opacity: 0 };
  const to: gsap.TweenVars = {
    opacity: 1,
    duration: dur.m,
    ease: ease.out,
    delay,
    paused: true,
    onStart: () => el.classList.add('is-in'),
    clearProps: kind === 'clip' ? 'clipPath' : '',
  };
  switch (kind) {
    case 'up':
      from.y = 28;
      to.y = 0;
      break;
    case 'clip':
      from.clipPath = 'inset(0 0 100% 0)';
      to.clipPath = 'inset(0 0 0% 0)';
      from.opacity = 1;
      to.duration = dur.l;
      to.ease = ease.inOut;
      break;
    case 'scale':
      from.scale = 0.96;
      to.scale = 1;
      to.ease = ease.soft;
      break;
    case 'fade':
    default:
      break;
  }
  const tw = gsap.fromTo(el, from, to);
  playOnEnter(el, tw, intro);
}

function parallax(el: HTMLElement) {
  const amount = parseFloat(el.dataset.parallax || '0.2') || 0.2;
  gsap.fromTo(
    el,
    { yPercent: amount * 60 },
    {
      yPercent: -amount * 60,
      ease: 'none',
      scrollTrigger: {
        trigger: el,
        start: 'top bottom',
        end: 'bottom top',
        scrub: true,
      },
    },
  );
}

const fmtInt = new Intl.NumberFormat('en-US');

export function formatCounter(v: number, format: string | undefined): string {
  switch (format) {
    case 'float1':
      return v.toFixed(1);
    case 'raw':
      return String(Math.round(v));
    case 'int':
    default:
      return fmtInt.format(Math.round(v));
  }
}

function counter(el: HTMLElement) {
  const target = parseFloat(el.dataset.counter || '0') || 0;
  const format = el.dataset.format;
  const intro = el.hasAttribute('data-intro');
  const delay = delayFor(el);
  const proxy = { v: 0 };
  el.textContent = formatCounter(0, format);
  const tw = gsap.to(proxy, {
    v: target,
    duration: dur.xl,
    ease: ease.out,
    delay,
    paused: true,
    onUpdate: () => {
      el.textContent = formatCounter(proxy.v, format);
    },
    onComplete: () => {
      el.textContent = formatCounter(target, format);
    },
  });
  playOnEnter(el, tw, intro);
}

/** Collect every reveal inside root. Call inside a gsap.context so it reverts on leave. */
export function initReveals(root: ParentNode = document) {
  if (!motionOn()) return;
  root.querySelectorAll<HTMLElement>('[data-split]').forEach(splitReveal);
  root.querySelectorAll<HTMLElement>('[data-reveal]').forEach(blockReveal);
  root.querySelectorAll<HTMLElement>('[data-parallax]').forEach(parallax);
  root.querySelectorAll<HTMLElement>('[data-counter]').forEach(counter);
}

/** Play everything marked data-intro. The lifecycle calls this once per page enter. */
export function playIntros() {
  const list = intros.splice(0, intros.length);
  list.forEach((fn) => fn());
}

/** Revert text splits (the gsap.context reverts the tweens). */
export function revertReveals() {
  intros.length = 0;
  splitHandles.splice(0).forEach((s) => s.revert());
}

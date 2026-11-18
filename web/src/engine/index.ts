import gsap from 'gsap';
import { ScrollTrigger } from 'gsap/ScrollTrigger';
import { SplitText } from 'gsap/SplitText';
import { Flip } from 'gsap/Flip';
import { initScroll, scrollTop, startScroll, stopScroll } from './scroll';
import { initReveals, playIntros, revertReveals } from './reveal';
import { runLoader } from './loader';
import { ensureCurtain, enterTransition, leaveTransition } from './transition';
import { initInteractions, disposeInteractions } from './interactions';
import { motionOn } from './env';

gsap.registerPlugin(ScrollTrigger, SplitText, Flip);

/**
 * Lifecycle core. One clock (gsap.ticker drives Lenis and ScrollTrigger).
 *
 *   boot()    first mount: scroll, curtain, page effects, loader, intro
 *   leave()   before navigation: curtain in
 *   cleanup() revert every page effect
 *   enter()   after the new page mounted: page effects, curtain out, intro
 *   onPage()  a page registers its root and an optional setup function;
 *             setups run inside a gsap.context so cleanup() reverts them.
 */

export type PageSetup = (ctx: gsap.Context) => void | (() => void);
export type Handoff = (readout: HTMLElement) => Promise<void> | void;

interface Pending {
  root: HTMLElement;
  setup?: PageSetup;
}

let ctx: gsap.Context | null = null;
let booted = false;
let mounted = false;
let pending: Pending[] = [];
let disposers: Array<() => void> = [];
let handoff: Handoff | null = null;

const nextTick = () => new Promise<void>((r) => gsap.delayedCall(0, () => r()));

export function onPage(root: HTMLElement, setup?: PageSetup) {
  pending.push({ root, setup });
  // Late registration on a page that already entered: run it now.
  if (booted && mounted && ctx) mountPending();
}

/** The home page registers how the loader readout should land in the hero. */
export function setHandoff(fn: Handoff | null) {
  handoff = fn;
}

function mountPending() {
  if (!ctx) ctx = gsap.context(() => {});
  const list = pending.splice(0, pending.length);
  ctx.add(() => {
    for (const p of list) {
      initReveals(p.root);
      initInteractions(p.root);
      const d = p.setup?.(ctx!);
      if (typeof d === 'function') disposers.push(d);
    }
  });
}

function mountPage() {
  ctx = gsap.context(() => {});
  mountPending();
  mounted = true;
  ScrollTrigger.refresh();
}

export async function boot() {
  if (booted) return;
  booted = true;
  initScroll();
  ensureCurtain();
  if (motionOn()) stopScroll();

  // Fonts first so line splits measure correctly.
  if ('fonts' in document) {
    await document.fonts.ready;
  }
  mountPage();

  await runLoader({
    handoff: (el) => {
      startScroll();
      playIntros();
      return handoff?.(el);
    },
  });
  startScroll();
  if (!motionOn()) playIntros();
  ScrollTrigger.refresh();
}

export async function leave() {
  stopScroll();
  await leaveTransition();
}

export function cleanup() {
  mounted = false;
  disposers.splice(0).forEach((d) => d());
  disposeInteractions();
  revertReveals();
  ctx?.revert();
  ctx = null;
  pending = [];
  handoff = null;
}

export async function enter() {
  await nextTick();
  scrollTop(true);
  mountPage();
  const t = enterTransition();
  gsap.delayedCall(0.25, playIntros);
  await t;
  startScroll();
  ScrollTrigger.refresh();
}

export { gsap, ScrollTrigger, SplitText, Flip };

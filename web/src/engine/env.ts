export const prefersReducedMotion = () =>
  typeof matchMedia !== 'undefined' && matchMedia('(prefers-reduced-motion: reduce)').matches;
export const isTouch = () =>
  typeof matchMedia !== 'undefined' && matchMedia('(hover: none), (pointer: coarse)').matches;
export const isMobile = () =>
  typeof matchMedia !== 'undefined' && matchMedia('(max-width: 767px)').matches;

/** True when the document carries the motion gate (set pre-paint in index.html). */
export const motionOn = () =>
  typeof document !== 'undefined' && document.documentElement.classList.contains('motion');

export const ease = {
  out: 'expo.out',
  inOut: 'expo.inOut',
  soft: 'power3.out',
  spring: 'back.out(1.6)',
} as const;

/** Duration scale: big things move slower than small things. */
export const dur = {
  xs: 0.35,
  s: 0.6,
  m: 0.9,
  l: 1.2,
  xl: 1.6,
} as const;

import { createEffect, on, onMount } from 'solid-js';
import { useBeforeLeave, useLocation } from '@solidjs/router';
import { boot, cleanup, enter, leave } from './index';

/**
 * SolidJS adapter for the motion engine.
 *
 * Call once in the router root. It boots the engine on first mount,
 * intercepts route changes through useBeforeLeave (leave → cleanup → navigate)
 * and runs enter() once the new location has rendered. Hash and search
 * changes on the same path do not trigger a transition.
 */
export function useMotionRouter() {
  const location = useLocation();
  let lastPath = location.pathname;
  let navigating = false;

  useBeforeLeave((e) => {
    if (e.defaultPrevented) return;
    const to = typeof e.to === 'string' ? e.to : String(e.to);
    const toPath = to.split('#')[0].split('?')[0] || '/';
    if (toPath === e.from.pathname) return;
    e.preventDefault();
    if (navigating) return;
    navigating = true;
    leave().then(() => {
      cleanup();
      e.retry(true);
    });
  });

  createEffect(
    on(
      () => location.pathname,
      (path) => {
        if (path === lastPath) return;
        lastPath = path;
        navigating = false;
        enter();
      },
      { defer: true },
    ),
  );

  onMount(() => {
    boot();
  });
}

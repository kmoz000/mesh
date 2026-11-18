import { createSignal } from 'solid-js';

export type Theme = 'light' | 'dark';

const KEY = 'wmesh-theme';

function systemTheme(): Theme {
  return typeof matchMedia !== 'undefined' && matchMedia('(prefers-color-scheme: dark)').matches
    ? 'dark'
    : 'light';
}

function stored(): Theme | null {
  try {
    const v = localStorage.getItem(KEY);
    return v === 'light' || v === 'dark' ? v : null;
  } catch {
    return null;
  }
}

/** The effective theme (stored choice, else the system). */
export function currentTheme(): Theme {
  const attr = document.documentElement.getAttribute('data-theme');
  if (attr === 'light' || attr === 'dark') return attr;
  return systemTheme();
}

const [theme, setThemeSignal] = createSignal<Theme>(
  typeof document !== 'undefined' ? currentTheme() : 'light',
);

export { theme };

export function setTheme(next: Theme) {
  document.documentElement.setAttribute('data-theme', next);
  try {
    localStorage.setItem(KEY, next);
  } catch {
    /* ignore */
  }
  setThemeSignal(next);
  document.dispatchEvent(new CustomEvent('themechange', { detail: next }));
}

export function toggleTheme() {
  setTheme(theme() === 'dark' ? 'light' : 'dark');
}

if (typeof matchMedia !== 'undefined') {
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
    if (!stored()) {
      setThemeSignal(systemTheme());
      document.dispatchEvent(new CustomEvent('themechange', { detail: systemTheme() }));
    }
  });
}

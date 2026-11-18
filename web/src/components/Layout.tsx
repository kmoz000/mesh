import { createSignal, onMount, type ParentProps } from "solid-js";
import { isServer } from "solid-js/web";
import { Sidebar } from "./Sidebar";

export function Layout(props: ParentProps) {
  const [sidebarOpen, setSidebarOpen] = createSignal(false);
  const [theme, setTheme] = createSignal<"dark" | "light">("dark");

  onMount(() => {
    try {
      const stored = localStorage.getItem("wmesh-theme");
      if (stored === "light" || stored === "dark") {
        setTheme(stored);
        document.documentElement.setAttribute("data-theme", stored);
      } else {
        document.documentElement.setAttribute("data-theme", "dark");
      }
    } catch {
      document.documentElement.setAttribute("data-theme", "dark");
    }
  });

  const toggleTheme = () => {
    const next = theme() === "dark" ? "light" : "dark";
    setTheme(next);
    document.documentElement.setAttribute("data-theme", next);
    try { localStorage.setItem("wmesh-theme", next); } catch {}
  };

  return (
    <div class="layout">
      <header class="topbar">
        <button
          class="menu-toggle"
          onClick={() => setSidebarOpen(!sidebarOpen())}
          aria-label="Toggle navigation"
        >
          <svg width="20" height="20" viewBox="0 0 20 20" fill="none">
            <path d="M3 5h14M3 10h14M3 15h14" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
          </svg>
        </button>
        <a href="/" class="topbar-brand">
          <span class="topbar-logo">wmesh</span>
          <span class="topbar-sep">/</span>
          <span class="topbar-sub">docs</span>
        </a>
        <div class="topbar-spacer" />
        <button class="theme-toggle" onClick={toggleTheme} aria-label="Toggle theme" title={`Switch to ${theme() === "dark" ? "light" : "dark"} mode`}>
          {theme() === "dark" ? (
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <circle cx="12" cy="12" r="5" />
              <path d="M12 1v2M12 21v2M4.22 4.22l1.42 1.42M18.36 18.36l1.42 1.42M1 12h2M21 12h2M4.22 19.78l1.42-1.42M18.36 5.64l1.42-1.42" />
            </svg>
          ) : (
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
            </svg>
          )}
        </button>
      </header>
      <div class="layout-body">
        <aside class={`sidebar ${sidebarOpen() ? "sidebar--open" : ""}`}>
          <div class="sidebar-backdrop" onClick={() => setSidebarOpen(false)} />
          <div class="sidebar-inner">
            <Sidebar onNavigate={() => setSidebarOpen(false)} />
          </div>
        </aside>
        <main class="content">
          {props.children}
        </main>
      </div>
    </div>
  );
}

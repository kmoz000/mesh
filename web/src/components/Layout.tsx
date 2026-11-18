import { createSignal, type ParentProps } from 'solid-js';
import { A, useLocation } from '@solidjs/router';
import { theme, toggleTheme } from '../lib/theme';

function Roll(props: { text: string; href: string; onClick?: () => void }) {
  return (
    <A href={props.href} class="header__nav-link roll" onClick={props.onClick}>
      <span>{props.text}</span>
      <span>{props.text}</span>
    </A>
  );
}

export function Layout(props: ParentProps) {
  const [navOpen, setNavOpen] = createSignal(false);
  const location = useLocation();
  const isHome = () => location.pathname === '/';

  return (
    <>
      <header class="header">
        <A href="/" class="header__wordmark">
          <span class="header__logo">W</span>
          WantasticMesh
        </A>

        <nav class={`header__nav ${navOpen() ? 'is-open' : ''}`}>
          <Roll text="Docs" href="/docs/documentation" onClick={() => setNavOpen(false)} />
          <Roll text="Paper" href="/docs/papers/wantasticmesh-t2-technical-paper" onClick={() => setNavOpen(false)} />
          <Roll text="Install" href="/install" onClick={() => setNavOpen(false)} />
          <a
            href="/WantasticMesh-T2-Technical-Paper.pdf"
            class="header__nav-link"
            target="_blank"
            rel="noopener"
          >
            PDF
          </a>
          <button class="theme-toggle" onClick={toggleTheme} aria-label="Toggle theme">
            {theme() === 'dark' ? (
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <circle cx="12" cy="12" r="5" />
                <path d="M12 1v2M12 21v2M4.22 4.22l1.42 1.42M18.36 18.36l1.42 1.42M1 12h2M21 12h2M4.22 19.78l1.42-1.42M18.36 5.64l1.42-1.42" />
              </svg>
            ) : (
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                <path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z" />
              </svg>
            )}
          </button>
        </nav>

        <button
          class="header__menu-btn"
          onClick={() => setNavOpen(!navOpen())}
          aria-label="Toggle navigation"
        >
          <svg width="20" height="20" viewBox="0 0 20 20" fill="none">
            <path d="M3 5h14M3 10h14M3 15h14" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" />
          </svg>
        </button>
      </header>

      <main id="main" tabIndex={-1}>
        {props.children}
      </main>

      <footer class="footer">
        <div class="footer__inner">
          <div class="footer__brand" data-reveal="up">
            <div class="footer__wordmark">WantasticMesh</div>
            <p class="footer__tagline">Self-healing Wi-Fi mesh for Qualcomm routers</p>
          </div>
          <div class="footer__grid">
            <div>
              <h4 class="footer__col-title">Product</h4>
              <A href="/docs/documentation" class="footer__link">Documentation</A>
              <A href="/docs/features" class="footer__link">Features</A>
              <A href="/install" class="footer__link">Install</A>
              <A href="/docs/releases" class="footer__link">Releases</A>
            </div>
            <div>
              <h4 class="footer__col-title">Technical</h4>
              <A href="/docs/wifi7" class="footer__link">Wi-Fi 7</A>
              <A href="/docs/custom-kernel-stack" class="footer__link">Kernel Stack</A>
              <A href="/docs/security" class="footer__link">Security</A>
            </div>
            <div>
              <h4 class="footer__col-title">Research</h4>
              <A href="/docs/papers/wantasticmesh-t2-technical-paper" class="footer__link">T2 Technical Paper</A>
              <a href="/WantasticMesh-T2-Technical-Paper.pdf" class="footer__link" target="_blank" rel="noopener">Download PDF</a>
            </div>
          </div>
          <div class="footer__meta">
            <span>GPL-3.0</span>
            <span>WantasticMesh {new Date().getFullYear()}</span>
          </div>
        </div>
      </footer>
    </>
  );
}

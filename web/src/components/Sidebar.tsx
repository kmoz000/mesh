import { A, useLocation } from '@solidjs/router';
import { For, Show } from 'solid-js';
import { docsByCategory } from '../docs';
import { Search } from './Search';

const DISPLAY_TITLES: Record<string, string> = {
  'documentation': 'Overview',
  'features': 'Feature Matrix',
  'design': 'Design',
  'security': 'Security Model',
  'releases': 'Releases',
  'wifi7': 'Wi-Fi 7',
  'custom-kernel-stack': 'Kernel Stack',
  'readme': 'Publications',
  'wantasticmesh-t2-technical-paper': 'T2 Technical Paper',
};

const HIDDEN_SLUGS = new Set([
  'easymesh-removal-plan',
  'nn-implementation-plan',
  'ptmp-airtime-paper',
]);

function displayTitle(slug: string, title: string): string {
  return DISPLAY_TITLES[slug] || title;
}

export function Sidebar(props: { onNavigate?: () => void }) {
  const location = useLocation();
  const docs = docsByCategory('docs').filter(d => !HIDDEN_SLUGS.has(d.slug));
  const papers = docsByCategory('papers');

  const isActive = (href: string) => location.pathname === href;

  return (
    <nav class="sidebar-nav" aria-label="Documentation">
      <Search onNavigate={props.onNavigate} />

      <div class="nav-section">
        <h3 class="nav-heading">Documentation</h3>
        <ul class="nav-list">
          <For each={docs}>
            {(doc) => (
              <li>
                <A
                  href={`/docs/${doc.slug}`}
                  class={`nav-link ${isActive(`/docs/${doc.slug}`) ? 'nav-link--active' : ''}`}
                  onClick={props.onNavigate}
                >
                  {displayTitle(doc.slug, doc.title)}
                </A>
              </li>
            )}
          </For>
        </ul>
      </div>

      <Show when={papers.length > 0}>
        <div class="nav-section">
          <h3 class="nav-heading">Papers</h3>
          <ul class="nav-list">
            <For each={papers}>
              {(doc) => (
                <li>
                  <A
                    href={`/docs/papers/${doc.slug}`}
                    class={`nav-link ${isActive(`/docs/papers/${doc.slug}`) ? 'nav-link--active' : ''}`}
                    onClick={props.onNavigate}
                  >
                    {displayTitle(doc.slug, doc.title)}
                  </A>
                </li>
              )}
            </For>
            <li>
              <a
                href="/WantasticMesh-T2-Technical-Paper.pdf"
                class="nav-link"
                target="_blank"
                rel="noopener"
                onClick={props.onNavigate}
              >
                Download PDF
                <svg class="external-icon" width="12" height="12" viewBox="0 0 12 12" fill="none">
                  <path d="M6 1v8M2 6l4 4 4-4" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" />
                </svg>
              </a>
            </li>
          </ul>
        </div>
      </Show>

      <div class="nav-section">
        <h3 class="nav-heading">Resources</h3>
        <ul class="nav-list">
          <li>
            <A
              href="/install"
              class={`nav-link ${isActive('/install') ? 'nav-link--active' : ''}`}
              onClick={props.onNavigate}
            >
              Install
            </A>
          </li>
        </ul>
      </div>
    </nav>
  );
}

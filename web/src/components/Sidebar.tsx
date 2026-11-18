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
  const docs = () => docsByCategory('docs').filter(d => !HIDDEN_SLUGS.has(d.slug));
  const papers = () => docsByCategory('papers');

  const isActive = (href: string) => location.pathname === href;

  return (
    <nav aria-label="Documentation">
      <Search onNavigate={props.onNavigate} />

      <div class="doc-sidebar__section">
        <h3 class="doc-sidebar__heading">Documentation</h3>
        <For each={docs()}>
          {(doc) => (
            <A
              href={`/docs/${doc.slug}`}
              class="doc-sidebar__link"
              aria-current={isActive(`/docs/${doc.slug}`) ? 'page' : undefined}
              onClick={props.onNavigate}
            >
              {displayTitle(doc.slug, doc.title)}
            </A>
          )}
        </For>
      </div>

      <Show when={papers().length > 0}>
        <div class="doc-sidebar__section">
          <h3 class="doc-sidebar__heading">Papers</h3>
          <For each={papers()}>
            {(doc) => (
              <A
                href={`/docs/papers/${doc.slug}`}
                class="doc-sidebar__link"
                aria-current={isActive(`/docs/papers/${doc.slug}`) ? 'page' : undefined}
                onClick={props.onNavigate}
              >
                {displayTitle(doc.slug, doc.title)}
              </A>
            )}
          </For>
          <a
            href="/WantasticMesh-T2-Technical-Paper.pdf"
            class="doc-sidebar__link doc-sidebar__link--pdf"
            target="_blank"
            rel="noopener"
            onClick={props.onNavigate}
          >
            <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" style={{ 'vertical-align': '-2px', 'margin-right': '0.4em' }}>
              <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M7 10l5 5 5-5M12 15V3" />
            </svg>
            Download PDF
          </a>
        </div>
      </Show>

      <div class="doc-sidebar__section">
        <h3 class="doc-sidebar__heading">Resources</h3>
        <A
          href="/install"
          class="doc-sidebar__link"
          aria-current={isActive('/install') ? 'page' : undefined}
          onClick={props.onNavigate}
        >
          Install
        </A>
      </div>
    </nav>
  );
}

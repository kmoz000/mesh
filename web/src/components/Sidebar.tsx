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
  'ptmp-airtime-paper': 'PTMP Airtime',
  'custom-kernel-stack': 'Kernel Stack',
  'easymesh-removal-plan': 'EasyMesh Removal',
  'nn-implementation-plan': 'Neural Network Plan',
  'readme': 'Publications',
  'wantasticmesh-t2-technical-paper': 'T2 Technical Paper',
};

function displayTitle(slug: string, title: string): string {
  return DISPLAY_TITLES[slug] || title;
}

export function Sidebar(props: { onNavigate?: () => void }) {
  const location = useLocation();
  const docs = docsByCategory('docs');
  const papers = docsByCategory('papers');

  const isActive = (href: string) => location.pathname === href;

  return (
    <nav aria-label="Documentation">
      <Search onNavigate={props.onNavigate} />

      <div class="doc-sidebar__section">
        <h3 class="doc-sidebar__heading">Documentation</h3>
        <For each={docs}>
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

      <Show when={papers.length > 0}>
        <div class="doc-sidebar__section">
          <h3 class="doc-sidebar__heading">Papers</h3>
          <For each={papers}>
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

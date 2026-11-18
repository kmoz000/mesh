import { createEffect, Show, For, onMount } from 'solid-js';
import { useParams, useLocation, A } from '@solidjs/router';
import { getDoc, type DocEntry, type TocEntry } from '../docs';
import { onPage } from '../engine/index';
import { Sidebar } from './Sidebar';

export function DocPage() {
  const params = useParams<{ slug: string }>();
  const location = useLocation();
  let contentRef: HTMLDivElement | undefined;
  let pageRef: HTMLDivElement | undefined;

  const category = () =>
    location.pathname.includes('/papers/') ? 'papers' : 'docs';

  const doc = (): DocEntry | undefined =>
    getDoc(params.slug, category());

  createEffect(() => {
    const d = doc();
    if (!d || !contentRef) return;

    requestAnimationFrame(() => {
      const pres = contentRef!.querySelectorAll('pre');
      pres.forEach((pre) => {
        if (pre.parentElement?.classList.contains('code-block')) return;

        const wrapper = document.createElement('div');
        wrapper.className = 'code-block';

        const btn = document.createElement('button');
        btn.className = 'code-block__copy';
        btn.textContent = 'Copy';
        btn.addEventListener('click', () => {
          const code = pre.querySelector('code');
          if (code) {
            navigator.clipboard.writeText(code.textContent || '').then(() => {
              btn.textContent = 'Copied!';
              setTimeout(() => (btn.textContent = 'Copy'), 2000);
            });
          }
        });

        pre.parentNode!.insertBefore(wrapper, pre);
        wrapper.appendChild(btn);
        wrapper.appendChild(pre);
      });
    });
  });

  createEffect(() => {
    const hash = location.hash;
    if (hash) {
      requestAnimationFrame(() => {
        const el = document.getElementById(hash.slice(1));
        if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' });
      });
    }
  });

  onMount(() => {
    if (pageRef) {
      onPage(pageRef);
    }
  });

  return (
    <Show
      when={doc()}
      fallback={
        <div class="doc-layout">
          <div class="doc-content">
            <h1>Page not found</h1>
            <p>The document <code>{params.slug}</code> does not exist.</p>
            <A href="/">Back to home</A>
          </div>
        </div>
      }
    >
      {(d) => (
        <div class="doc-layout" ref={pageRef}>
          <aside class="doc-sidebar">
            <Sidebar />
            <Show when={d().toc.length > 2}>
              <nav class="doc-toc" aria-label="On this page">
                <For each={d().toc.filter((t: TocEntry) => t.level >= 2 && t.level <= 3)}>
                  {(entry: TocEntry) => (
                    <a
                      href={`#${entry.id}`}
                      class={`doc-toc__link doc-toc__link--${entry.level}`}
                    >
                      {entry.text}
                    </a>
                  )}
                </For>
              </nav>
            </Show>
          </aside>
          <article class="doc-content" ref={contentRef} innerHTML={d().html} />
        </div>
      )}
    </Show>
  );
}

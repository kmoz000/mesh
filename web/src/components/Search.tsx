import { createSignal, For, Show } from 'solid-js';
import { A } from '@solidjs/router';
import { searchDocs, type DocEntry } from '../docs';

export function Search(props: { onNavigate?: () => void }) {
  const [query, setQuery] = createSignal('');
  const [results, setResults] = createSignal<DocEntry[]>([]);
  const [focused, setFocused] = createSignal(false);

  const handleInput = (value: string) => {
    setQuery(value);
    setResults(searchDocs(value));
  };

  const handleSelect = () => {
    setQuery('');
    setResults([]);
    setFocused(false);
    props.onNavigate?.();
  };

  const docHref = (doc: DocEntry) =>
    doc.category === 'papers' ? `/docs/papers/${doc.slug}` : `/docs/${doc.slug}`;

  return (
    <div class="search">
      <div class="search-input-wrap">
        <svg class="search-icon" width="16" height="16" viewBox="0 0 16 16" fill="none">
          <circle cx="6.5" cy="6.5" r="5" stroke="currentColor" stroke-width="1.3" />
          <path d="M10.5 10.5L15 15" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" />
        </svg>
        <input
          type="text"
          class="search-input"
          placeholder="Search docs..."
          value={query()}
          onInput={(e) => handleInput(e.currentTarget.value)}
          onFocus={() => setFocused(true)}
          onBlur={() => setTimeout(() => setFocused(false), 200)}
        />
      </div>
      <Show when={focused() && results().length > 0}>
        <ul class="search-results">
          <For each={results().slice(0, 8)}>
            {(doc) => (
              <li>
                <A href={docHref(doc)} class="search-result" onClick={handleSelect}>
                  <span class="search-result-title">{doc.title}</span>
                  <span class="search-result-cat">{doc.category}</span>
                </A>
              </li>
            )}
          </For>
        </ul>
      </Show>
    </div>
  );
}

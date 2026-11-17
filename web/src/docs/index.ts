import allDocs from 'virtual:docs';
import type { DocEntry, TocEntry } from './types';

export type { DocEntry, TocEntry };
export { allDocs };

/** All docs sorted by category then order */
export function docsByCategory(category: 'docs' | 'papers'): DocEntry[] {
  return allDocs
    .filter((d) => d.category === category)
    .sort((a, b) => a.order - b.order);
}

/** Look up a single doc by slug (and optionally category) */
export function getDoc(slug: string, category?: string): DocEntry | undefined {
  return allDocs.find(
    (d) => d.slug === slug && (!category || d.category === category),
  );
}

/** Simple text search across titles and content */
export function searchDocs(query: string): DocEntry[] {
  if (query.length < 2) return [];
  const lower = query.toLowerCase();
  return allDocs.filter(
    (d) =>
      d.title.toLowerCase().includes(lower) ||
      d.plainText.toLowerCase().includes(lower),
  );
}

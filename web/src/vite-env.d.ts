/// <reference types="vite/client" />

declare module 'virtual:docs' {
  interface TocEntry {
    level: number;
    text: string;
    id: string;
  }

  interface DocEntry {
    slug: string;
    title: string;
    category: 'docs' | 'papers';
    order: number;
    html: string;
    plainText: string;
    toc: TocEntry[];
  }

  const docs: DocEntry[];
  export default docs;
}

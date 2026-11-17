export interface TocEntry {
  level: number;
  text: string;
  id: string;
}

export interface DocEntry {
  slug: string;
  title: string;
  category: 'docs' | 'papers';
  order: number;
  html: string;
  plainText: string;
  toc: TocEntry[];
}

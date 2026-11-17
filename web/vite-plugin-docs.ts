import type { Plugin } from 'vite';
import fs from 'node:fs';
import path from 'node:path';
import { marked } from 'marked';
import { markedHighlight } from 'marked-highlight';
import hljs from 'highlight.js/lib/core';
import go from 'highlight.js/lib/languages/go';
import bash from 'highlight.js/lib/languages/bash';
import c from 'highlight.js/lib/languages/c';
import json from 'highlight.js/lib/languages/json';
import yaml from 'highlight.js/lib/languages/yaml';
import makefile from 'highlight.js/lib/languages/makefile';
import python from 'highlight.js/lib/languages/python';
import ini from 'highlight.js/lib/languages/ini';

hljs.registerLanguage('go', go);
hljs.registerLanguage('bash', bash);
hljs.registerLanguage('sh', bash);
hljs.registerLanguage('shell', bash);
hljs.registerLanguage('c', c);
hljs.registerLanguage('json', json);
hljs.registerLanguage('yaml', yaml);
hljs.registerLanguage('yml', yaml);
hljs.registerLanguage('makefile', makefile);
hljs.registerLanguage('make', makefile);
hljs.registerLanguage('python', python);
hljs.registerLanguage('py', python);
hljs.registerLanguage('ini', ini);
hljs.registerLanguage('toml', ini);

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

// Sidebar order per slug
const ORDER: Record<string, number> = {
  'documentation': 0,
  'features': 1,
  'design': 2,
  'security': 3,
  'releases': 4,
  'wifi7': 5,
  'ptmp-airtime-paper': 6,
  'custom-kernel-stack': 7,
  'easymesh-removal-plan': 8,
  'nn-implementation-plan': 9,
  'readme': 0,
  'wantasticmesh-t2-technical-paper': 1,
};

function slugify(text: string): string {
  return text
    .toLowerCase()
    .replace(/<[^>]*>/g, '')
    .replace(/&[^;]+;/g, '')
    .replace(/[^\w\s-]/g, '')
    .replace(/\s+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-|-$/g, '');
}

function stripHtml(html: string): string {
  return html
    .replace(/<[^>]*>/g, ' ')
    .replace(/&[a-z]+;/gi, ' ')
    .replace(/\s+/g, ' ')
    .trim();
}

/** Add id attributes to heading elements in rendered HTML */
function addHeadingIds(html: string): string {
  return html.replace(/<h([1-6])>([\s\S]*?)<\/h\1>/g, (_match, level, content) => {
    const plain = content.replace(/<[^>]*>/g, '').trim();
    const id = slugify(plain);
    return `<h${level} id="${id}">${content}</h${level}>`;
  });
}

/** Wrap <table> in a scrollable container */
function wrapTables(html: string): string {
  return html.replace(/<table>/g, '<div class="table-wrap"><table>')
    .replace(/<\/table>/g, '</table></div>');
}

/** Rewrite .md links to SPA routes, .pdf links to their .md counterparts */
function rewriteDocLinks(html: string, category: 'docs' | 'papers'): string {
  return html.replace(/href="([^"]*?)"/g, (_match, href: string) => {
    // Skip external links and anchors
    if (href.startsWith('http') || href.startsWith('#') || href.startsWith('mailto:')) {
      return `href="${href}"`;
    }
    // Convert .pdf references to .md route
    if (href.endsWith('.pdf')) {
      const mdHref = href.replace(/\.pdf$/, '');
      const slug = path.basename(mdHref).toLowerCase();
      if (href.includes('papers/') || category === 'papers') {
        return `href="/docs/papers/${slug}"`;
      }
      return `href="/docs/${slug}"`;
    }
    // Convert .md references to SPA routes
    if (href.endsWith('.md') || href.includes('.md#')) {
      const [filePart, anchor] = href.split('#');
      const clean = filePart.replace(/\.md$/, '');
      let slug = path.basename(clean).toLowerCase();
      const fragment = anchor ? `#${anchor}` : '';
      if (href.includes('papers/') || category === 'papers') {
        // papers linking to other papers
        if (clean.startsWith('../')) {
          slug = path.basename(clean).toLowerCase();
          return `href="/docs/${slug}${fragment}"`;
        }
        return `href="/docs/papers/${slug}${fragment}"`;
      }
      if (clean.startsWith('papers/')) {
        return `href="/docs/papers/${slug}${fragment}"`;
      }
      return `href="/docs/${slug}${fragment}"`;
    }
    return `href="${href}"`;
  });
}

function collectDocs(docsDir: string): DocEntry[] {
  // Set up marked with highlight.js
  marked.use(
    markedHighlight({
      langPrefix: 'hljs language-',
      highlight(code: string, lang: string) {
        if (lang && hljs.getLanguage(lang)) {
          try {
            return hljs.highlight(code, { language: lang }).value;
          } catch {
            // fall through
          }
        }
        return code;
      },
    })
  );

  const entries: DocEntry[] = [];

  function processFile(filePath: string, category: 'docs' | 'papers') {
    const raw = fs.readFileSync(filePath, 'utf-8');
    const filename = path.basename(filePath, '.md');
    const slug = filename.toLowerCase();

    // Extract headings for TOC (from raw markdown)
    const toc: TocEntry[] = [];
    const headingRe = /^(#{1,6})\s+(.+)$/gm;
    let m: RegExpExecArray | null;
    while ((m = headingRe.exec(raw)) !== null) {
      const level = m[1].length;
      const text = m[2]
        .replace(/\*\*/g, '')
        .replace(/`/g, '')
        .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
        .trim();
      toc.push({ level, text, id: slugify(text) });
    }

    // Title from first H1
    const titleMatch = raw.match(/^#\s+(.+)$/m);
    const title = titleMatch
      ? titleMatch[1].replace(/\*\*/g, '').replace(/`/g, '').trim()
      : filename;

    // Render markdown to HTML
    let html = marked.parse(raw) as string;
    html = addHeadingIds(html);
    html = wrapTables(html);
    html = rewriteDocLinks(html, category);

    // Plain text for search (truncated)
    const plainText = stripHtml(html).substring(0, 5000);

    entries.push({
      slug,
      title,
      category,
      order: ORDER[slug] ?? 99,
      html,
      plainText,
      toc,
    });
  }

  // Top-level docs
  const topFiles = fs.readdirSync(docsDir)
    .filter(f => f.endsWith('.md'))
    .sort();
  for (const f of topFiles) {
    processFile(path.join(docsDir, f), 'docs');
  }

  // Papers sub-directory
  const papersDir = path.join(docsDir, 'papers');
  if (fs.existsSync(papersDir)) {
    const paperFiles = fs.readdirSync(papersDir)
      .filter(f => f.endsWith('.md'))
      .sort();
    for (const f of paperFiles) {
      processFile(path.join(papersDir, f), 'papers');
    }
  }

  return entries;
}

export function docsPlugin(opts: { docsDir: string }): Plugin {
  const VIRTUAL = 'virtual:docs';
  const RESOLVED = '\0' + VIRTUAL;

  return {
    name: 'vite-plugin-docs',
    resolveId(id) {
      if (id === VIRTUAL) return RESOLVED;
    },
    load(id) {
      if (id === RESOLVED) {
        const docs = collectDocs(opts.docsDir);
        return `export default ${JSON.stringify(docs)};`;
      }
    },
  };
}

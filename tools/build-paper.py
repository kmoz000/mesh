#!/usr/bin/env python3
"""Typeset the WantasticMesh paper: Markdown source -> two-column PDF.

The source is docs/papers/WantasticMesh-T2-Technical-Paper.md. It is laid out
as a conference-style research paper (title block, abstract, numbered
sections, numbered figures and tables, references) and printed to PDF by a
headless Chrome or Chromium. No Python packages are needed.

Usage: tools/build-paper.py [--html-only]
Set CHROME to the browser binary if it is not found automatically.
"""
import html, os, re, shutil, subprocess, sys, tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SRC = ROOT / "docs/papers/WantasticMesh-T2-Technical-Paper.md"
PDF = SRC.with_suffix(".pdf")

CSS = """
@page { size: letter; margin: 0.9in 0.72in 0.95in;
        @bottom-center { content: counter(page); font: 9pt "Times New Roman", Times, serif; } }
* { box-sizing: border-box; }
html { font: 9.6pt/1.24 "Times New Roman", "Nimbus Roman", Times, serif; color: #000; }
body { margin: 0; text-align: justify; hyphens: auto; -webkit-hyphens: auto; }
header.title { text-align: center; margin: 0 0 16pt; }
header.title h1 { font-size: 17.5pt; line-height: 1.16; font-weight: bold; margin: 0 0 9pt; hyphens: none; }
header.title p { margin: 0; font-size: 10.5pt; line-height: 1.35; }
header.title p.note { font-size: 8.6pt; font-style: italic; margin-top: 4pt; }
main { column-count: 2; column-gap: 0.33in; }
h2 { font-size: 11.5pt; margin: 11pt 0 4pt; break-after: avoid; text-align: left; hyphens: none; }
h3 { font-size: 10pt; margin: 8pt 0 3pt; break-after: avoid; text-align: left; hyphens: none; }
h2:first-child { margin-top: 0; }
p { margin: 0; text-indent: 1em; orphans: 2; widows: 2; }
h2 + p, h3 + p, figure + p, table + p, ul + p, ol + p, pre + p, .abstract p { text-indent: 0; }
.abstract { margin-bottom: 8pt; }
.abstract h2 { text-align: center; font-size: 11pt; }
ul, ol { margin: 3pt 0 3pt; padding-left: 1.5em; }
li { margin: 1pt 0; }
code { font: 8.2pt/1.2 "Courier New", Courier, monospace; hyphens: none; }
pre { font: 7.6pt/1.25 "Courier New", Courier, monospace; margin: 5pt 0; text-align: left; white-space: pre-wrap; break-inside: avoid; }
a { color: inherit; text-decoration: none; }
figure { margin: 8pt 0 9pt; break-inside: avoid; text-align: center; }
figure.wide { column-span: all; margin: 10pt 0 12pt; }
figure svg { max-width: 100%; height: auto; }
figcaption, caption { font-size: 8.8pt; line-height: 1.22; text-align: justify; margin-top: 5pt; hyphens: auto; }
caption { caption-side: top; margin: 0 0 4pt; }
figcaption b, caption b { font-weight: bold; }
table { border-collapse: collapse; width: 100%; margin: 8pt 0 9pt; font-size: 8.4pt; line-height: 1.2;
        break-inside: avoid; text-align: left; hyphens: none; }
table.wide { column-span: all; }
thead th { border-top: 0.9pt solid #000; border-bottom: 0.5pt solid #000; font-weight: bold; }
tbody tr:last-child td { border-bottom: 0.9pt solid #000; }
th, td { padding: 2.2pt 4pt 2.2pt 0; vertical-align: top; }
td.r, th.r { text-align: right; padding-right: 6pt; white-space: nowrap; }
.refs { font-size: 8.6pt; line-height: 1.2; }
.refs p { text-indent: -1.9em; padding-left: 1.9em; margin: 0 0 2.2pt; text-align: left; hyphens: none; }
svg text { font-family: Helvetica, Arial, sans-serif; }
"""


def inline(t):
    """Inline Markdown: code, bold, italic, links. Raw HTML passes through."""
    parts = re.split(r"(`[^`]+`)", t)
    out = []
    for p in parts:
        if p.startswith("`") and p.endswith("`") and len(p) > 1:
            out.append("<code>" + html.escape(p[1:-1]) + "</code>")
            continue
        p = re.sub(r"\[([^\]]+)\]\(([^)]+)\)", r'<a href="\2">\1</a>', p)
        p = re.sub(r"\*\*([^*]+)\*\*", r"<b>\1</b>", p)
        p = re.sub(r"(?<![\w*])\*([^*]+)\*(?![\w*])", r"<i>\1</i>", p)
        out.append(p)
    return "".join(out)


def table(lines, caption, wide):
    rows = [[c.strip() for c in l.strip().strip("|").split("|")] for l in lines]
    align = ["r" if a.endswith(":") else "" for a in rows[1]]
    cell = lambda tag, c, i: f'<{tag}{" class=r" if align[i] else ""}>{inline(c)}</{tag}>'
    head = "".join(cell("th", c, i) for i, c in enumerate(rows[0]))
    body = "".join("<tr>" + "".join(cell("td", c, i) for i, c in enumerate(r)) + "</tr>" for r in rows[2:])
    cap = f"<caption>{inline(caption)}</caption>" if caption else ""
    return f'<table{" class=wide" if wide else ""}>{cap}<thead><tr>{head}</tr></thead><tbody>{body}</tbody></table>'


def convert(md):
    """The Markdown subset the paper uses -> (title block, body HTML)."""
    lines = md.split("\n")
    title, front, out, i, in_refs = "", [], [], 0, False
    para, items, kind = [], [], None

    def flush():
        nonlocal para, items, kind
        if para:
            out.append("<p>" + inline(" ".join(para)) + "</p>")
            para = []
        if items:
            out.append(f"<{kind}>" + "".join(f"<li>{inline(x)}</li>" for x in items) + f"</{kind}>")
            items, kind = [], None

    while i < len(lines):
        l = lines[i]
        if l.startswith("# "):
            title = l[2:].strip()
            i += 1
            while i < len(lines) and not lines[i].startswith("## "):   # author block
                if lines[i].strip():
                    front.append(lines[i].strip())
                i += 1
            continue
        if l.startswith("## "):
            flush()
            name = l[3:].strip()
            if in_refs:
                out.append("</div>")
            in_refs = name == "References"
            if name == "Abstract":
                out.append('<div class="abstract"><h2>Abstract</h2>')
                i += 1
                while i < len(lines) and not lines[i].startswith("## "):
                    if lines[i].strip():
                        para.append(lines[i].strip())
                    elif para:
                        flush()
                    i += 1
                flush()
                out.append("</div>")
                continue
            out.append(f"<h2>{inline(name)}</h2>" + ('<div class="refs">' if in_refs else ""))
        elif l.startswith("### "):
            flush()
            out.append(f"<h3>{inline(l[4:].strip())}</h3>")
        elif l.startswith("```"):
            flush()
            i += 1
            code = []
            while not lines[i].startswith("```"):
                code.append(lines[i])
                i += 1
            out.append("<pre>" + html.escape("\n".join(code)) + "</pre>")
        elif l.startswith("<figure") or l.startswith("<svg"):
            flush()
            block = [l]
            end = "</figure>" if l.startswith("<figure") else "</svg>"
            while end not in lines[i]:
                i += 1
                block.append(lines[i])
            out.append("\n".join(block))
        elif l.startswith("|"):
            flush()
            rows = []
            while i < len(lines) and lines[i].startswith("|"):
                rows.append(lines[i])
                i += 1
            caption, wide = "", False
            while i < len(lines) and not lines[i].strip():
                i += 1
            if i < len(lines) and lines[i].startswith("*Table"):   # caption line under the table
                cap = lines[i].strip().strip("*")
                wide = cap.endswith("{wide}")
                cap = cap.replace("{wide}", "").strip()
                caption = re.sub(r"^(Table \d+\.)", r"<b>\1</b>", cap)
                i += 1
            out.append(table(rows, caption, wide))
            continue
        elif re.match(r"^(\d+\.|-) ", l):
            if para:
                flush()
            k = "ol" if l[0].isdigit() else "ul"
            if kind and kind != k:
                flush()
            kind = k
            items.append(re.sub(r"^(\d+\.|-) ", "", l).strip())
        elif l.startswith("  ") and items and l.strip():
            items[-1] += " " + l.strip()
        elif not l.strip():
            flush()
        elif in_refs:
            flush()
            out.append("<p>" + inline(l.strip()) + "</p>")
        else:
            para.append(l.strip())
        i += 1
    flush()
    if in_refs:
        out.append("</div>")
    head = f"<h1>{inline(title)}</h1>" + "".join(
        f'<p class="note">{inline(f[1:-1])}</p>' if f.startswith("*") and f.endswith("*") else f"<p>{inline(f)}</p>" for f in front)
    return title, head, "\n".join(out)


def chrome():
    cands = [os.environ.get("CHROME"), "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
             "/Applications/Chromium.app/Contents/MacOS/Chromium",
             shutil.which("chromium"), shutil.which("chromium-browser"), shutil.which("google-chrome")]
    for c in cands:
        if c and os.path.exists(c):
            return c
    sys.exit("build-paper: no Chrome or Chromium found; set CHROME=/path/to/browser")


def main():
    title, head, body = convert(SRC.read_text())
    doc = (f'<!doctype html><html lang="en"><head><meta charset="utf-8"><title>{html.escape(re.sub("<[^>]+>", "", title))}</title>'
           f'<base href="{SRC.parent.as_uri()}/">' f"<style>{CSS}</style></head><body><header class=\"title\">{head}</header><main>{body}</main></body></html>")
    if "--html-only" in sys.argv:
        out = SRC.with_suffix(".html")
        out.write_text(doc)
        print("wrote", out)
        return
    with tempfile.TemporaryDirectory() as tmp:
        page = Path(tmp) / "paper.html"
        page.write_text(doc)
        subprocess.run([chrome(), "--headless=new", "--disable-gpu", "--no-pdf-header-footer",
                        f"--user-data-dir={tmp}/profile", f"--print-to-pdf={PDF}", page.as_uri()],
                       check=True, capture_output=True, timeout=120)
    print("wrote", PDF)


if __name__ == "__main__":
    main()

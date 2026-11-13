# WantasticMesh technical publications

[Download the T2 architecture and validation paper](WantasticMesh-T2-Technical-Paper.pdf)

Revision 0.1 is an engineering draft: nine A4 pages with vector diagrams,
capability and acceptance tables, a Wi-Fi 7 qualification section, and a
reproducible benchmark plan. It uses WantasticMesh branding. It is not a
Qualcomm publication or a claim of vendor endorsement.

The source generator is `tools/build-paper.py`. It also writes a text edition.
To rebuild from the repository root using an isolated documentation environment:

```sh
python3 -m venv /tmp/wmesh-paper-env
/tmp/wmesh-paper-env/bin/pip install reportlab==5.1.0
/tmp/wmesh-paper-env/bin/python tools/build-paper.py
```

ReportLab is a documentation build dependency only. It is not added to the Go
module or router runtime. For pagination QA, render each PDF page and check text
bounds; inspect the architecture and benchmark tables visually. Update evidence
and revision identifiers before publishing measured results.

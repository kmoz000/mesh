# WantasticMesh technical publications

[WantasticMesh: A Challenge-Bound Control Plane for Fast Self-Healing Wi-Fi Mesh on Commodity Multi-Radio Routers (PDF)](WantasticMesh-T2-Technical-Paper.pdf)

Revision 0.3 is written as a research paper: abstract, related work, design,
implementation, evaluation, limitations and references, in a two-column
layout. It is independent work under WantasticMesh's name. It is not a
Qualcomm publication, and "MIT" in it refers to the software license only.

The source is [`WantasticMesh-T2-Technical-Paper.md`](WantasticMesh-T2-Technical-Paper.md)
with figures in `fig/`. To rebuild the PDF from the repository root:

```sh
python3 tools/build-paper.py
```

The build needs only Python 3 and a Chrome or Chromium browser, which prints
the page to PDF; set `CHROME=/path/to/browser` if it is not found. Nothing is
added to the Go module or the router runtime.

The evaluation numbers come from `tools/mesh3-validate.py` (simulated links)
and `tools/vlab/vlab.py` (simulated 6 GHz radios); their summaries are in
[`../validation/`](../validation/). `tools/paper-figs.py` draws Figure 4 from
those summaries. Re-run both suites, redraw the figure and update the tables
before publishing a new revision.

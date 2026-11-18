# WantasticMesh technical publications

[WantasticMesh: A Challenge-Bound Control Plane for Fast Self-Healing Wi-Fi Mesh on Commodity Multi-Radio Routers (PDF)](WantasticMesh-T2-Technical-Paper.pdf)

The paper covers the protocol design, its security argument, the failure
detector, the implementation, and an evaluation on two simulated three-node
meshes and on two T2 routers, followed by the limits of that evidence. It is
independent work published under the WantasticMesh name and is not a vendor
publication.

The source is [`WantasticMesh-T2-Technical-Paper.md`](WantasticMesh-T2-Technical-Paper.md)
with figures in `fig/`. To build the PDF from the repository root:

```sh
python3 tools/build-paper.py
```

The build needs Python 3 and a Chrome or Chromium browser, which prints the
page to PDF; set `CHROME=/path/to/browser` if it is not found automatically.
Nothing is added to the Go module or the router runtime.

The evaluation numbers come from `tools/mesh3-validate.py` (simulated links),
`tools/vlab/vlab.py` (simulated 6 GHz radios) and the hardware runs recorded
in [`../validation/`](../validation/). `tools/paper-figs.py` draws the result
figures from those summaries.

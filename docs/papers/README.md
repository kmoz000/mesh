# WantasticMesh technical publications

[Authenticated Liveness and Application-Aware Rate Selection in an Open Wi-Fi Mesh Control Plane (PDF)](WantasticMesh-T2-Technical-Paper.pdf)

This report retains the protocol architecture and original three-node validation and adds measured directional throughput, application deadlines and held-out AI predictions on the reference T2 pair. Section 3.7 derives the capability and service decision model. Sections 5.10–5.12 report the measured operating points, unsuccessful settings and transfer limits.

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


The November 30 field charts can be regenerated from the archived scoring JSON with the following command. The vector SVGs are already included for the standard PDF build.

```sh
uv run --python 3.13 --with matplotlib==3.10.8 tools/paper-field-figs.py
```

Each field figure uses directly labeled observations, stated units and a caption giving the result and method. [MIT EECS Communication Lab figure-design guidance](https://mitcommlab.mit.edu/eecs/commkit/figure-design/)

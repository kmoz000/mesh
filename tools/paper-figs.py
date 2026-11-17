#!/usr/bin/env python3
"""Draw the paper's Figures 4 and 5 from the validation data.

Reads docs/validation/mesh3-results.json and docs/validation/vlab-results.json
(both written by `tools/mesh3-validate.py --merge`) and writes
docs/papers/fig/recovery.svg: one row per timed case, the median as a dot and
the range across runs as a bar. Detection cases, which are meant to sit at the
silence threshold, are drawn open; formation and repair are drawn filled.
"""
import json, os

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
VAL = os.path.join(ROOT, "docs", "validation")
OUT = os.path.join(ROOT, "docs", "papers", "fig", "recovery.svg")

# (case, label, kind) in display order; kind "d" = detection, "r" = formation or repair
EMU = [("S1", "Mesh forms (multicast discovery)", "r"), ("S4", "Node restarts: new boot verified", "r"),
       ("S5", "Controller restarts: agents back", "r"), ("S8b", "Outbound cut heals: node fresh", "r"),
       ("L3", "Relay daemon resumes", "r"), ("L5", "Relay node returns: both fresh", "r"),
       ("S3a", "Node dies: flagged", "d"), ("S8a", "Outbound traffic cut: flagged", "d"),
       ("L2", "Relay daemon hangs: flagged", "d"), ("L4", "Relay cut off: both flagged", "d"),
       ("S12", "Dead node under replay: flagged", "d")]
RAD = [("W1", "Both radio hops form, agents verified", "r"), ("W5", "Leaf deauthenticated: traffic back", "r"),
       ("W7", "Station interface destroyed: rebuilt", "r"), ("W8", "Supplicant killed: link rebuilt", "r"),
       ("W9", "Leaf daemon restarts: control back", "r"), ("W6b", "Root AP restarts: both fresh", "r"),
       ("W10b", "Relay node restarts: leaf reachable", "r"), ("W11", "Longest ping gap across a deauth", "r"),
       ("W6a", "Root AP dies: both flagged", "d"), ("W10a", "Relay node dies: both flagged", "d")]

W, LEFT, RIGHT, ROW, XMAX, T = 680, 250, 26, 17, 8.0, 6.0


def load(name):
    with open(os.path.join(VAL, name)) as f:
        return {c["case"]: c for c in json.load(f)["cases"]}


def panel(out, y, title, rows, data):
    x = lambda v: LEFT + (W - LEFT - RIGHT) * min(v, XMAX) / XMAX
    top = y + 16
    bottom = top + ROW * len(rows)
    out.append(f'<text x="{LEFT}" y="{y + 6}" font-weight="bold" font-size="11">{title}</text>')
    for v in range(0, int(XMAX) + 1):
        out.append(f'<line x1="{x(v):.1f}" y1="{top}" x2="{x(v):.1f}" y2="{bottom}" stroke="#d0d0d0" stroke-width="0.6"/>')
    out.append(f'<line x1="{x(T):.1f}" y1="{top - 3}" x2="{x(T):.1f}" y2="{bottom}" stroke="#000" stroke-width="0.9" stroke-dasharray="4 3"/>')
    out.append(f'<text x="{x(T):.1f}" y="{top - 5}" text-anchor="middle" font-size="9" font-style="italic">T = 6 s</text>')
    for i, (case, label, kind) in enumerate(rows):
        cy = top + ROW * i + ROW / 2
        c = data.get(case)
        out.append(f'<text x="{LEFT - 44}" y="{cy + 3.5:.1f}" text-anchor="end" font-size="10">{label}</text>')
        out.append(f'<text x="{LEFT - 8}" y="{cy + 3.5:.1f}" text-anchor="end" font-size="9" fill="#555">{case}</text>')
        if not c or "median_s" not in c:
            continue
        lo, mid, hi = c["min_s"], c["median_s"], c["max_s"]
        out.append(f'<line x1="{x(lo):.1f}" y1="{cy:.1f}" x2="{x(hi):.1f}" y2="{cy:.1f}" stroke="#000" stroke-width="2.2" stroke-linecap="round"/>')
        fill = "#000" if kind == "r" else "#fff"
        out.append(f'<circle cx="{x(mid):.1f}" cy="{cy:.1f}" r="4" fill="{fill}" stroke="#000" stroke-width="1.3"/>')
        out.append(f'<text x="{x(hi) + 9:.1f}" y="{cy + 3.5:.1f}" font-size="9" stroke="#fff" stroke-width="3" paint-order="stroke">{mid:.1f}</text>')
    out.append(f'<line x1="{LEFT}" y1="{bottom}" x2="{W - RIGHT}" y2="{bottom}" stroke="#000" stroke-width="0.9"/>')
    return bottom


HW = "t2-hardware-2026-11-16.json"


def hardware():
    """Figure 5: throughput per iperf3 run on the hardware link, by direction."""
    with open(os.path.join(VAL, HW)) as f:
        runs = next(r for r in json.load(f)["results"] if r["case"] == "H14")["runs"]
    w, left, right, row, xmax = 330, 96, 44, 19, 2000
    x = lambda v: left + (w - left - right) * v / xmax
    out = ['<defs><pattern id="h" width="5" height="5" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">'
           '<rect width="5" height="5" fill="#fff"/><line x1="0" y1="0" x2="0" y2="5" stroke="#000" stroke-width="2"/></pattern></defs>']
    top = 26
    bottom = top + row * len(runs)
    for v in range(0, xmax + 1, 500):
        out.append(f'<line x1="{x(v):.1f}" y1="{top}" x2="{x(v):.1f}" y2="{bottom}" stroke="#d0d0d0" stroke-width="0.6"/>')
        out.append(f'<text x="{x(v):.1f}" y="{bottom + 12}" text-anchor="middle" font-size="9">{v}</text>')
    for i, r in enumerate(runs):
        cy = top + row * i + row / 2
        up = r["direction"].startswith("23A")
        label = f'{r["proto"]} x{r["streams"]}'
        out.append(f'<text x="{left - 6}" y="{cy + 3.5:.1f}" text-anchor="end" font-size="9.5">{"A to C" if up else "C to A"}, {label}</text>')
        fill = "#000" if up else "url(#h)"
        out.append(f'<rect x="{left}" y="{cy - 5.5:.1f}" width="{x(r["mbit_s"]) - left:.1f}" height="11" fill="{fill}" stroke="#000" stroke-width="0.8"/>')
        out.append(f'<text x="{x(r["mbit_s"]) + 4:.1f}" y="{cy + 3.5:.1f}" font-size="9">{r["mbit_s"]:,}</text>')
    out.append(f'<line x1="{left}" y1="{top}" x2="{left}" y2="{bottom}" stroke="#000" stroke-width="0.9"/>')
    out.append(f'<line x1="{left}" y1="{bottom}" x2="{w - right}" y2="{bottom}" stroke="#000" stroke-width="0.9"/>')
    out.append(f'<text x="{(left + w - right) / 2:.1f}" y="{bottom + 26}" text-anchor="middle" font-size="10">Throughput (Mbit/s)</text>')
    out.append(f'<rect x="{left}" y="6" width="12" height="9" fill="#000"/><text x="{left + 16}" y="14" font-size="9">agent to controller</text>')
    out.append(f'<rect x="{left + 112}" y="6" width="12" height="9" fill="url(#h)" stroke="#000" stroke-width="0.8"/><text x="{left + 128}" y="14" font-size="9">controller to agent</text>')
    h = bottom + 34
    path = os.path.join(ROOT, "docs", "papers", "fig", "hardware.svg")
    with open(path, "w") as f:
        f.write(f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}" '
                f'font-family="Helvetica, Arial, sans-serif">\n' + "\n".join(out) + "\n</svg>\n")
    print("wrote", path)


MLO = "t2-mlo-2026-11-17.json"


def mlo():
    """Figure 6: TCP throughput of the single 6 GHz link against the multi-link association."""
    with open(os.path.join(VAL, HW)) as f:
        single = {(r["direction"][:3], r["streams"]): r["mbit_s"]
                  for r in next(x for x in json.load(f)["results"] if x["case"] == "H14")["runs"] if r["proto"] == "TCP"}
    with open(os.path.join(VAL, MLO)) as f:
        m1 = next(x for x in json.load(f)["results"] if x["case"] == "M1")
    two = {}
    for series in (m1["tcp_runs_by_hand"], m1["tcp_runs_with_radio_counters"]):
        for r in series:
            n, d = r["run"].split("_")[1:]
            two.setdefault(("23A" if d == "up" else "506", int(n)), []).append(r["mbit_s"])
    keys = [("23A", 1), ("506", 1), ("23A", 4), ("506", 4), ("23A", 8), ("506", 8)]
    w, left, right, row, xmax = 330, 96, 44, 30, 3000
    x = lambda v: left + (w - left - right) * v / xmax
    out = ['<defs><pattern id="h" width="5" height="5" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">'
           '<rect width="5" height="5" fill="#fff"/><line x1="0" y1="0" x2="0" y2="5" stroke="#000" stroke-width="2"/></pattern></defs>']
    top = 26
    bottom = top + row * len(keys)
    for v in range(0, xmax + 1, 1000):
        out.append(f'<line x1="{x(v):.1f}" y1="{top}" x2="{x(v):.1f}" y2="{bottom}" stroke="#d0d0d0" stroke-width="0.6"/>')
        out.append(f'<text x="{x(v):.1f}" y="{bottom + 12}" text-anchor="middle" font-size="9">{v:,}</text>')
    for i, k in enumerate(keys):
        cy = top + row * i + row / 2
        mean = sum(two[k]) / len(two[k])
        out.append(f'<text x="{left - 6}" y="{cy + 3.5:.1f}" text-anchor="end" font-size="9.5">{"A to C" if k[0] == "23A" else "C to A"}, TCP x{k[1]}</text>')
        out.append(f'<rect x="{left}" y="{cy - 11:.1f}" width="{x(single[k]) - left:.1f}" height="9" fill="url(#h)" stroke="#000" stroke-width="0.8"/>')
        out.append(f'<text x="{x(single[k]) + 4:.1f}" y="{cy - 3.5:.1f}" font-size="8.5">{single[k]:,}</text>')
        out.append(f'<rect x="{left}" y="{cy + 1:.1f}" width="{x(mean) - left:.1f}" height="9" fill="#000"/>')
        for v in two[k]:
            out.append(f'<circle cx="{x(v):.1f}" cy="{cy + 5.5:.1f}" r="2.6" fill="#fff" stroke="#000" stroke-width="1"/>')
        out.append(f'<text x="{x(max(two[k])) + 6:.1f}" y="{cy + 8.5:.1f}" font-size="8.5">{mean:,.0f}</text>')
    out.append(f'<line x1="{left}" y1="{top}" x2="{left}" y2="{bottom}" stroke="#000" stroke-width="0.9"/>')
    out.append(f'<line x1="{left}" y1="{bottom}" x2="{w - right}" y2="{bottom}" stroke="#000" stroke-width="0.9"/>')
    out.append(f'<text x="{(left + w - right) / 2:.1f}" y="{bottom + 26}" text-anchor="middle" font-size="10">Throughput (Mbit/s)</text>')
    out.append(f'<rect x="{left}" y="6" width="12" height="9" fill="url(#h)" stroke="#000" stroke-width="0.8"/><text x="{left + 16}" y="14" font-size="9">one link</text>')
    out.append(f'<rect x="{left + 62}" y="6" width="12" height="9" fill="#000"/><text x="{left + 78}" y="14" font-size="9">two links, mean</text>')
    out.append(f'<circle cx="{left + 156}" cy="10.5" r="2.6" fill="#fff" stroke="#000" stroke-width="1"/><text x="{left + 163}" y="14" font-size="9">each run</text>')
    h = bottom + 34
    path = os.path.join(ROOT, "docs", "papers", "fig", "mlo.svg")
    with open(path, "w") as f:
        f.write(f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}" '
                f'font-family="Helvetica, Arial, sans-serif">\n' + "\n".join(out) + "\n</svg>\n")
    print("wrote", path)


def main():
    hardware()
    mlo()
    emu, rad = load("mesh3-results.json"), load("vlab-results.json")
    out = []
    b = panel(out, 14, "Emulated links", EMU, emu)
    b = panel(out, b + 22, "Simulated 6 GHz radios", RAD, rad)
    x = lambda v: LEFT + (W - LEFT - RIGHT) * v / XMAX
    for v in range(0, int(XMAX) + 1):
        out.append(f'<text x="{x(v):.1f}" y="{b + 13}" text-anchor="middle" font-size="9.5">{v}</text>')
    out.append(f'<text x="{(LEFT + W - RIGHT) / 2:.1f}" y="{b + 28}" text-anchor="middle" font-size="10">Seconds from the fault, or from the fault clearing</text>')
    h = b + 36
    svg = (f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {h}" width="{W}" height="{h}" '
           f'font-family="Helvetica, Arial, sans-serif">\n' + "\n".join(out) + "\n</svg>\n")
    with open(OUT, "w") as f:
        f.write(svg)
    print("wrote", OUT)


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Draw the paper's Figure 4 from the validation summaries.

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


def main():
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

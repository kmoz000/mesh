#!/usr/bin/env python3
"""Regenerate the vector figures for the capability and service sections.

uv run --python 3.13 --with matplotlib==3.10.8 tools/paper-field-figs.py
"""
import json
from pathlib import Path

import matplotlib
matplotlib.use("svg")
import matplotlib.pyplot as plt
from matplotlib.patches import FancyBboxPatch

ROOT = Path(__file__).resolve().parents[1]
EVIDENCE = ROOT / "docs/validation/evidence"
FIG = ROOT / "docs/papers/fig"
BLUE, GREY, INK = "#17658a", "#526775", "#182731"
plt.rcParams.update({"font.family": "DejaVu Sans", "font.size": 8.5, "svg.fonttype": "none",
                     "svg.hashsalt": "cameshd-paper-20261130", "axes.spines.top": False,
                     "axes.spines.right": False, "axes.spines.left": False,
                     "axes.labelcolor": INK, "text.color": INK, "xtick.color": INK,
                     "ytick.color": INK, "axes.edgecolor": GREY})


def load(name):
    return json.loads((EVIDENCE / name).read_text())


def save(fig, name):
    path = FIG / name
    fig.savefig(path, format="svg", metadata={"Date": None, "Creator": "cameshd research figures"})
    path.write_text("\n".join(line.rstrip() for line in path.read_text().splitlines()) + "\n")
    plt.close(fig)


def decision():
    fig, ax = plt.subplots(figsize=(7.1, 2.26))
    fig.subplots_adjust(left=.014, right=.986, bottom=.04, top=.98)
    ax.set(xlim=(0, 10), ylim=(0, 3))
    ax.axis("off")

    def box(x, y, w, h, text, color=INK):
        ax.add_patch(FancyBboxPatch((x, y), w, h, boxstyle="round,pad=.035,rounding_size=.08",
                                   facecolor="#f7fafb", edgecolor=color, linewidth=1))
        ax.text(x+w/2, y+h/2, text, ha="center", va="center", fontsize=8.6, color=color)

    def arrow(a, b):
        ax.annotate("", xy=b, xytext=a, arrowprops={"arrowstyle": "-|>", "color": GREY, "lw": 1})

    box(.05, 1.56, 2.05, 1, "Authenticate\npeer, boot and\nchallenge issue time")
    box(2.62, 1.56, 2.0, 1, "Discover radios,\npeer identity and\nusable counters")
    box(5.16, 1.56, 2.0, 1, "Compare repeated\nreceiver payload and\napplication outcomes")
    box(7.70, 1.56, 2.20, 1, "Qualify one tested\nprofile for this direction\nand service budget", BLUE)
    for start, end in [(2.10, 2.62), (4.62, 5.16), (7.16, 7.70)]:
        arrow((start, 2.06), (end, 2.06))
    box(1.90, .12, 2.84, .68, "Scoped AI advisory\nwhen model inputs are available")
    box(5.16, .12, 4.74, .68, "Missing ownership, counters or passing repeats\nretain baseline or report insufficient evidence")
    arrow((3.42, 1.56), (3.42, .82))
    arrow((6.39, 1.56), (6.39, .82))
    save(fig, "capability-decision.svg")


def axes(fig, labels, right=.98):
    axs = fig.subplots(1, 2)
    fig.subplots_adjust(left=.25, right=right, top=.90, bottom=.19, wspace=.27)
    for i, ax in enumerate(axs):
        ax.set(yticks=range(len(labels)), yticklabels=labels if i == 0 else [], ylim=(len(labels)-.55,-.55))
        ax.tick_params(axis="y", length=0)
        ax.grid(axis="x", color="#dce3e6", lw=.5)
        ax.set_axisbelow(True)
    return axs


def service():
    base = load("t2-reverse-application-service/results.json")
    search = load("t2-reverse-application-service/search/results.json")
    rows = [base[k] for k in ("a1","a2","b1","b2")] + search
    labels = ["Stock A1", "Stock A2", "2.100 · B1", "2.100 · B2"] + [f"{r['offer_bps']/1e9:.3f} · {r['slot'].upper()}" for r in search]
    fig = plt.figure(figsize=(7.1, 3.32))
    good, latency = axes(fig, labels)
    good.set(title="Receiver payload", xlabel="Goodput (Gbit/s)", xlim=(0,2.65), xticks=[0, .5, 1, 1.5, 2])
    latency.set_xscale("log",base=2)
    latency.set(title="Fresh TCP + 1 KiB echo", xlabel="All-attempt p95 (ms, log scale)", xlim=(6,132))
    latency.set_xticks([10,20,40,80],labels=["10","20","40","80"])
    latency.axvline(10, ls="--", color=BLUE, lw=.9)
    for i,r in enumerate(rows):
        g, ms = r["receiver_bps"]/1e9, r["all_attempt_p95_ms"]
        color = BLUE if r["qualified"] else GREY
        good.plot(g,i,"o",ms=5,color=color)
        good.annotate(f"{g:.3f}",(g,i),xytext=(4,0),textcoords="offset points",va="center",fontsize=7.6)
        if ms is None:
            latency.plot(80,i,">",ms=5,color=GREY)
            latency.annotate(">80",(80,i),xytext=(4,0),textcoords="offset points",va="center",fontsize=7.6)
        else:
            latency.plot(ms,i,"o",ms=5,color=color)
            latency.annotate(f"{ms:.2f}",(ms,i),xytext=(5,0),textcoords="offset points",va="center",fontsize=7.6)
    save(fig,"application-operating-points.svg")


def advisory():
    current = load("t2-directional-demand-holdout/comparison.json")
    history = load("t2-directional-demand-holdout/historical.json")
    rows=[]
    for key in ("v2","challenger"):
        subset = [s["scores"][key] for s in history.values()]
        rows.append(tuple(sum(r[c] for r in subset) for c in ("warned_episodes","eligible_episodes","quiet_warnings","quiet_windows")))
    for key in ("v2","challenger"):
        read = current["heads"][key]
        rows.append((len(read["leads_ms"]),current["eligible_episodes"],read["quiet_warnings"],current["quiet_windows"]))
    fig=plt.figure(figsize=(7.1,2.2))
    first, quiet=axes(fig,["5 GHz · V2","5 GHz · challenger","6 GHz · V2","6 GHz · challenger"])
    for ax,idx,title,ticks in ((first,0,"Slowdowns warned in advance",[0,25,50,75,100]),(quiet,2,"Quiet windows with a warning",[0,5,10,15,20])):
        ax.set(xlim=(-max(ticks)*.025,max(ticks)*1.19),xticks=ticks,title=title,xlabel="Share of episodes (%)" if idx==0 else "Share of windows (%)")
        for i,r in enumerate(rows):
            n,d=r[idx:idx+2];x=100*n/d
            ax.plot(x,i,"o" if i%2==0 else "s",color=BLUE if i%2==0 else GREY,ms=5)
            ax.annotate(f"{n}/{d}",(x,i),xytext=(5,0),textcoords="offset points",va="center",fontsize=8)
    save(fig,"field-advisory.svg")


if __name__ == "__main__":
    decision()
    service()
    advisory()

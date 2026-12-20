# WantasticMesh docs — DESIGN.md

Design specification for the WantasticMesh site at
[aiwifimesh.wantastic.app](https://aiwifimesh.wantastic.app), served from Cloudflare
Workers. The site is a single page plus the rendered documentation; motion is
hand-wired with GSAP and Lenis.

## Brief
- Subject: `wmeshd`, a GPL-3.0 pure-Go Wi-Fi mesh control plane for QSDK/OpenWrt T2 routers.
- Audience: network engineers, OpenWrt/QSDK integrators, open-source evaluators.
- Job: make them trust the engineering, read the proof and the docs, and reach the technical paper.
- Measured facts (two T2 routers): 6 GHz WPA3-SAE backhaul at 160 MHz, Wi-Fi 7 (802.11be EHT160,
  four streams, PHY rates to 6435 Mbit/s), multi-link association over 6595 + 5955 MHz, traffic
  carried across the radio link with 0% loss. Say Wi-Fi 7 / 802.11be, not ax.

## Concept
Three territories were considered:
- A. Material — spectrum/airtime: the site is the 6 GHz band the mesh lives in; a datasheet of
  the spectrum where the backhaul locks a channel and every section is a measurement. Anchor:
  the mesh's real job is sharing scarce 6 GHz airtime; real channel 6595 MHz / 160 MHz.
- B. Process — field logbook of measured proof.
- C. Formal — TDMA slot grid; everything snaps to a slot.

**A** is the chosen concept: strongest fit and originality, generative, tied to the real measured
data, and it unifies the website with the technical paper. C contributes slot-tick counters for
section numbers; B contributes measured/status chips for content labels.

Concept card:
```
Idea:        The page is an instrument datasheet of the 6 GHz band; the backhaul tunes in and locks.
Metaphor:    a spectrum analyzer / RF datasheet (graticule grid, a live trace, measured readouts in mono)
Signature:   a hand-authored spectrum/airtime trace that tunes across the band on scroll and LOCKS
             onto the measured 6595 MHz / 160 MHz backhaul (one clock; idle = the trace breathes)
Emotion:     first 3s = "this is measured, precise, real" — an instrument powering on and finding signal
Motion verb: tune & lock (sweep, then snap/settle onto a value); utility = quiet color
Screenshot:  the hero spectrum with the locked 6 GHz band glowing and the readout 6595 MHz · 160 MHz · EHT
```

## Art direction
Archetype: "Tech precise" crossed with "Editorial datasheet": a printed-instrument datasheet with
cool paper, graphite ink, hairline graticule, one signal accent, and mono for every measured value
and unit.

Palette (roles; light is primary, dark is a designed variant):
```
ground   #eef0ea  cool paper (faint green-grey)
panel    #f8f9f5  near-white card
ink      #15181c  graphite near-black
muted    #596069  secondary text (AA on ground)
line     #d3d7cf  graticule hairline (~12% ink)
signal   #1f44ff  electric RF blue — the live trace, locks, links, focus (used sparingly)
lock     #0e7a52  "measured/locked" green, used only on proof chips + the locked band glow
```
Dark variant: ground #0a0e13, panel #11161d, ink #e9eef2, muted #8893a0, line #1d2730,
signal #5aa0ff, lock #37d79a. Text color follows one `data-theme`/prefers-color-scheme switch.

Type:
- Display + text: **Space Grotesk** (Google): instrument character and strong numerals. Tight
  negative tracking at display sizes.
- Data/units/labels/code: **Space Mono** (Google): all measured values, axis ticks, section
  numbers, captions. Numbers set `tabular-nums`.
Fluid scale tokens (type): mega clamp(3rem,1.1rem+11vw,9rem); xl clamp(2.2rem,1.3rem+4vw,5rem);
l clamp(1.6rem,1.2rem+1.8vw,2.6rem); body clamp(1rem,.96rem+.2vw,1.125rem); s .875; xs .75.
Body measure 62ch; docs 72ch. Display leading .9, tracking -.04em, optical negative margin.

Grid and rhythm: 12-col max 1280; hero full-bleed graticule. Section rhythm varies (full-bleed
trace / split readout / index list / datasheet table). Radius: 4px (instrument panels), trace
elements square. Motion: one ease family (expo.out / expo.inOut); tune = sweep then settle.

Signature driver: one module maps scroll progress (+ idle clock + pointer) to the spectrum trace
(sweep position, lock glow, readout values). Idle: the trace breathes (noise-floor shimmer) on
gsap.ticker; off under reduced motion; paused off-screen.

Micro-interactions (one per role):
- Primary CTA: signal fill from pointer side (clip-path circle), label stays.
- Nav / index rows: letter roll + a signal marker that slides to the active section.
- Cards (bench/proof): lift inside a clipped frame + graticule corner ticks draw in.
- Inline doc links: signal underline at rest that thickens into a band on hover.
- Utility (footer/legal): color only.

Composition plan (sections, each a different layout family):
1. Header: four-corner frame — wordmark L, nav R, live readout strip.
2. Hero: full-bleed spectrum graticule; big display headline over it; the trace sweeps and locks
   on 6 GHz; readout chip "6595 MHz · 160 MHz · 802.11be / EHT".
3. Readout band: four measured stats in mono (counter reveal).
4. "On the bench": three status cards for the measured capabilities.
5. Proof: the hardware proof as a datasheet figure (the traffic and ping evidence) + SVG.
6. Architecture/How it works: the SVG diagrams, framed as datasheet plates.
7. Docs: the rendered documentation, styled as a datasheet (sticky index = frequency list).
8. Footer: big wordmark, links, GPL-3.0, "measured on T2".
404: "NO CARRIER — off channel", a flat noise-floor trace.

## Genericness test
A generic treatment of this brief lands on warm-cream-serif editorial or tech-dark-acid-green.
This is neither: a printed-instrument datasheet with a live spectrum trace locked on the project's
own measured 6 GHz channel, mono readouts, graphite-on-cool-paper. The concept is derived from the
one fact no other project shares: this mesh's measured backhaul.

## Decisions
- Dark and light both ship via tokens (the developer audience browses dark); both are designed and
  QA'd.
- Idle motion: the noise-floor trace breathes (concept object, not decoration).
- Docs stay Markdown-sourced (`docs/*.md`) and are rendered at build time, so the documentation and
  the site never diverge.

## Figures
System plates are authored as journal-style figures in the site palette, with one meaningful
encoding reused everywhere: solid line = data path, electric-blue = the 6 GHz Wi-Fi backhaul hop,
dashed = the WantasticMesh control overlay. The plates on the home page are inline SVG so they
inherit the tokens and self-hosted fonts and follow the dark/light switch. The standalone copies
in `diagrams/` (used by DOCUMENTATION.md, loaded as `<img>`) carry the same design with literal
light-paper hex and system fonts, pinned to paper in both themes (the figure parallel of the
pinned-dark code blocks).

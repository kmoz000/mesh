# WantasticMesh docs — DESIGN.md

One-prompt build to awwwards quality. Static single-page GitHub Pages site (plain HTML/CSS/JS,
no build step). Stack: the existing project's stack (vanilla HTML), motion hand-wired with
GSAP + Lenis via CDN. Reason: GitHub Pages, `.nojekyll`, no Node build; the skill's "inside an
existing project, use its stack" rule applies.

## Brief
- Subject: `wmeshd`, an MIT-licensed pure-Go Wi-Fi mesh control plane for QSDK/OpenWrt T2 routers.
- Audience: network engineers, OpenWrt/QSDK integrators, OSS evaluators.
- Job: make them trust the engineering and read the proof + docs; get them to the repo and paper.
- Real, proven facts (this session, on 2 live T2s): 6 GHz WPA3-SAE backhaul up at 160 MHz,
  Wi-Fi 7 (EHT, phy EHT-capable, 6376 Mbit/s rx), IP proven across the link by tcpdump
  (wire carried 0 of the test packets, Wi-Fi carried all), 0% loss. Honest about what's pending
  (10-hop field run). NO "AerMesh"/premium/demo wording anywhere. Say Wi-Fi 7 / 802.11be, not ax.

## Concept (Phase 1)
Three territories:
- A. Material — spectrum/airtime: "The site is the 6 GHz band the mesh lives in — a datasheet of
  the spectrum where the backhaul locks a channel and every section is a measurement." Anchor:
  the mesh's real job is sharing scarce 6 GHz airtime; real channel 6595 MHz / 160 MHz. O/F/Fe/P 5/5/4/2.
- B. Process — field logbook of measured proof. O/F/Fe/P 4/5/5/3.
- C. Formal — TDMA slot grid, everything snaps to a slot. O/F/Fe/P 4/4/4/3.
Pick **A**. Strongest fit + originality, generative, tied to the real measured data, and it
unifies the website with the "Qualcomm-level" technical paper the user asked for. Steal from C
(slot-tick counters) for section numbers; from B (proven/pending status chips) for content labels.

Concept Card:
```
Idea:        The page is an instrument datasheet of the 6 GHz band; the backhaul tunes in and locks.
Metaphor:    a spectrum analyzer / RF datasheet (graticule grid, a live trace, measured readouts in mono)
Signature:   a hand-authored spectrum/airtime trace that tunes across the band on scroll and LOCKS
             onto the measured 6595 MHz / 160 MHz backhaul (one clock; idle = the trace breathes)
Emotion:     first 3s = "this is measured, precise, real" — an instrument powering on and finding signal
Motion verb: tune & lock (sweep, then snap/settle onto a value); utility = quiet color
Screenshot:  the hero spectrum with the locked 6 GHz band glowing and the readout 6595 MHz · 160 MHz · EHT
```

## Art direction (Phase 2)
Archetype: "Tech precise" crossed with "Editorial datasheet" — NOT the warm-cream-serif the old
site used (that is AI-default #1). Printed-instrument datasheet: cool paper, graphite ink,
hairline graticule, ONE signal accent, mono for every measured value + unit.

Palette (roles; light is primary, dark is a designed variant):
```
ground   #eef0ea  cool paper (faint green-grey, not warm cream)
panel    #f08 ... (see tokens; near-white card #f8f9f5)
ink      #15181c  graphite near-black
muted    #596069  secondary text (AA on ground)
line     #d3d7cf  graticule hairline (~12% ink)
signal   #1f44ff  electric RF blue — the live trace, locks, links, focus (used sparingly)
lock     #0e7a52  "proven/locked" green, used only on proof chips + the locked band glow
```
Dark variant: ground #0a0e13, panel #11161d, ink #e9eef2, muted #8893a0, line #1d2730,
signal #5aa0ff, lock #37d79a. Text color follows one `data-theme`/prefers-color-scheme switch.

Type:
- Display + text: **Space Grotesk** (Google) — instrument/techno character, superb numerals,
  not an AI-default (Inter/Fraunces/Instrument). Tight negative tracking at display sizes.
- Data/units/labels/code: **Space Mono** (Google) — same DNA, for all measured values, axis
  ticks, section numbers, captions. Numbers set `tabular-nums`.
Fluid scale tokens (type): mega clamp(3rem,1.1rem+11vw,9rem); xl clamp(2.2rem,1.3rem+4vw,5rem);
l clamp(1.6rem,1.2rem+1.8vw,2.6rem); body clamp(1rem,.96rem+.2vw,1.125rem); s .875; xs .75.
Body measure 62ch; docs 72ch. Display leading .9, tracking -.04em, optical negative margin.

Grid & rhythm: 12-col max 1280; hero full-bleed graticule. Section rhythm varies (full-bleed
trace / split readout / index list / datasheet table). Radius: 4px (instrument panels), trace
elements square. Motion: one ease family (expo.out / expo.inOut); tune = sweep then settle.

Signature driver: one module maps scroll progress (+ idle clock + pointer) to the spectrum trace
(sweep position, lock glow, readout values). Idle: the trace breathes (noise floor shimmer) on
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
3. Readout band: 4 measured stats in mono (counter reveal) — proven numbers only.
4. "On the bench": 3 status cards (proven / in progress / pending) — honest.
5. Proof: the hardware proof as a datasheet figure (the real tcpdump/ping evidence) + SVG.
6. Architecture/How it works: the existing SVG diagrams, re-framed as datasheet plates.
7. Docs: the DOCUMENTATION.md loader, restyled as datasheet (sticky index = frequency list).
8. Footer: big wordmark, real links, MIT, "measured on T2".
404: "NO CARRIER — off channel", a flat noise-floor trace.

## Genericness test
A generic model on this prompt lands on warm-cream-serif editorial (exactly the old site) or
tech-dark-acid-green. This is neither: a printed-instrument datasheet with a live spectrum trace
locked on the project's own measured 6 GHz channel, mono readouts, graphite-on-cool-paper. The
concept is derived from the one fact no other project shares: this mesh's measured backhaul.

## Decisions / risks
- Dark + light both shipped via tokens (dev audience browses dark); both designed, QA both.
- Idle motion: the noise-floor trace breathes (concept object, not decoration). Documented here.
- Docs stay markdown-loaded (DOCUMENTATION.md) for maintainability; restyled, not replaced.

## Figures (added)
System plates are authored as journal-style figures in the site palette, with one
meaningful encoding reused everywhere: solid line = data path, electric-blue = the one
6 GHz Wi-Fi backhaul hop, dashed = the WantasticMesh control overlay. PLATE A/B on the
home page are inline SVG so they inherit the tokens and self-hosted fonts and follow the
dark/light switch. The standalone copies in `diagrams/` (used by DOCUMENTATION.md, loaded
as `<img>`) carry the same design with literal light-paper hex and system fonts, pinned to
paper in both themes (the figure parallel of the pinned-dark code blocks).

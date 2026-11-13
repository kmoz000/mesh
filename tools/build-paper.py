#!/usr/bin/env python3
"""Build the WantasticMesh technical paper. Requires reportlab (docs-only)."""
from pathlib import Path
from xml.sax.saxutils import escape
from reportlab.pdfgen import canvas
from reportlab.lib.colors import HexColor, white
from reportlab.lib.styles import ParagraphStyle
from reportlab.platypus import Paragraph
ROOT=Path(__file__).resolve().parent.parent
OUT=ROOT/'docs/papers/WantasticMesh-T2-Technical-Paper.pdf'
OUT.parent.mkdir(parents=True,exist_ok=True)
W,H=595.28,841.89
navy=HexColor('#24194f'); blue=HexColor('#4a3292'); cyan=HexColor('#168f89'); gray=HexColor('#566174'); pale=HexColor('#f4f0fa'); peach=HexColor('#ffe0ad'); teal=HexColor('#61b9b1')
c=canvas.Canvas(str(OUT),pagesize=(W,H));c.setTitle('WantasticMesh | T2 Architecture and Validation');c.setAuthor('WantasticMesh engineering');c.setSubject('Technical design and benchmark qualification plan; engineering draft')
style=ParagraphStyle('body',fontName='Helvetica',fontSize=10.5,leading=16,textColor=navy,spaceAfter=10)
small=ParagraphStyle('small',parent=style,fontSize=9,leading=13)
y=0; page=0
source=['# WantasticMesh: T2 architecture and validation\n\nEngineering draft • 13 November 2026\n']
def para(text, st=style):
 global y
 p=Paragraph(escape(text),st);_,h=p.wrap(W-96,H)
 if y-h<60: raise RuntimeError('page overflow: '+text[:50])
 p.drawOn(c,48,y-h);y-=h+12
 source.append(text+'\n')
def title(kicker,name,deck):
 global page,y
 if page:c.showPage()
 page+=1
 c.setFillColor(peach);c.rect(0,H-195,W,195,fill=1,stroke=0)
 c.setFillColor(blue);c.circle(W-10,H-8,92,fill=0,stroke=1);c.setLineWidth(1.2);c.circle(W+20,H-2,122,fill=0,stroke=1)
 c.setFillColor(blue);c.circle(51,H-49,21,fill=1,stroke=0);c.setFillColor(white);c.setFont('Helvetica-Bold',11);c.drawCentredString(51,H-53,'WM')
 c.setFillColor(navy);c.setFont('Helvetica-Bold',9);c.drawString(84,H-46,'WANTASTICMESH')
 c.setFillColor(gray);c.setFont('Helvetica',8);c.drawRightString(W-48,H-46,'T2 PLATFORM  /  ENGINEERING BRIEF')
 c.setFillColor(blue);c.setFont('Helvetica-Bold',8);c.drawString(48,H-86,kicker.upper())
 c.setFillColor(navy);c.setFont('Helvetica-Bold',22 if len(name)>32 else 25);c.drawString(48,H-119,name)
 source.append('\n## '+name+'\n')
 c.bookmarkPage('page'+str(page));c.addOutlineEntry(name,'page'+str(page),0)
 y=H-144;para(deck)
 c.setStrokeColor(HexColor('#d7e2ed'));c.line(48,49,W-48,49)
 c.setFillColor(peach);c.rect(0,0,W,38,fill=1,stroke=0);c.setFillColor(teal);c.circle(10,5,27,fill=1,stroke=0);c.setFillColor(blue);c.circle(W-42,10,52,fill=0,stroke=1);c.circle(W-42,10,69,fill=0,stroke=1)
 c.setFillColor(navy);c.setFont('Helvetica',8);c.drawString(48,16,'WANTASTICMESH  •  ENGINEERING DRAFT  •  13 NOVEMBER 2026');c.drawRightString(W-48,16,f'{page:02d}')
def section(name,text):
 global y
 source.append('\n### '+name+'\n')
 y-=6;c.setFillColor(blue);c.setFont('Helvetica-Bold',12);c.drawString(48,y,name);y-=20;para(text)
 source.append('')
def table(rows):
 global y
 for i,(a,b) in enumerate(rows):
  pa=Paragraph(escape(a),small);pb=Paragraph(escape(b),small)
  _,ha=pa.wrap(140,500);_,hb=pb.wrap(325,500);height=max(ha,hb)+20
  if y-height<60:raise RuntimeError('table overflow')
  c.setFillColor(pale if i%2==0 else white);c.rect(48,y-height,W-96,height,stroke=0,fill=1)
  pa.drawOn(c,58,y-10-ha);pb.drawOn(c,210,y-10-hb);y-=height
  source.append(a+' | '+b+'\n')
 y-=14

title('TECHNICAL PAPER  /  01','Intelligent mesh. Measured proof.','Architecture, platform integration and qualification for an MIT-licensed Go control plane on Qualcomm-based T2 devices.')
c.setFillColor(pale);c.roundRect(48,360,W-96,215,14,stroke=0,fill=1)
cx,cy=297,467
for rad,col,width in [(76,blue,13),(58,cyan,2),(35,HexColor('#d6cbea'),1)]:c.setStrokeColor(col);c.setLineWidth(width);c.circle(cx,cy,rad,fill=0,stroke=1)
c.setFillColor(navy);c.setFont('Helvetica-Bold',12);c.drawCentredString(cx,cy+3,'MEASURED')
c.setFont('Helvetica-Bold',10);c.drawCentredString(cx,cy-13,'MESH')
items=[('SECURITY',cx,cy+96),('OBSERVABILITY',cx+150,cy),('SELF-HEALING',cx,cy-96),('BENCHMARKS',cx-150,cy)]
for i,(label,x,z) in enumerate(items):
 c.setFillColor(blue);c.circle(x,z,4,fill=1,stroke=0);c.setFillColor(navy);c.setFont('Helvetica-Bold',8)
 if i==0:c.drawCentredString(x,z+11,label)
 elif i==1:c.drawString(x+9,z-3,label)
 elif i==2:c.drawCentredString(x,z-17,label)
 else:c.drawRightString(x-9,z-3,label)
c.setFillColor(gray);c.setFont('Helvetica',9);c.drawCentredString(W/2,374,'Architecture  ·  Security  ·  Radio evidence  ·  Reproducible benchmarks')
y=330
para('An engineering design and validation plan, not a performance certification. Current evidence includes host tests, static ARM64 builds and T2 capability observations. Full RF qualification, current-build Wi-Fi 7 readback, ten-hop forwarding and standards interoperability remain open.')
table([('Release target','T2 / AArch64 Qualcomm IPQ firmware'),('Original software','Go userspace control plane, MIT license'),('Platform components','Linux, QCA driver/firmware, hostapd and supplicant retain their own licenses')])
para('Independent WantasticMesh publication. Qualcomm is referenced as the platform vendor; this document does not imply vendor authorship or endorsement.',small)

title('SYSTEM DESIGN  /  02','Architecture and ownership','Keep policy decisions, wireless operation and forwarding independently observable.')
para('WantasticMesh exchanges authenticated topology and policy messages between a controller and its agents. The installed Wi-Fi stack performs association, encryption, transmission and regulatory enforcement. A private control channel does not itself implement EasyMesh interoperability or a multi-hop forwarding protocol.')
# Vector stack diagram
for i,(label,sub) in enumerate([('WantasticMesh / MIT Go','Topology • authentication • policy • recovery'),('Verified platform adapters','nl80211 • hostapd control • validated vendor IPC'),('QCA wireless and forwarding stack','EasyMesh option • AP/STA • driver • firmware')]):
 top=y-i*75;c.setFillColor(pale);c.roundRect(48,top-60,W-96,60,7,fill=1,stroke=0)
 c.setFillColor(blue);c.setFont('Helvetica-Bold',12);c.drawString(65,top-22,label)
 c.setFillColor(gray);c.setFont('Helvetica',10);c.drawString(65,top-42,sub)
 if i<2:c.setStrokeColor(cyan);c.line(W/2,top-60,W/2,top-75)
y-=240
section('One owner for each radio action','QCA policy services and WantasticMesh must not independently change the same channel, station steering or transmit power. Integration begins with observation. Actions need explicit ownership, capability checks, deadlines, readback and rollback.')
section('Forwarding remains a separate choice','AP/STA backhaul, vendor EasyMesh and Linux 802.11s are different integration paths. The observed T2 driver advertises AP and managed modes, but no mesh-point mode. Missing mesh-point capability blocks 802.11s; it does not by itself block AP/STA operation.')
section('A platform adapter is not a certification','Vendor command FIFOs expose a limited trigger surface. Exact commands, response semantics and failure behavior need verification on each firmware build. Matching package names alone does not establish IEEE 1905 or EasyMesh conformance.')

title('PLATFORM EVIDENCE  /  03','T2 capability baseline','Distinguish a supported build target from a qualified wireless deployment.')
table([('Architecture / kernel','Observed AArch64, IPQ95xx OpenWrt snapshot and Linux 5.4.213. Exact QSDK release lineage remains unverified.'),('Radio interface modes','AP, AP/VLAN, managed and monitor observed. No mesh-point mode advertised.'),('Vendor components','QCA EasyMesh, IEEE 1905 libraries, hostapd, supplicant and wireless driver packages present.'),('Service state','Latest recorded observation found ezmesh on T2-B; earlier notes recorded it disabled. Fresh state capture is required before migration.'),('ARM64 userspace','Pure-Go static build succeeds. Current adapters still require paired-device RF and long-duration validation.'),('MLO / EHT','Earlier T2 notes record EHT160 and AP mode 11BEA_EHT160 4x4. Current-build EHT readback and active MLO remain to be verified.'),('Vendor candidate','Four supplied IPKs packaged unchanged with hashes and metadata. No driver installation performed.')])
section('Dependency compatibility gate','The supplied hostapd/supplicant candidate requires libopenssl3; observed firmware contains libopenssl1.1. Kernel packages also require cfg80211-internal and additional QCA modules. A version string of 5.4.213 does not prove matching vermagic, symbol versions or firmware ABI.')
section('License boundary','Project-authored userspace is MIT licensed. A full-stack distribution contains separately licensed components. Preserve original licenses, notices and applicable source obligations; do not describe the complete vendor stack as MIT.')

title('WIRELESS GENERATION  /  04','Wi-Fi 7: verify the link','EHT should be used when both peers and the platform permit it. Proximity is only one input.')
para('A nearby pair of devices may still operate with 802.11ax/HE if the AP configuration, supplicant, radio mode or firmware does not enable EHT. A 160 MHz channel can carry Wi-Fi 7; 320 MHz operation and MLO are separate capabilities and must not be inferred from an EHT label.')
section('Historical EHT and the current dashboard','Earlier device notes record EHT160 and AP mode 11BEA_EHT160 4x4. This establishes a historical working configuration, not the present mode. The displayed link is labeled probable, 6595 MHz, 160 MHz, center 6665 MHz, and 802.11ax. Capacity of 480 Mbps is explicitly a MAC-efficiency estimate; the 10 m distance is a path-loss estimate. These values are not measured application goodput or verified range.')
table([('Capability','Record per-radio EHT support, supported modes, regulatory channels and interface-combination limits.'),('Configuration','Inspect root backhaul BSS and station configuration. Determine whether EHT is enabled or disabled and whether the hostapd/supplicant build supports it.'),('Negotiation','Read station and association status from both peers. Prefer explicit EHT/HE rate metadata over band or channel-width inference.'),('Traffic evidence','Generate repeatable traffic and capture rate, MCS, spatial streams, width, retries, loss and application goodput together.'),('Fallback','Keep a working HE connection if EHT cannot be negotiated; expose the reason or unknown status instead of inventing a Wi-Fi 7 label.')])
section('Connection readback and close-range benchmark','Run wmeshd backhaul status -if wmbhsta0. The CLI reports explicit supplicant wifi_generation; missing data stays unknown. Use a measured separation and documented antenna arrangement. Keep power and regulatory settings recorded. Compare HE and EHT only when both configurations are supported and confirmed by readback. Report warm-up time and repeated trials; a strong RSSI alone does not prove higher throughput.')

title('RESILIENCE & SECURITY  /  05','Trust, recover, reconcile','Fast recovery must preserve authority, prevent loops and retain useful local service.')
section('Authenticated control','The control plane uses AES-256-GCM and independently provisioned per-node control keys. Boot-bound keying, sequence handling and challenge correlation protect the exchange against replay. Wireless credentials are separate from the per-node control credentials. Keep secret files restricted and exclude them from benchmark artifacts.')
section('Bounded state and liveness','The implementation has bounded controller state, retries, discovery backoff and stale-link handling. A software simulation exercises 512 agents and adverse message conditions. This proves selected software behaviors; it does not establish physical radio capacity or multi-hop data-plane behavior.')
section('Recovery is a data-plane obligation','A controller becoming unreachable must not unnecessarily terminate working local forwarding. Local repair requires a supported forwarding path and an alternate route. A physical partition with no surviving connection cannot carry traffic between its components. Reconnection must reconcile state without stale policy overwrites.')
table([('Failure injection','Observe and record'),('Controller stopped','Local client continuity, stale policy expiry, reconnection behavior'),('Backhaul blocked','Loss duration, alternate path selection, loops and blackholes'),('Node reboot / partition','Boot identity, replay rejection, topology reconciliation'),('Invalid control input','Authentication rejection, parser bounds, CPU/memory stability'),('Repeated link flaps','Convergence distribution and hysteresis; no endless oscillation')])
para('Security and recovery qualification require adversarial device testing in addition to unit tests. No claim of independent certification or exhaustive security audit is made.',small)

title('AIRTIME CONTROL  /  06','Adaptive PTMP scheduling','A measured policy for relative station service; deterministic TDMA is a separate research goal.')
para('The implemented PTMP planner samples station traffic and radio counters, computes bounded relative weights and submits them through standard nl80211 when supported. Hostapd and firmware retain association, rate control, aggregation, retransmission and regulatory responsibilities.')
table([('Inputs','Byte deltas, packet/retry/failure counters, rate, signal, inactivity and available airtime fields'),('Default bounds','Minimum 64; base 256; maximum 1024'),('Stability controls','8 percent hysteresis and 25 percent per-epoch slew limit'),('Scale bound','Up to 512 station outputs, normalized independently per AP'),('Actuation','Write station weight; require matching readback; attempt rollback of earlier changes after an epoch failure'),('Device status','T2 enforcement and service improvement remain unverified; feature disabled by default')])
section('Readback is necessary, not sufficient','A returned weight confirms a control value. It does not prove the firmware enforces the intended scheduling share. Compare observed airtime and per-client goodput under sustained contention, including slow clients, hidden nodes and mixed traffic.')
section('What strict TDMA would require','Deterministic slots need a supported MAC/firmware timing mechanism, synchronization and guard-time design, admission control, coexistence behavior and measured tail latency. The current weight controller does not provide synchronized microsecond slots or coordinated client clocks.')
para('Implementation detail and operator commands: docs/PTMP-AIRTIME-PAPER.md. Apply only on a test AP with a separate management path and a demonstrated restoration procedure.',small)

title('BENCHMARK METHODOLOGY  /  07','Prove the replacement','Compare on identical hardware, controlled configurations and reproducible traffic.')
para('Use stock QCA EasyMesh as the primary baseline. Compare any additional licensed baseline only when its build and configuration are available. Record failures and unavailable features explicitly. Never substitute an estimated dashboard capacity for measured traffic.')
table([('Topology stages','Two-node baseline; four-node diamond for alternate paths; eleven-node chain for ten physical hops.'),('Lab separation','Wired management and traffic endpoints independent of the tested wireless path; record any wired bypass.'),('Traffic matrix','TCP upload/download and bidirectional load; UDP load sweep; small-packet latency under load; concurrent clients.'),('Radio controls','Match channel, width, power, security, antennas, firmware, clients and negotiated HE/EHT mode. Record interference.'),('Run procedure','Proposed initial protocol: 30 s warm-up, 180 s measurement, at least five repetitions per condition. Randomize baseline/candidate order.'),('Metrics','Goodput, loss, jitter, p50/p95/p99 latency, airtime, retries, recovery outage, CPU, RSS and control bytes.'),('Evidence package','Timestamped raw logs, source commit, binary hashes, package manifests, configuration with secrets removed, topology and traffic commands.')])
section('Acceptance before experimentation','Pre-register limits for throughput regression, latency, loss and recovery before seeing candidate results. Thresholds depend on the client service requirement and baseline variability; no numerical performance threshold has yet been validated for this product.')
para('Report every repetition and uncertainty across runs. Analyze latency distributions with a stated method. A success in software simulation or a two-node lab is not a ten-hop qualification.',small)

title('DEPLOYMENT & QUALIFICATION  /  08','Release with evidence','A small userspace installer and separately qualified platform packages.')
section('Release pipeline','GitHub Actions is configured to test and vet the Go source, build ARM64 archives, produce checksums and GitHub provenance, and create a draft release for version tags. Local builds and checks pass; hosted workflow execution and a published release are not yet established.')
section('Installer behavior','The bootstrap checks AArch64 and Qualcomm IPQ/OpenWrt metadata, downloads a userspace archive, verifies its SHA-256 checksum, preserves existing configuration and saves the previous binary. It does not automatically restart the daemon. Checksums detect corruption; on-device attestation verification is not implemented.')
section('Platform bundle','The supplied vendor IPKs are preserved unchanged in a local integration candidate. Its manifest records dependencies, architecture and file hashes. Installation is gated on dependency closure, exact driver ABI, firmware pairing and a tested recovery path. Public CI currently packages original userspace only.')
table([('Qualification stage','Exit evidence'),('1 / Platform','Hardware identity, packages, regulatory and interface capabilities captured'),('2 / Two-node service','Current binary associates, carries client traffic and survives controlled failures'),('3 / Recovery','Four-node alternate path restores service without persistent loops'),('4 / Scale','Eleven-node chain and concurrent-load trials pass agreed thresholds'),('5 / Interoperability','Required EasyMesh behaviors and mixed-vendor cases verified'),('6 / Publication','Raw measurements, limitations, hashes and validated release profile published')])

title('REFERENCES & STATUS  /  09','Traceable engineering','Source documents and evidence boundaries for revision 0.1.')
refs=[('IEEE 1905.1','Standard record: standards.ieee.org/ieee/1905.1/4995/'),('EasyMesh association','PDCA: Practical Dynamic Client Association in Wi-Fi Mesh Networks Using EasyMesh. IEEE ICC 2025. DOI: 10.1109/ICC52391.2025.11161355'),('Multi-radio routing','Software-defined networking-based adaptive routing for multi-hop multi-frequency wireless mesh. IEEE TVT 2021. DOI: 10.1109/TVT.2021.3116266'),('Scheduling research','A Self-Healing Mesh Network without Global-Time Synchronization. arXiv:2401.15168. LoRa implementation; not direct Wi-Fi/T2 evidence.'),('Project technical sources','docs/FEATURES.md; docs/SECURITY.md; docs/PTMP-AIRTIME-PAPER.md; docs/RELEASES.md'),('Target research','research/QSDK-EASYMESH-T2-INTEGRATION.md; research/DEVICE-BASELINE.md; research/VENDOR-IPC.md')]
table(refs)
section('Literature review boundary','The research review used accessible abstracts, institutional records and public documentation. Paywalled papers were not read in full. Their algorithms and performance claims are not reproduced or treated as T2 benchmark results.')
section('Evidence at publication','Local Go tests and vet passed. ARM64 release archive and local vendor-bundle integrity were checked. Historical T2 notes record EHT160. Current Wi-Fi 7 mode, adapter performance, driver scheduling enforcement, ten-hop forwarding and replacement interoperability still require fresh device evidence.')
section('Document identity','WantasticMesh engineering draft, revision 0.1, 13 November 2026. Original project code is MIT licensed; platform components retain their own licenses. Rebuild this paper with tools/build-paper.py using ReportLab. The document deliberately contains no invented performance charts.')
c.save();(ROOT/'docs/papers/WantasticMesh-T2-Technical-Paper.md').write_text('\n'.join(source))
print(OUT)

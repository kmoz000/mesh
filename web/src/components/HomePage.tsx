import { onMount, onCleanup } from 'solid-js';
import { A } from '@solidjs/router';
import { onPage, setHandoff } from '../engine/index';
import { initSpectrum, type SpectrumHandle } from '../motion/spectrum';
import { readout, fmtMHz } from '../motion/readout';
import { ScrollTrigger } from '../engine/index';

export function HomePage() {
  let heroRef: HTMLElement | undefined;
  let canvasRef: HTMLCanvasElement | undefined;
  let spectrum: SpectrumHandle | undefined;

  onMount(() => {
    if (!heroRef || !canvasRef) return;

    spectrum = initSpectrum(canvasRef);

    onPage(heroRef, (ctx) => {
      ScrollTrigger.create({
        trigger: heroRef,
        start: 'top top',
        end: 'bottom top',
        scrub: 0.5,
        onUpdate: (self) => {
          spectrum?.setProgress(self.progress);
        },
      });

      return () => {
        spectrum?.destroy();
        spectrum = undefined;
      };
    });
  });

  onCleanup(() => {
    spectrum?.destroy();
    spectrum = undefined;
  });

  return (
    <>
      <section class="hero" ref={heroRef}>
        <div class="hero__stage">
          <canvas class="hero__canvas" ref={canvasRef} />
          <div class="hero__content">
            <h1 class="hero__headline" data-split="lines" data-intro>
              Self-Healing
              <br />
              Wi-Fi Mesh
            </h1>
            <p class="hero__sub" data-reveal="up" data-delay="0.2">
              Full-stack control plane for Qualcomm multi-radio devices.
              <br />
              Go daemon. C kernel modules. 6 GHz backhaul.
            </p>
            <div class="hero__chip" data-reveal="fade" data-delay="0.4">
              <span>{fmtMHz(readout().freq)}</span>
              <span class="sep">/</span>
              <span>{readout().bw} MHz</span>
              <span class="sep">/</span>
              <span class={readout().locked ? 'locked' : ''}>
                {readout().locked ? 'LOCKED' : readout().phase.toUpperCase()}
              </span>
            </div>
          </div>
        </div>
      </section>

      <section class="readout-band" data-reveal="up">
        <div class="readout-band__item">
          <div class="readout-band__value" data-counter data-counter-end="6595">0</div>
          <div class="readout-band__label">Center Freq MHz</div>
        </div>
        <div class="readout-band__item">
          <div class="readout-band__value" data-counter data-counter-end="160">0</div>
          <div class="readout-band__label">Channel Width MHz</div>
        </div>
        <div class="readout-band__item">
          <div class="readout-band__value">&lt;0.5s</div>
          <div class="readout-band__label">Failure Detection</div>
        </div>
        <div class="readout-band__item">
          <div class="readout-band__value">Wi-Fi 7</div>
          <div class="readout-band__label">802.11be MLO</div>
        </div>
      </section>

      <section class="cards-section">
        <h2 class="cards-section__title" data-reveal="up">System Status</h2>
        <div class="cards-grid">
          <div class="card" data-reveal="up" data-stagger="0.1">
            <span class="card__status card__status--proven">Proven</span>
            <h3 class="card__title">6 GHz WPA3 Backhaul</h3>
            <div class="card__body">
              160 MHz channel on UNII-5. WPA3-SAE mesh peering with 802.11s/HWMP.
              Measured 940 Mbps single-stream TCP on T2 hardware.
            </div>
          </div>
          <div class="card" data-reveal="up" data-stagger="0.1">
            <span class="card__status card__status--proven">Proven</span>
            <h3 class="card__title">Go Daemon + C Kernel</h3>
            <div class="card__body">
              wmeshd orchestrates mesh topology. Custom nl80211 commands, TPACKET_V3 ring,
              genetlink chardev, vendor IE injection. Full stack from userspace to driver.
            </div>
          </div>
          <div class="card" data-reveal="up" data-stagger="0.1">
            <span class="card__status card__status--proven">Proven</span>
            <h3 class="card__title">MLO at Runtime</h3>
            <div class="card__body">
              Multi-Link Operation configured via wmeshd at runtime, bypassing
              vendor-config limitations. Dual 2.4+5 GHz links with 6 GHz backhaul.
            </div>
          </div>
          <div class="card" data-reveal="up" data-stagger="0.1">
            <span class="card__status card__status--progress">In Progress</span>
            <h3 class="card__title">Neural Steering</h3>
            <div class="card__body">
              Client steering via BTM frames with neural network load prediction.
              CMD_FRAME injection through custom kernel module.
            </div>
          </div>
          <div class="card" data-reveal="up" data-stagger="0.1">
            <span class="card__status card__status--progress">In Progress</span>
            <h3 class="card__title">Controller AP</h3>
            <div class="card__body">
              Automatic controller election and AP bring-up. Mesh forms
              without manual configuration on any QSDK 12+ device.
            </div>
          </div>
          <div class="card" data-reveal="up" data-stagger="0.1">
            <span class="card__status card__status--pending">Planned</span>
            <h3 class="card__title">PTMP Airtime</h3>
            <div class="card__body">
              Fair airtime scheduling for point-to-multipoint topologies.
              Prevents single-client starvation on shared backhaul links.
            </div>
          </div>
        </div>
      </section>

      <section class="section">
        <h2 class="section__title" data-reveal="up">Documentation</h2>
        <p class="section__desc" data-reveal="up">
          Architecture guides, kernel-stack internals, Wi-Fi 7 implementation details,
          and the T2 technical paper.
        </p>
        <div class="quick-links">
          <A href="/docs/documentation" class="quick-link" data-reveal="up" data-stagger="0.08">
            <div class="quick-link__title">Overview</div>
            <div class="quick-link__desc">Architecture and system design</div>
          </A>
          <A href="/docs/features" class="quick-link" data-reveal="up" data-stagger="0.08">
            <div class="quick-link__title">Feature Matrix</div>
            <div class="quick-link__desc">What's proven, what's next</div>
          </A>
          <A href="/docs/custom-kernel-stack" class="quick-link" data-reveal="up" data-stagger="0.08">
            <div class="quick-link__title">Kernel Stack</div>
            <div class="quick-link__desc">nl80211, TPACKET_V3, genetlink</div>
          </A>
          <A href="/docs/wifi7" class="quick-link" data-reveal="up" data-stagger="0.08">
            <div class="quick-link__title">Wi-Fi 7</div>
            <div class="quick-link__desc">802.11be MLO implementation</div>
          </A>
          <A href="/docs/papers/wantasticmesh-t2-technical-paper" class="quick-link" data-reveal="up" data-stagger="0.08">
            <div class="quick-link__title">T2 Technical Paper</div>
            <div class="quick-link__desc">Full research and validation</div>
          </A>
          <A href="/install" class="quick-link" data-reveal="up" data-stagger="0.08">
            <div class="quick-link__title">Install</div>
            <div class="quick-link__desc">Deploy on your QSDK device</div>
          </A>
        </div>
      </section>
    </>
  );
}

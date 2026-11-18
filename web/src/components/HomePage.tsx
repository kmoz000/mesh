import { onMount, onCleanup } from 'solid-js';
import { A } from '@solidjs/router';
import { onPage } from '../engine/index';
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
    spectrum.setProgress(1);

    onPage(heroRef, () => {
      ScrollTrigger.create({
        trigger: heroRef,
        start: 'top top',
        end: 'bottom top',
        onUpdate: (self) => {
          if (canvasRef) {
            canvasRef.style.opacity = `${1 - self.progress * 0.6}`;
          }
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
        <canvas class="hero__canvas" ref={canvasRef} />
        <div class="hero__content">
          <p class="hero__eyebrow" data-reveal="up">Wi-Fi Mesh Control Plane</p>
          <h1 class="hero__headline" data-reveal="up" data-delay="0.05">
            Self-healing mesh<br />for Qualcomm routers
          </h1>
          <p class="hero__sub" data-reveal="up" data-delay="0.1">
            One binary on any QSDK 12+ multi-radio device. The APs discover
            each other over 6&nbsp;GHz, form a mesh, and reroute around
            failures in under half a second.
          </p>
          <div class="hero__actions" data-reveal="up" data-delay="0.15">
            <A href="/install" class="btn btn--primary" data-fill>
              <span class="btn__fill" />
              Install
            </A>
            <A href="/docs/papers/wantasticmesh-t2-technical-paper" class="btn btn--outline">
              Read the paper
            </A>
          </div>
          <div class="hero__chip" data-reveal="fade" data-delay="0.2">
            <span>{fmtMHz(readout().freq)}</span>
            <span class="sep">/</span>
            <span>{readout().bw}&nbsp;MHz BW</span>
            <span class="sep">/</span>
            <span class={readout().locked ? 'locked' : ''}>
              {readout().locked ? 'LOCKED' : readout().phase.toUpperCase()}
            </span>
          </div>
        </div>
      </section>

      <section class="stats" data-reveal="up">
        <div class="stats__item">
          <div class="stats__value">6 GHz</div>
          <div class="stats__label">Backhaul band</div>
        </div>
        <div class="stats__item">
          <div class="stats__value">160 MHz</div>
          <div class="stats__label">Channel width</div>
        </div>
        <div class="stats__item">
          <div class="stats__value">&lt;0.5s</div>
          <div class="stats__label">Failover time</div>
        </div>
        <div class="stats__item">
          <div class="stats__value">Wi-Fi 7</div>
          <div class="stats__label">802.11be MLO</div>
        </div>
      </section>

      <section class="feature-section">
        <div class="feature-section__header">
          <h2 class="feature-section__title" data-reveal="up">What it does</h2>
          <p class="feature-section__desc" data-reveal="up">
            WantasticMesh replaces vendor mesh stacks with a single daemon that
            handles topology, steering, and radio configuration across all
            your APs.
          </p>
        </div>
        <div class="features-grid">
          <div class="feature" data-reveal="up">
            <div class="feature__icon">
              <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
                <path d="M12 2L2 7l10 5 10-5-10-5zM2 17l10 5 10-5M2 12l10 5 10-5" />
              </svg>
            </div>
            <h3 class="feature__title">Full-stack control</h3>
            <p class="feature__body">
              Go daemon for orchestration. C kernel modules for
              nl80211 commands, TPACKET_V3 capture,
              and frame injection.
            </p>
          </div>
          <div class="feature" data-reveal="up">
            <div class="feature__icon">
              <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
                <path d="M5 12.55a11 11 0 0 1 14.08 0M1.42 9a16 16 0 0 1 21.16 0M8.53 16.11a6 6 0 0 1 6.95 0M12 20h.01" />
              </svg>
            </div>
            <h3 class="feature__title">6 GHz WPA3 backhaul</h3>
            <p class="feature__body">
              160 MHz on UNII-5 with WPA3-SAE mesh peering.
              802.11s path selection. 940 Mbps measured
              on T2 hardware.
            </p>
          </div>
          <div class="feature" data-reveal="up">
            <div class="feature__icon">
              <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
                <path d="M13 2L3 14h9l-1 8 10-12h-9l1-8z" />
              </svg>
            </div>
            <h3 class="feature__title">Self-healing</h3>
            <p class="feature__body">
              Sub-500ms failure detection via nl80211 events.
              Automatic rerouting through surviving mesh paths.
            </p>
          </div>
          <div class="feature" data-reveal="up">
            <div class="feature__icon">
              <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
                <rect x="2" y="3" width="20" height="14" rx="2" />
                <path d="M8 21h8M12 17v4" />
              </svg>
            </div>
            <h3 class="feature__title">MLO at runtime</h3>
            <p class="feature__body">
              Wi-Fi 7 Multi-Link Operation configured at runtime.
              Dual 2.4+5 GHz fronthaul with 6 GHz backhaul.
            </p>
          </div>
          <div class="feature" data-reveal="up">
            <div class="feature__icon">
              <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
                <circle cx="12" cy="12" r="3" />
                <path d="M12 1v6M12 17v6M4.22 4.22l4.24 4.24M15.54 15.54l4.24 4.24M1 12h6M17 12h6M4.22 19.78l4.24-4.24M15.54 8.46l4.24-4.24" />
              </svg>
            </div>
            <h3 class="feature__title">Neural steering</h3>
            <p class="feature__body">
              Client band steering via BTM frames with neural network
              load prediction. Steers to the least-loaded radio.
            </p>
          </div>
          <div class="feature" data-reveal="up">
            <div class="feature__icon">
              <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
                <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" />
              </svg>
            </div>
            <h3 class="feature__title">WPA3 everywhere</h3>
            <p class="feature__body">
              SAE on every link. OWE on open guest networks.
              No PSK fallback. Keys rotate automatically.
            </p>
          </div>
        </div>
      </section>

      <section class="cta-section" data-reveal="up">
        <h2 class="cta-section__title">Built for ISPs and network installers</h2>
        <p class="cta-section__desc">
          Deploy on Qualcomm IPQ routers running QSDK 12+ or OpenWrt.
          One curl command installs the daemon. The mesh forms itself.
        </p>
        <div class="cta-section__actions">
          <A href="/install" class="btn btn--primary" data-fill>
            <span class="btn__fill" />
            Get started
          </A>
          <A href="/docs/documentation" class="btn btn--outline">
            Documentation
          </A>
        </div>
      </section>
    </>
  );
}

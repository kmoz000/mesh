import { Show } from 'solid-js';
import { A } from '@solidjs/router';
import { getDoc } from '../docs';

export function HomePage() {
  const featuresDoc = () => getDoc('features', 'docs');
  const overviewDoc = () => getDoc('documentation', 'docs');

  return (
    <div class="home-page">
      <section class="hero">
        <h1 class="hero-title">WantasticMesh</h1>
        <p class="hero-subtitle">
          Self-healing Wi-Fi mesh control plane for Qualcomm multi-radio routers.
          One binary, 6 GHz backhaul, sub-500ms failover.
        </p>
        <div class="hero-actions">
          <A href="/docs/documentation" class="btn btn--primary">
            Read the docs
          </A>
          <A href="/install" class="btn btn--secondary">
            Install
          </A>
          <A href="/docs/papers/wantasticmesh-t2-technical-paper" class="btn btn--secondary">
            Technical paper
          </A>
        </div>
        <div class="hero-stats">
          <div class="stat">
            <span class="stat-value">802.11s/HWMP</span>
            <span class="stat-label">Mesh standard</span>
          </div>
          <div class="stat">
            <span class="stat-value">6 GHz</span>
            <span class="stat-label">WPA3-SAE backhaul</span>
          </div>
          <div class="stat">
            <span class="stat-value">Wi-Fi 7</span>
            <span class="stat-label">802.11be MLO</span>
          </div>
          <div class="stat">
            <span class="stat-value">&lt;0.5s</span>
            <span class="stat-label">Failure detection</span>
          </div>
        </div>
      </section>

      <Show when={featuresDoc()}>
        {(doc) => (
          <section class="home-content">
            <article class="doc-article" innerHTML={doc().html} />
          </section>
        )}
      </Show>
    </div>
  );
}

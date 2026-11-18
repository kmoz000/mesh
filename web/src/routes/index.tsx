import { Show } from "solid-js";
import { A } from "@solidjs/router";
import { Title, Meta } from "@solidjs/meta";
import { getDoc } from "../docs";

export default function HomePage() {
  const featuresDoc = () => getDoc("features", "docs");

  return (
    <div class="home-page">
      <Title>WantasticMesh — Wi-Fi Mesh Control Plane</Title>
      <Meta name="description" content="802.11s mesh control plane for Qualcomm multi-radio routers. Single binary, 6 GHz WPA3-SAE backhaul, sub-500ms failover, Wi-Fi 7 MLO." />

      <section class="hero">
        <h1 class="hero-title">WantasticMesh</h1>
        <p class="hero-subtitle">
          802.11s mesh control plane for Qualcomm IPQ routers.
          Single binary. 6 GHz WPA3 backhaul. Sub-500 ms failover.
        </p>
        <div class="hero-actions">
          <A href="/docs/documentation" class="btn btn--primary">
            Documentation
          </A>
          <A href="/install" class="btn btn--secondary">
            Install
          </A>
          <a href="/WantasticMesh-T2-Technical-Paper.pdf" class="btn btn--secondary" target="_blank" rel="noopener">
            Technical Paper (PDF)
          </a>
        </div>
        <div class="hero-stats">
          <div class="stat">
            <span class="stat-value">802.11s</span>
            <span class="stat-label">HWMP mesh path selection</span>
          </div>
          <div class="stat">
            <span class="stat-value">6 GHz</span>
            <span class="stat-label">WPA3-SAE dedicated backhaul</span>
          </div>
          <div class="stat">
            <span class="stat-value">Wi-Fi 7</span>
            <span class="stat-label">802.11be MLO multi-link</span>
          </div>
          <div class="stat">
            <span class="stat-value">&lt; 500 ms</span>
            <span class="stat-label">Path failure detection</span>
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

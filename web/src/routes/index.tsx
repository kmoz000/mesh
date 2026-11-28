import { A } from "@solidjs/router";
import { Title, Meta } from "@solidjs/meta";

export default function HomePage() {
  return (
    <div class="home-page">
      <Title>WantasticMesh — Open-source Wi-Fi 7 mesh protocol for QSDK</Title>
      <Meta name="description" content="Open-source Wi-Fi 7 mesh control plane for Qualcomm QSDK routers. A single 6 GHz backhaul is measured on T2 hardware; MLO, wired failover and AI prediction remain experimental." />

      <section class="hero">
        <h1 class="hero-title">WantasticMesh</h1>
        <p class="hero-subtitle">
          An open-source Wi-Fi 7 mesh control plane for Qualcomm QSDK routers.
          The current T2 profile uses one measured 6 GHz WPA3-SAE backhaul.
        </p>
        <div class="hero-actions">
          <A href="/docs/documentation" class="btn btn--primary">Documentation</A>
          <A href="/install" class="btn btn--secondary">Install</A>
          <a href="https://github.com/kmoz000/mesh" class="btn btn--secondary" rel="noopener">Source and evidence</a>
        </div>
        <div class="hero-stats" aria-label="Current evidence">
          <div class="stat"><span class="stat-value">2 T2 routers</span><span class="stat-label">v0.1.0 single-link profile</span></div>
          <div class="stat"><span class="stat-value">6 GHz</span><span class="stat-label">Single 160 MHz backhaul</span></div>
          <div class="stat"><span class="stat-value">900/900</span><span class="stat-label">100 ms probes in each guarded upgrade</span></div>
          <div class="stat"><span class="stat-value">GPL-3.0</span><span class="stat-label">Open-source Go daemon</span></div>
        </div>
      </section>

      <section class="home-content doc-article" aria-labelledby="scope-title">
        <h2 id="scope-title">Supported T2 profile</h2>
        <p>
          The v0.1.0 profile runs on both reference T2 routers with a healthy single-link backhaul.
          The guarded upgrade preserved source-bound traffic in both 90-second windows.
          Deterministic rules remain the active link-health decision path.
        </p>
        <h2>Experimental capabilities</h2>
        <p>
          Multi-link operation, one-link survivor behavior, wired client failover, and alternate-parent
          recovery have simulation or isolated pilot evidence. They are not qualified as unattended
          hardware failover on this release profile.
        </p>
        <p>
          An optional compact neural predictor is implemented, but it is disabled on the T2 profile:
          the current QSDK station data lacks the duration counters required by the model.
          Synthetic training results do not establish field accuracy.
        </p>
        <p>
          Read the <a href="https://github.com/kmoz000/mesh/blob/release/candidate13-boot-guard/docs/validation/t2-candidate22-guarded-rollout-2026-11-28.md">hardware rollout evidence</a>
          {" "}and the <a href="https://github.com/kmoz000/mesh/blob/release/candidate13-boot-guard/docs/validation/t2-release-critical-path-2026-11-28.md">remaining qualification gates</a>.
        </p>
      </section>
    </div>
  );
}

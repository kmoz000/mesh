import { Title, Meta } from "@solidjs/meta";
import { CodeBlock } from "../components/CodeBlock";

export default function InstallPage() {
  return (
    <div class="install-page">
      <Title>Install — WantasticMesh</Title>
      <Meta name="description" content="Install the open-source WantasticMesh Wi-Fi mesh control plane on tested Qualcomm QSDK T2 routers. Verify the ARM64 release checksum and review the single-link support scope." />

      <h1>Install</h1>
      <p>
        <code>cameshd</code> is a static ARM64 binary. The measured release profile
        is a single 6 GHz backhaul on the Qualcomm QSDK T2 pair. Review the
        hardware and firmware requirements before installing on another router.
      </p>

      <section class="install-section">
        <h2 id="quick-install">Quick Install</h2>
        <CodeBlock
          code="curl -fsSL https://aiwifimesh.wantastic.app/install/get.sh | sh"
          language="bash"
        />
        <p class="install-note">
          Detects architecture, downloads the latest release, installs
          <code>cameshd</code> to <code>/usr/sbin/</code> on OpenWrt and
          registers the existing <code>wmeshd</code> service name.
        </p>
      </section>

      <section class="install-section">
        <h2 id="manual-install">Manual Install</h2>
        <ol class="install-steps">
          <li>
            <strong>Download</strong>
            <CodeBlock
              code="wget https://github.com/kmoz000/mesh/releases/latest/download/cameshd-linux-arm64.tar.gz"
              language="bash"
            />
          </li>
          <li>
            <strong>Extract and place the binary</strong>
            <CodeBlock
              code={`tar xzf cameshd-linux-arm64.tar.gz
install -m 0755 bin/cameshd /usr/sbin/cameshd`}
              language="bash"
            />
          </li>
          <li><strong>Configure and start</strong><p>Follow the <a href="/docs/documentation">QSDK deployment guide</a> for role, keys, AP, and service setup. Keep MLO and AI prediction disabled on the measured T2 profile.</p></li>
        </ol>
      </section>

      <section class="install-section">
        <h2 id="requirements">Requirements</h2>
        <ul>
          <li>AArch64 Qualcomm IPQ SoC (IPQ5332, IPQ9574, or compatible)</li>
          <li>QSDK 12+ or OpenWrt with cfg80211/mac80211 drivers</li>
          <li>hostapd and wpa_supplicant</li>
          <li>Linux kernel 5.4 or later</li>
        </ul>
      </section>
    </div>
  );
}

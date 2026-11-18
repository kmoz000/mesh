import { Title, Meta } from "@solidjs/meta";
import { CodeBlock } from "../components/CodeBlock";

export default function InstallPage() {
  return (
    <div class="install-page">
      <Title>Install — WantasticMesh</Title>
      <Meta name="description" content="Install wmeshd on Qualcomm IPQ routers running QSDK 12+ or OpenWrt. Single static binary, AArch64." />

      <h1>Install</h1>
      <p>
        <code>wmeshd</code> is a single static binary for AArch64 Qualcomm IPQ
        routers. Supported platforms: QSDK 12+ and OpenWrt.
      </p>

      <section class="install-section">
        <h2 id="quick-install">Quick Install</h2>
        <CodeBlock
          code="curl -fsSL https://wmesh.wantastic.app/install/get.sh | sh"
          language="bash"
        />
        <p class="install-note">
          Detects architecture, downloads the latest release, installs
          <code>wmeshd</code> to <code>/usr/bin/</code>, and registers the
          init script.
        </p>
      </section>

      <section class="install-section">
        <h2 id="manual-install">Manual Install</h2>
        <ol class="install-steps">
          <li>
            <strong>Download</strong>
            <CodeBlock
              code="wget https://wmesh.wantastic.app/releases/latest/wmeshd-linux-arm64.tar.gz"
              language="bash"
            />
          </li>
          <li>
            <strong>Extract and place the binary</strong>
            <CodeBlock
              code={`tar xzf wmeshd-linux-arm64.tar.gz
cp wmeshd /usr/bin/wmeshd
chmod +x /usr/bin/wmeshd`}
              language="bash"
            />
          </li>
          <li>
            <strong>Generate a node key</strong>
            <CodeBlock code="wmeshd keygen > /etc/wmesh/node.key" language="bash" />
          </li>
          <li>
            <strong>Start the daemon</strong>
            <CodeBlock
              code={`# Controller node
wmeshd -role controller -listen :9735

# Agent node
wmeshd -role agent -controller 10.0.0.1:9735`}
              language="bash"
            />
          </li>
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

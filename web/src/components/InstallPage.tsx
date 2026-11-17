import { CodeBlock } from './CodeBlock';

export function InstallPage() {
  return (
    <div class="install-page">
      <h1>Install WantasticMesh</h1>
      <p>
        WantasticMesh ships as a single static binary (<code>wmeshd</code>) for
        AArch64 Qualcomm IPQ routers running QSDK 12+ or OpenWrt.
      </p>

      <section class="install-section">
        <h2 id="quick-install">Quick install</h2>
        <p>Run this on your target router:</p>
        <CodeBlock
          code="curl -fsSL https://wmesh.wantastic.app/install/get.sh | sh"
          language="bash"
        />
        <p class="install-note">
          The script detects your architecture, downloads the latest release
          archive, extracts <code>wmeshd</code> to <code>/usr/bin/</code>, and
          installs the init script.
        </p>
      </section>

      <section class="install-section">
        <h2 id="manual-install">Manual install</h2>
        <ol class="install-steps">
          <li>
            <strong>Download the release archive</strong>
            <CodeBlock
              code={`# From the router (or scp from a build host)
wget https://github.com/nicewantastic/wantasticmesh/releases/latest/download/wmeshd-linux-arm64.tar.gz`}
              language="bash"
            />
          </li>
          <li>
            <strong>Extract</strong>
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
              code={`# Controller mode
wmeshd -role controller -listen :9735

# Agent mode
wmeshd -role agent -controller 10.0.0.1:9735`}
              language="bash"
            />
          </li>
        </ol>
      </section>

      <section class="install-section">
        <h2 id="requirements">Requirements</h2>
        <ul>
          <li>AArch64 (ARM64) Qualcomm IPQ router (IPQ5332, IPQ9574, etc.)</li>
          <li>QSDK 12+ or OpenWrt with cfg80211/mac80211 Wi-Fi drivers</li>
          <li>hostapd and wpa_supplicant installed (for radio management)</li>
          <li>Linux 5.4+ kernel</li>
        </ul>
      </section>

      <section class="install-section">
        <h2 id="build-from-source">Build from source</h2>
        <CodeBlock
          code={`git clone https://github.com/nicewantastic/wantasticmesh.git
cd wantasticmesh
GOOS=linux GOARCH=arm64 go build -o wmeshd ./cmd/wmeshd`}
          language="bash"
        />
        <p>
          Cross-compilation from any Go-supported host works out of the box.
          The binary is fully static with no CGo dependencies.
        </p>
      </section>
    </div>
  );
}

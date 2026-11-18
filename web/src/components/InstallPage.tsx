import { onMount } from 'solid-js';
import { onPage } from '../engine/index';
import { CodeBlock } from './CodeBlock';

export function InstallPage() {
  let pageRef: HTMLDivElement | undefined;

  onMount(() => {
    if (pageRef) onPage(pageRef);
  });

  return (
    <div class="install-page" ref={pageRef}>
      <h1 data-split="lines" data-intro>Install WantasticMesh</h1>
      <p data-reveal="up">
        WantasticMesh ships as a single static binary (<code>wmeshd</code>) for
        AArch64 Qualcomm IPQ routers running QSDK 12+ or OpenWrt.
      </p>

      <div class="install-hero-cmd" data-reveal="up" data-delay="0.1">
        <code>curl -fsSL https://wmesh.wantastic.app/install/get.sh | sh</code>
        <button
          class="btn"
          data-fill
          onClick={() => {
            navigator.clipboard.writeText('curl -fsSL https://wmesh.wantastic.app/install/get.sh | sh');
          }}
        >
          <span class="btn__fill" />
          Copy
        </button>
      </div>

      <section>
        <h2 id="manual-install" data-reveal="up">Manual install</h2>
        <ol style={{ 'padding-left': '1.5em' }}>
          <li data-reveal="up">
            <strong style={{ display: 'block', 'margin-bottom': '0.5em' }}>Download the release archive</strong>
            <CodeBlock
              code="wget https://wmesh.wantastic.app/releases/latest/wmeshd-linux-arm64.tar.gz"
              language="bash"
            />
          </li>
          <li data-reveal="up">
            <strong style={{ display: 'block', 'margin-bottom': '0.5em' }}>Extract</strong>
            <CodeBlock
              code={`tar xzf wmeshd-linux-arm64.tar.gz
cp wmeshd /usr/bin/wmeshd
chmod +x /usr/bin/wmeshd`}
              language="bash"
            />
          </li>
          <li data-reveal="up">
            <strong style={{ display: 'block', 'margin-bottom': '0.5em' }}>Generate a node key</strong>
            <CodeBlock code="wmeshd keygen > /etc/wmesh/node.key" language="bash" />
          </li>
          <li data-reveal="up">
            <strong style={{ display: 'block', 'margin-bottom': '0.5em' }}>Start the daemon</strong>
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

      <section>
        <h2 id="requirements" data-reveal="up">Requirements</h2>
        <ul data-reveal="up">
          <li>AArch64 (ARM64) Qualcomm IPQ router (IPQ5332, IPQ9574, etc.)</li>
          <li>QSDK 12+ or OpenWrt with cfg80211/mac80211 Wi-Fi drivers</li>
          <li>hostapd and wpa_supplicant installed (for radio management)</li>
          <li>Linux 5.4+ kernel</li>
        </ul>
      </section>

      <section>
        <h2 id="architecture" data-reveal="up">Architecture</h2>
        <table class="arch-table" data-reveal="up">
          <thead>
            <tr>
              <th>Layer</th>
              <th>Component</th>
              <th>Language</th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td>Daemon</td>
              <td><code>wmeshd</code></td>
              <td>Go</td>
            </tr>
            <tr>
              <td>Kernel modules</td>
              <td>nl80211 vendor cmds, genetlink chardev</td>
              <td>C</td>
            </tr>
            <tr>
              <td>Packet capture</td>
              <td>TPACKET_V3 ring buffer</td>
              <td>C</td>
            </tr>
            <tr>
              <td>Frame injection</td>
              <td>CMD_FRAME BTM steering</td>
              <td>C</td>
            </tr>
            <tr>
              <td>Radio config</td>
              <td>hostapd + wpa_supplicant via nl80211</td>
              <td>Go / shell</td>
            </tr>
          </tbody>
        </table>
      </section>
    </div>
  );
}

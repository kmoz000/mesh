import { onMount } from 'solid-js';
import { A } from '@solidjs/router';
import { onPage } from '../engine/index';
import { CodeBlock } from './CodeBlock';

export function InstallPage() {
  let pageRef: HTMLDivElement | undefined;

  onMount(() => {
    if (pageRef) onPage(pageRef);
  });

  return (
    <div class="install-page" ref={pageRef}>
      <h1 data-reveal="up">Install</h1>
      <p class="install-page__lead" data-reveal="up">
        One command installs <code>wmeshd</code> on any AArch64 Qualcomm IPQ
        router running QSDK 12+ or OpenWrt.
      </p>

      <div class="install-cmd" data-reveal="up" data-delay="0.05">
        <div class="install-cmd__label">Quick install</div>
        <div class="install-cmd__row">
          <code>curl -fsSL https://wmesh.wantastic.app/install/get.sh | sh</code>
          <button
            class="install-cmd__copy"
            onClick={() => {
              navigator.clipboard.writeText(
                'curl -fsSL https://wmesh.wantastic.app/install/get.sh | sh',
              );
            }}
          >
            Copy
          </button>
        </div>
      </div>

      <section>
        <h2 id="what-it-does" data-reveal="up">What the installer does</h2>
        <ol class="install-steps" data-reveal="up">
          <li>Downloads the latest <code>wmeshd</code> binary for your architecture</li>
          <li>Places it at <code>/usr/bin/wmeshd</code></li>
          <li>Generates a node key at <code>/etc/wmesh/node.key</code></li>
          <li>Creates a default configuration</li>
          <li>Starts the daemon in agent mode</li>
        </ol>
      </section>

      <section>
        <h2 id="manual" data-reveal="up">Manual install</h2>
        <div class="install-manual" data-reveal="up">
          <div class="install-manual__step">
            <span class="install-manual__num">1</span>
            <div>
              <strong>Download</strong>
              <CodeBlock
                code="wget https://wmesh.wantastic.app/releases/latest/wmeshd-linux-arm64.tar.gz"
                language="bash"
              />
            </div>
          </div>
          <div class="install-manual__step">
            <span class="install-manual__num">2</span>
            <div>
              <strong>Extract and install</strong>
              <CodeBlock
                code={`tar xzf wmeshd-linux-arm64.tar.gz\ncp wmeshd /usr/bin/wmeshd\nchmod +x /usr/bin/wmeshd`}
                language="bash"
              />
            </div>
          </div>
          <div class="install-manual__step">
            <span class="install-manual__num">3</span>
            <div>
              <strong>Generate a node key</strong>
              <CodeBlock code="wmeshd keygen > /etc/wmesh/node.key" language="bash" />
            </div>
          </div>
          <div class="install-manual__step">
            <span class="install-manual__num">4</span>
            <div>
              <strong>Start</strong>
              <CodeBlock
                code={`# Controller mode\nwmeshd -role controller -listen :9735\n\n# Agent mode\nwmeshd -role agent -controller 10.0.0.1:9735`}
                language="bash"
              />
            </div>
          </div>
        </div>
      </section>

      <section>
        <h2 id="requirements" data-reveal="up">Requirements</h2>
        <div class="install-reqs" data-reveal="up">
          <div class="install-req">
            <strong>Hardware</strong>
            <span>AArch64 Qualcomm IPQ router (IPQ5332, IPQ9574, etc.)</span>
          </div>
          <div class="install-req">
            <strong>Firmware</strong>
            <span>QSDK 12+ or OpenWrt with cfg80211/mac80211</span>
          </div>
          <div class="install-req">
            <strong>Dependencies</strong>
            <span>hostapd, wpa_supplicant</span>
          </div>
          <div class="install-req">
            <strong>Kernel</strong>
            <span>Linux 5.4+</span>
          </div>
        </div>
      </section>

      <section class="install-footer" data-reveal="up">
        <p>
          Need help? Read the{' '}
          <A href="/docs/documentation">documentation</A> or the{' '}
          <A href="/docs/papers/wantasticmesh-t2-technical-paper">technical paper</A>.
        </p>
      </section>
    </div>
  );
}

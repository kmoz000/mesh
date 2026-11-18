import { createEffect, createSignal, Show, For, onCleanup } from "solid-js";
import { useParams, useLocation, A } from "@solidjs/router";
import { Title, Meta } from "@solidjs/meta";
import { getDoc, type DocEntry, type TocEntry } from "../../docs";

export default function DocPage() {
  const params = useParams<{ slug: string }>();
  const location = useLocation();
  let contentRef: HTMLDivElement | undefined;

  const category = () =>
    location.pathname.includes("/papers/") ? "papers" : "docs";

  const doc = (): DocEntry | undefined => getDoc(params.slug, category());

  createEffect(() => {
    const d = doc();
    if (!d || !contentRef) return;
    requestAnimationFrame(() => {
      const pres = contentRef!.querySelectorAll("pre");
      pres.forEach((pre) => {
        if (pre.querySelector(".copy-btn")) return;
        const wrapper = document.createElement("div");
        wrapper.className = "code-block";
        const btn = document.createElement("button");
        btn.className = "copy-btn";
        btn.textContent = "Copy";
        btn.addEventListener("click", () => {
          const code = pre.querySelector("code");
          if (code) {
            navigator.clipboard.writeText(code.textContent || "").then(() => {
              btn.textContent = "Copied!";
              setTimeout(() => (btn.textContent = "Copy"), 2000);
            });
          }
        });
        pre.parentNode!.insertBefore(wrapper, pre);
        wrapper.appendChild(btn);
        wrapper.appendChild(pre);
      });
    });
  });

  createEffect(() => {
    const hash = location.hash;
    if (hash) {
      requestAnimationFrame(() => {
        const el = document.getElementById(hash.slice(1));
        if (el) el.scrollIntoView({ behavior: "smooth", block: "start" });
      });
    }
  });

  return (
    <Show
      when={doc()}
      fallback={
        <div class="doc-not-found">
          <Title>Not Found — WantasticMesh</Title>
          <h1>Page not found</h1>
          <p>
            The document <code>{params.slug}</code> does not exist.
          </p>
          <A href="/">Back to home</A>
        </div>
      }
    >
      {(d) => (
        <div class="doc-page">
          <Title>{d().title} — WantasticMesh</Title>
          <Meta name="description" content={d().plainText.slice(0, 160)} />
          <article class="doc-article" ref={contentRef} innerHTML={d().html} />
          <Show when={d().toc.length > 2}>
            <aside class="doc-toc">
              <h4 class="toc-heading">On this page</h4>
              <ul class="toc-list">
                <For each={d().toc.filter((t: TocEntry) => t.level >= 2 && t.level <= 3)}>
                  {(entry: TocEntry) => (
                    <li class={`toc-item toc-item--${entry.level}`}>
                      <a href={`#${entry.id}`} class="toc-link">
                        {entry.text}
                      </a>
                    </li>
                  )}
                </For>
              </ul>
            </aside>
          </Show>
        </div>
      )}
    </Show>
  );
}

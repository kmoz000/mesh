import { createSignal } from 'solid-js';

interface CodeBlockProps {
  code: string;
  language?: string;
}

export function CodeBlock(props: CodeBlockProps) {
  const [copied, setCopied] = createSignal(false);

  const handleCopy = () => {
    navigator.clipboard.writeText(props.code).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    });
  };

  return (
    <div class="code-block">
      <button class="code-block__copy" onClick={handleCopy}>
        {copied() ? 'Copied!' : 'Copy'}
      </button>
      <pre>
        <code class={props.language ? `hljs language-${props.language}` : ''}>
          {props.code}
        </code>
      </pre>
    </div>
  );
}

import { useAppStore } from '../../store/app-store';
import { useEffect, useState } from 'react';
import { cn } from '@hearth/ui/lib/utils';

import { resolveLanguageId, type SyntaxLanguageId } from './language';
import ShikiWorker from './shiki-worker?worker';

interface HighlightToken {
  content: string;
  color?: string;
  fontStyle?: number;
}
interface HighlightResult {
  light: HighlightToken[][];
  dark: HighlightToken[][];
}

let worker: Worker | undefined;
let requestId = 0;
const requests = new Map<
  number,
  { resolve: (result: HighlightResult) => void; reject: (error: Error) => void }
>();

function getWorker(): Worker {
  if (worker) return worker;
  worker = new ShikiWorker();
  worker.onmessage = ({ data }: MessageEvent<HighlightResult & { id: number; error?: string }>) => {
    const pending = requests.get(data.id);
    if (!pending) return;
    requests.delete(data.id);
    if (data.error) pending.reject(new Error(data.error));
    else pending.resolve({ light: data.light, dark: data.dark });
  };
  return worker;
}

/** Highlights bounded static snippets off the Renderer main thread. */
function highlight(
  code: string,
  language: SyntaxLanguageId,
  theme: string,
): Promise<HighlightResult> {
  const id = ++requestId;
  return new Promise((resolve, reject) => {
    requests.set(id, { resolve, reject });
    getWorker().postMessage({ id, code, language, theme });
  });
}

function Tokens({ lines }: { lines: HighlightToken[][] }) {
  return (
    <>
      {lines.map((line, lineIndex) => (
        <span key={lineIndex}>
          {line.map((token, tokenIndex) => (
            <span
              key={tokenIndex}
              style={{
                color: token.color,
                fontStyle: token.fontStyle && token.fontStyle & 1 ? 'italic' : undefined,
                fontWeight: token.fontStyle && token.fontStyle & 2 ? 700 : undefined,
                textDecoration:
                  token.fontStyle && token.fontStyle & 4
                    ? 'underline'
                    : token.fontStyle && token.fontStyle & 8
                      ? 'line-through'
                      : undefined,
              }}
            >
              {token.content}
            </span>
          ))}
          {lineIndex < lines.length - 1 ? '\n' : null}
        </span>
      ))}
    </>
  );
}

/** Renders a code fence without mounting a Monaco editor or language-service worker. */
export function StaticCodeBlock({
  code,
  language,
  className,
}: {
  code: string;
  language?: string;
  className?: string;
}) {
  const theme = useAppStore((state) => state.appearance.series);
  const languageId = language ? resolveLanguageId(language) : 'text';
  const [result, setResult] = useState<HighlightResult>();
  useEffect(() => {
    let active = true;
    setResult(undefined);
    void highlight(code, languageId, theme)
      .then((next) => {
        if (active) setResult(next);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [code, languageId, theme]);
  const codeClassName = cn('code-font-size', className);
  if (!result) return <code className={codeClassName}>{code}</code>;
  return (
    <code className={codeClassName}>
      <span className="dark:hidden">
        <Tokens lines={result.light} />
      </span>
      <span className="hidden dark:inline">
        <Tokens lines={result.dark} />
      </span>
    </code>
  );
}

'use client';

import {
  type CSSProperties,
  Fragment,
  createContext,
  memo,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { agentCodeKey, cachedAgentCode, requestAgentCode } from './agent-code-resource';
import { cn } from '@hearth/ui/lib/utils';

export type AgentCodeLanguage =
  'bash' | 'diff' | 'json' | 'markdown' | 'text' | 'tsx' | 'typescript';

export interface AgentCodeToken {
  content: string;
  offset: number;
  light?: string;
  dark?: string;
}

export type AgentCodeTokenLines = AgentCodeToken[][];
/** Retained offscreen surfaces keep their text but release pending highlighting work. */
export const AgentCodeActivityContext = createContext(true);
/** The host supplies its selected family without coupling shared UI to application state. */
export const AgentCodeThemeContext = createContext('hearth');

export interface AgentCodeProps {
  code: string;
  language?: AgentCodeLanguage;
  className?: string;
}

export interface AgentCodeLineProps {
  code: string;
  tokens?: AgentCodeToken[];
  className?: string;
}

export function useAgentCodeTokens(code: string, language: AgentCodeLanguage, refresh = true) {
  const active = useContext(AgentCodeActivityContext);
  const theme = useContext(AgentCodeThemeContext);
  const key = useMemo(() => agentCodeKey(code, language, theme), [code, language, theme]);
  const [result, setResult] = useState<{
    key: string;
    code: string;
    language: AgentCodeLanguage;
    theme: string;
    lines: AgentCodeTokenLines;
  } | null>(null);
  const progressRef = useRef<{
    key: string;
    code: string;
    language: AgentCodeLanguage;
    theme: string;
    lines: AgentCodeTokenLines;
    count: number;
    complete: boolean;
  } | null>(null);

  useEffect(() => {
    if (!active) return;
    const retained = progressRef.current;
    if (retained?.key === key && retained.complete) return;
    const current = cachedAgentCode(key);
    if (!refresh && !current && retained?.key !== key) return;

    let cancelled = false;
    let frame = 0;
    const request =
      retained?.key === key
        ? { promise: Promise.resolve(retained.lines), release() {} }
        : current
          ? { promise: Promise.resolve(current), release() {} }
          : requestAgentCode(code, language, theme);
    request.promise.then((lines) => {
      if (cancelled || !lines) return;
      let progress = progressRef.current;
      if (progress?.key !== key || progress.lines !== lines) {
        progress = { key, code, language, theme, lines, count: 0, complete: false };
        progressRef.current = progress;
      }
      const apply = () => {
        if (cancelled) return;
        const start = performance.now();
        let tokens = 0;
        // Bound both token work and bookkeeping; unchanged lines are memoized below.
        do {
          tokens += lines[progress.count]?.length ?? 0;
          progress.count++;
        } while (progress.count < lines.length && tokens < 256 && performance.now() - start < 8);
        progress.complete = progress.count >= lines.length;
        setResult({ key, code, language, theme, lines: lines.slice(0, progress.count) });
        if (!progress.complete) frame = requestAnimationFrame(apply);
      };
      if (!progress.complete) frame = requestAnimationFrame(apply);
    });
    return () => {
      cancelled = true;
      cancelAnimationFrame(frame);
      request.release();
    };
  }, [active, code, key, language, refresh, theme]);

  if (result?.key === key) return result.lines;
  if (result?.theme === theme && result?.language === language && code.startsWith(result.code)) {
    return result.lines;
  }
  return null;
}

export const AgentCodeLine = memo(function AgentCodeLine({
  code,
  tokens,
  className,
}: AgentCodeLineProps) {
  if (tokens && tokens.length > 256)
    return <ProgressiveCodeLine code={code} tokens={tokens} className={className} />;
  const covered = tokens?.reduce((sum, token) => sum + token.content.length, 0) ?? 0;
  return (
    <span className={className}>
      {tokens
        ? tokens.map((token) => (
            <span
              key={token.offset}
              style={
                {
                  '--agent-code-light': token.light ?? 'currentColor',
                  '--agent-code-dark': token.dark ?? token.light ?? 'currentColor',
                } as CSSProperties
              }
              className="text-[var(--agent-code-light)] dark:text-[var(--agent-code-dark)]"
            >
              {token.content}
            </span>
          ))
        : code}
      {tokens ? code.slice(covered) : null}
    </span>
  );
});

/** A minified single line also receives a token budget instead of one unbounded React commit. */
function ProgressiveCodeLine({
  code,
  tokens,
  className,
}: AgentCodeLineProps & { tokens: AgentCodeToken[] }) {
  const active = useContext(AgentCodeActivityContext);
  const [progress, setProgress] = useState({ tokens, count: 0 });
  const count = progress.tokens === tokens ? progress.count : 0;
  useEffect(() => {
    if (!active) return;
    let frame = 0;
    let count = progress.tokens === tokens ? progress.count : 0;
    const apply = () => {
      count = Math.min(tokens.length, count + 128);
      setProgress({ tokens, count });
      if (count < tokens.length) frame = requestAnimationFrame(apply);
    };
    frame = requestAnimationFrame(apply);
    return () => cancelAnimationFrame(frame);
  }, [active, tokens]);
  const covered = tokens.slice(0, count).reduce((sum, token) => sum + token.content.length, 0);
  return (
    <span className={className}>
      {Array.from({ length: Math.ceil(count / 128) }, (_, index) => (
        <CodeTokenChunk key={index} tokens={tokens} start={index * 128} />
      ))}
      {code.slice(covered)}
    </span>
  );
}

const CodeTokenChunk = memo(function CodeTokenChunk({
  tokens,
  start,
}: {
  tokens: AgentCodeToken[];
  start: number;
}) {
  return <AgentCodeLine code="" tokens={tokens.slice(start, start + 128)} />;
});

export function AgentCode({ code, language = 'bash', className }: AgentCodeProps) {
  const tokens = useAgentCodeTokens(code, language);
  let offset = 0;
  const lines = code.split('\n').map((content) => {
    const line = { content, offset };
    offset += content.length + 1;
    return line;
  });

  return (
    <pre
      className={cn(
        'code-font-size m-0 overflow-x-auto whitespace-pre font-mono text-foreground/85',
        className,
      )}
    >
      <code>
        {lines.map((line, index) => (
          <Fragment key={line.offset}>
            <AgentCodeLine code={line.content} tokens={tokens?.[index]} />
            {index < lines.length - 1 ? '\n' : null}
          </Fragment>
        ))}
      </code>
    </pre>
  );
}

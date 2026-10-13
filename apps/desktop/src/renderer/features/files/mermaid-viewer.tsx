import { userErrorMessage } from '../../user-error-message';
import { resolveAppearance } from '../../theme/color-theme-state';
import DOMPurify from 'dompurify';
import { useEffect, useId, useRef, useState } from 'react';
import type mermaidType from 'mermaid';

import { useAppStore } from '../../store/app-store';
import { useTheme } from '../../theme/theme-provider';
import { DEFAULT_UI_FONT_FAMILY, fontFamilyStack } from '../../theme/typography-state';
import {
  readFileScrollSessionState,
  writeFileScrollSessionState,
} from './file-viewer-session-state';

let mermaidPromise: Promise<typeof mermaidType> | undefined;
let renderQueue = Promise.resolve();

function loadMermaid(): Promise<typeof mermaidType> {
  mermaidPromise ??= import('mermaid').then((module) => module.default);
  return mermaidPromise;
}

/** Serializes Mermaid's global renderer and sanitizes every generated SVG. */
export function MermaidViewer({ content, stateKey }: { content: string; stateKey?: string }) {
  const { resolvedTheme } = useTheme();
  const appearance = useAppStore((state) => state.appearance);
  const uiFontFamilies = useAppStore((state) => state.uiFontFamilies);
  const uiFontSize = useAppStore((state) => state.uiFontSize);
  const uiFontFamily = fontFamilyStack(uiFontFamilies, DEFAULT_UI_FONT_FAMILY);
  const id = useId().replaceAll(':', '_');
  const ref = useRef<HTMLDivElement>(null);
  const [error, setError] = useState<string>();

  useEffect(() => {
    let cancelled = false;
    const render = async (): Promise<void> => {
      try {
        const mermaid = await loadMermaid();
        if (cancelled) return;
        const { colors, tokens, custom } = resolveAppearance(appearance, resolvedTheme);
        mermaid.initialize({
          startOnLoad: false,
          securityLevel: 'strict',
          suppressErrorRendering: true,
          theme:
            appearance.series === 'hearth' && !custom
              ? resolvedTheme === 'dark'
                ? 'dark'
                : 'default'
              : 'base',
          htmlLabels: false,
          // Mermaid keys text measurements by the literal font family, not resolved CSS variables.
          fontFamily: uiFontFamily,
          themeVariables: {
            fontFamily: uiFontFamily,
            fontSize: `${uiFontSize}px`,
            ...(appearance.series !== 'hearth' || custom
              ? {
                  darkMode: resolvedTheme === 'dark',
                  background: colors.background,
                  mainBkg: tokens.card,
                  primaryColor: tokens.card,
                  primaryTextColor: colors.foreground,
                  primaryBorderColor: tokens.border,
                  secondaryColor: tokens.secondary,
                  tertiaryColor: tokens.accent,
                  textColor: colors.foreground,
                  lineColor: tokens['muted-foreground'],
                }
              : {}),
          },
        });
        const result = await mermaid.render(`hearth-mermaid-${id}`, content);
        if (!cancelled && ref.current) {
          ref.current.innerHTML = DOMPurify.sanitize(result.svg, { USE_PROFILES: { svg: true } });
          const restored = stateKey ? readFileScrollSessionState(stateKey) : undefined;
          if (restored) ref.current.scrollTo(restored);
          setError(undefined);
        }
      } catch (reason) {
        if (!cancelled) setError(userErrorMessage(reason, 'userErrors.diagram'));
      }
    };
    renderQueue = renderQueue.then(render, render).then(() => undefined);
    return () => {
      cancelled = true;
      if (stateKey)
        writeFileScrollSessionState(stateKey, {
          left: ref.current?.scrollLeft ?? 0,
          top: ref.current?.scrollTop ?? 0,
        });
    };
  }, [content, id, resolvedTheme, stateKey, uiFontFamily, uiFontSize, appearance]);

  if (error)
    return (
      <div className="file-scroll-surface flex h-full flex-col gap-3 overflow-auto bg-background p-4 text-foreground">
        <p className="text-sm text-destructive">{error}</p>
        <pre className="code-font-size whitespace-pre-wrap">{content}</pre>
      </div>
    );
  return (
    <div
      className="file-scroll-surface h-full overflow-auto bg-background p-6 text-foreground"
      ref={ref}
    />
  );
}

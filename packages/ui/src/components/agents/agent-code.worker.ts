import { getColorTheme, loadSyntaxTheme } from '@hearth/ui/lib/color-themes';
import { createHighlighterCore } from 'shiki/core';
import { createOnigurumaEngine } from 'shiki/engine/oniguruma';
import type { AgentCodeLanguage, AgentCodeToken, AgentCodeTokenLines } from './agent-code';

// Explicit resources keep unused theme files out of the distributed Worker bundle.
const highlighter = Promise.all([
  loadSyntaxTheme('github-light'),
  loadSyntaxTheme('github-dark'),
  import('shiki/langs/bash.mjs'),
  import('shiki/langs/diff.mjs'),
  import('shiki/langs/json.mjs'),
  import('shiki/langs/markdown.mjs'),
  import('shiki/langs/tsx.mjs'),
  import('shiki/langs/typescript.mjs'),
]).then(([light, dark, ...languages]) =>
  createHighlighterCore({
    themes: [light, dark],
    langs: languages.flatMap((language) => language.default),
    engine: createOnigurumaEngine(import('shiki/wasm')),
  }),
);

self.onmessage = async (
  event: MessageEvent<{ id: number; code: string; language: AgentCodeLanguage; theme?: string }>,
) => {
  const { id, code, language, theme } = event.data;
  try {
    const engine = await highlighter;
    const palette = getColorTheme(theme ?? 'hearth');
    const light = palette.light.syntax,
      dark = palette.dark.syntax;
    if (!engine.getLoadedThemes().includes(light))
      await engine.loadTheme(await loadSyntaxTheme(light));
    if (!engine.getLoadedThemes().includes(dark))
      await engine.loadTheme(await loadSyntaxTheme(dark));
    const lines: AgentCodeTokenLines = engine
      .codeToTokensWithThemes(code, {
        lang: language,
        themes: { light, dark },
      })
      .map((line) => {
        const result: AgentCodeToken[] = [];
        // Adjacent equal colors share one span without changing either theme or text offsets.
        for (const token of line) {
          // Inherit the host foreground for plain text so custom colors reach code blocks.
          const lightColor = token.variants.light?.color;
          const darkColor = token.variants.dark?.color;
          const light =
            lightColor === engine.getTheme(palette.light.syntax).fg ? undefined : lightColor;
          const dark =
            darkColor === engine.getTheme(palette.dark.syntax).fg ? undefined : darkColor;
          const previous = result.at(-1);
          if (
            previous &&
            previous.light === light &&
            previous.dark === dark &&
            previous.offset + previous.content.length === token.offset
          )
            previous.content += token.content;
          else result.push({ content: token.content, offset: token.offset, light, dark });
        }
        return result;
      });
    self.postMessage({ id, lines });
  } catch {
    self.postMessage({ id, error: true });
  }
};

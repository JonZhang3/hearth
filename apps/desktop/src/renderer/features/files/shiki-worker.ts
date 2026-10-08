/// <reference lib="webworker" />
import { getColorTheme, loadSyntaxTheme } from '@hearth/ui/lib/color-themes';

import githubDark from '@shikijs/themes/github-dark';
import githubLight from '@shikijs/themes/github-light';
import { createHighlighterCore } from 'shiki/core';
import { createJavaScriptRegexEngine } from 'shiki/engine/javascript';

import { LANGUAGE_LOADERS, type SyntaxLanguageId } from './language';

interface HighlightRequest {
  id: number;
  code: string;
  language: SyntaxLanguageId;
  theme?: string;
}
interface HighlightToken {
  content: string;
  color?: string;
  fontStyle?: number;
}

const MAX_STATIC_CODE_UNITS = 64 * 1024;
const loadedLanguages = new Set<SyntaxLanguageId>();
const languageLoads = new Map<SyntaxLanguageId, Promise<void>>();
const highlighterPromise = createHighlighterCore({
  themes: [githubLight, githubDark],
  langs: [],
  engine: createJavaScriptRegexEngine(),
});

/** Loads each TextMate grammar once inside the isolated highlighting worker. */
async function ensureLanguage(language: SyntaxLanguageId): Promise<void> {
  if (language === 'text' || loadedLanguages.has(language)) return;
  let loading = languageLoads.get(language);
  if (!loading) {
    loading = Promise.all([highlighterPromise, LANGUAGE_LOADERS[language]()])
      .then(async ([highlighter, module]) => {
        await highlighter.loadLanguage(...module.default);
        loadedLanguages.add(language);
      })
      .finally(() => languageLoads.delete(language));
    languageLoads.set(language, loading);
  }
  await loading;
}

function compact(
  tokens: Array<Array<{ content: string; color?: string; fontStyle?: number }>>,
): HighlightToken[][] {
  return tokens.map((line) =>
    line.map(({ content, color, fontStyle }) => ({ content, color, fontStyle })),
  );
}

self.onmessage = async ({ data }: MessageEvent<HighlightRequest>) => {
  try {
    const code = data.code.slice(0, MAX_STATIC_CODE_UNITS);
    if (data.language === 'text') {
      self.postMessage({ id: data.id, light: [[{ content: code }]], dark: [[{ content: code }]] });
      return;
    }
    await ensureLanguage(data.language);
    const highlighter = await highlighterPromise;
    const palette = getColorTheme(data.theme ?? 'hearth');
    const lightTheme = palette.light.syntax,
      darkTheme = palette.dark.syntax;
    if (!highlighter.getLoadedThemes().includes(lightTheme))
      await highlighter.loadTheme(await loadSyntaxTheme(lightTheme));
    if (!highlighter.getLoadedThemes().includes(darkTheme))
      await highlighter.loadTheme(await loadSyntaxTheme(darkTheme));
    const [light, dark] = await Promise.all([
      highlighter.codeToTokens(code, { lang: data.language, theme: lightTheme }),
      highlighter.codeToTokens(code, { lang: data.language, theme: darkTheme }),
    ]);
    // Plain text inherits the customized foreground; syntax colors stay theme-specific.
    const inheritForeground = (result: typeof light, theme: string) =>
      compact(result.tokens).map((line) =>
        line.map((token) => ({
          ...token,
          color: token.color === highlighter.getTheme(theme).fg ? undefined : token.color,
        })),
      );
    self.postMessage({
      id: data.id,
      light: inheritForeground(light, lightTheme),
      dark: inheritForeground(dark, darkTheme),
    });
  } catch (error) {
    self.postMessage({
      id: data.id,
      error: error instanceof Error ? error.message : String(error),
    });
  }
};

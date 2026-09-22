/// <reference lib="webworker" />

import githubDark from '@shikijs/themes/github-dark';
import githubLight from '@shikijs/themes/github-light';
import { createHighlighterCore } from 'shiki/core';
import { createJavaScriptRegexEngine } from 'shiki/engine/javascript';

import { LANGUAGE_LOADERS, type SyntaxLanguageId } from './language';

interface HighlightRequest {
  id: number;
  code: string;
  language: SyntaxLanguageId;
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
    const [light, dark] = await Promise.all([
      highlighter.codeToTokens(code, { lang: data.language, theme: 'github-light' }),
      highlighter.codeToTokens(code, { lang: data.language, theme: 'github-dark' }),
    ]);
    self.postMessage({ id: data.id, light: compact(light.tokens), dark: compact(dark.tokens) });
  } catch (error) {
    self.postMessage({
      id: data.id,
      error: error instanceof Error ? error.message : String(error),
    });
  }
};

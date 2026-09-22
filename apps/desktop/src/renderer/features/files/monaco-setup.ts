import { loader } from '@monaco-editor/react';
import { textmateThemeToMonacoTheme } from '@shikijs/monaco';
import githubDark from '@shikijs/themes/github-dark';
import githubLight from '@shikijs/themes/github-light';
import {
  EncodedTokenMetadata,
  FontStyle,
  INITIAL,
  type StateStack,
} from '@shikijs/vscode-textmate';
import { createHighlighterCore } from 'shiki/core';
import { createJavaScriptRegexEngine } from 'shiki/engine/javascript';
import type * as MonacoApi from 'monaco-editor';
import 'monaco-editor/editor/contrib/clipboard/browser/clipboard.js';
import * as monacoRuntime from 'monaco-editor/editor/editor.api.js';
import editorWorker from 'monaco-editor/editor/editor.worker.js?worker';
import 'monaco-editor/features/codicon/register.js';
import 'monaco-editor/features/find/register.js';

import { LANGUAGE_LOADERS, type SyntaxLanguageId } from './language';

export const MONACO_LIGHT_THEME = 'github-light';
export const MONACO_DARK_THEME = 'github-dark';
export const monaco = monacoRuntime as typeof MonacoApi;

const TOKENIZE_MAX_LINE_LENGTH = 20_000;
const TOKENIZE_TIME_LIMIT_MS = 100;
const languageLoads = new Map<SyntaxLanguageId, Promise<void>>();
const colorMap: string[] = [];
const colorStyleToScope = new Map<string, string>();

class TokenizerState implements MonacoApi.languages.IState {
  constructor(readonly ruleStack: StateStack) {}
  clone(): TokenizerState {
    return new TokenizerState(this.ruleStack);
  }
  equals(other: MonacoApi.languages.IState): boolean {
    return other instanceof TokenizerState && other.ruleStack === this.ruleStack;
  }
}

globalThis.MonacoEnvironment = {
  getWorker: () => new editorWorker(),
};
loader.config({ monaco });

const highlighterPromise = createHighlighterCore({
  themes: [githubLight, githubDark],
  langs: [],
  engine: createJavaScriptRegexEngine(),
});

const setupPromise = highlighterPromise.then((highlighter) => {
  const themes = [MONACO_LIGHT_THEME, MONACO_DARK_THEME] as const;
  const themeRules = new Map<string, MonacoApi.editor.IStandaloneThemeData>();
  for (const themeName of themes) {
    const theme = textmateThemeToMonacoTheme(
      highlighter.getTheme(themeName),
    ) as MonacoApi.editor.IStandaloneThemeData;
    theme.colors = {
      ...theme.colors,
      'scrollbar.shadow': '#00000000',
    };
    themeRules.set(themeName, theme);
    monaco.editor.defineTheme(themeName, theme);
  }

  const nativeSetTheme = monaco.editor.setTheme.bind(monaco.editor);
  monaco.editor.setTheme = (themeName: string): void => {
    if (themeName === MONACO_LIGHT_THEME || themeName === MONACO_DARK_THEME) {
      const active = highlighter.setTheme(themeName);
      colorMap.splice(0, colorMap.length, ...active.colorMap);
      colorStyleToScope.clear();
      for (const rule of themeRules.get(themeName)?.rules ?? []) {
        const foreground = normalizeColor(rule.foreground);
        if (!foreground) continue;
        const key = colorStyleKey(foreground, normalizeFontStyle(rule.fontStyle));
        if (!colorStyleToScope.has(key)) colorStyleToScope.set(key, rule.token);
      }
    }
    nativeSetTheme(themeName);
  };
  monaco.editor.setTheme(MONACO_LIGHT_THEME);
  return highlighter;
});

function normalizeColor(color?: string): string | undefined {
  if (!color) return undefined;
  const value = color.startsWith('#') ? color.slice(1) : color;
  return value.length === 3 || value.length === 4
    ? value
        .split('')
        .map((character) => character + character)
        .join('')
        .toLowerCase()
    : value.toLowerCase();
}

function normalizeFontStyle(fontStyle?: string): string {
  if (!fontStyle) return '';
  const styles = new Set(
    fontStyle.split(/[\s,]+/).map((value) => (value === 'line-through' ? 'strikethrough' : value)),
  );
  return ['italic', 'bold', 'underline', 'strikethrough']
    .filter((value) => styles.has(value))
    .join(' ');
}

function fontStyleFromBits(fontStyle: number): string {
  if (fontStyle <= FontStyle.None) return '';
  return [
    fontStyle & FontStyle.Italic ? 'italic' : '',
    fontStyle & FontStyle.Bold ? 'bold' : '',
    fontStyle & FontStyle.Underline ? 'underline' : '',
    fontStyle & FontStyle.Strikethrough ? 'strikethrough' : '',
  ]
    .filter(Boolean)
    .join(' ');
}

function colorStyleKey(color: string, fontStyle: string): string {
  return fontStyle ? `${color}|${fontStyle}` : color;
}

/** Loads one grammar and connects its incremental TextMate tokenizer to Monaco. */
export function ensureMonacoLanguage(language: SyntaxLanguageId): Promise<void> {
  if (language === 'text') return setupPromise.then(() => undefined);
  const existing = languageLoads.get(language);
  if (existing) return existing;
  const loading = Promise.all([setupPromise, LANGUAGE_LOADERS[language]()])
    .then(async ([highlighter, module]) => {
      await highlighter.loadLanguage(...module.default);
      if (!monaco.languages.getLanguages().some(({ id }) => id === language))
        monaco.languages.register({ id: language });
      monaco.languages.setTokensProvider(language, {
        getInitialState: () => new TokenizerState(INITIAL),
        tokenize(line, state) {
          if (!(state instanceof TokenizerState) || line.length >= TOKENIZE_MAX_LINE_LENGTH) {
            return { endState: state, tokens: [{ startIndex: 0, scopes: '' }] };
          }
          const result = highlighter
            .getLanguage(language)
            .tokenizeLine2(line, state.ruleStack, TOKENIZE_TIME_LIMIT_MS);
          if (result.stoppedEarly)
            return { endState: state, tokens: [{ startIndex: 0, scopes: '' }] };
          const tokens: MonacoApi.languages.IToken[] = [];
          for (let index = 0; index < result.tokens.length; index += 2) {
            const metadata = result.tokens[index + 1]!;
            const color = normalizeColor(colorMap[EncodedTokenMetadata.getForeground(metadata)]);
            const style = fontStyleFromBits(EncodedTokenMetadata.getFontStyle(metadata));
            tokens.push({
              startIndex: result.tokens[index]!,
              scopes: color ? (colorStyleToScope.get(colorStyleKey(color, style)) ?? '') : '',
            });
          }
          return { endState: new TokenizerState(result.ruleStack), tokens };
        },
      });
    })
    .catch((error) => {
      languageLoads.delete(language);
      throw error;
    });
  languageLoads.set(language, loading);
  return loading;
}

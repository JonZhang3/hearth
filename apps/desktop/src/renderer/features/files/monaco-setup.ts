import { registerMenuEditTarget } from '../../menu-edit-target';
import { getColorTheme, loadSyntaxTheme, type ColorMode } from '@hearth/ui/lib/color-themes';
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
import { createMonacoColorTheme } from './monaco-color-theme';

export const MONACO_LIGHT_THEME = 'github-light';
export const MONACO_DARK_THEME = 'github-dark';
export const monaco = monacoRuntime as typeof MonacoApi;

monaco.editor.onDidCreateEditor((instance) => {
  const node = instance.getContainerDomNode();
  if (!node) return;
  const unregister = registerMenuEditTarget(node, () => {
    if (!instance.hasTextFocus()) return null;
    const model = instance.getModel();
    const selections = instance.getSelections();
    return {
      restore() {
        if (!node.isConnected || !model || model.isDisposed() || instance.getModel() !== model)
          return false;
        instance.focus();
        if (selections) instance.setSelections(selections);
        return true;
      },
      execute(command) {
        if (!['undo', 'redo', 'delete', 'selectAll'].includes(command)) return false;
        if (command === 'selectAll') {
          if (model) instance.setSelection(model.getFullModelRange());
        } else if (!instance.getOption(monaco.editor.EditorOption.readOnly)) {
          instance.trigger(
            'application-menu',
            command === 'delete' ? 'deleteRight' : command,
            null,
          );
        }
        return true;
      },
    };
  });
  instance.onDidDispose(unregister);
});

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

const themeSyntaxNames = new Map<string, string>();
const paletteColors = new Map<string, string>();
const themeRules = new Map<string, MonacoApi.editor.IStandaloneThemeData>();
const setupPromise = highlighterPromise.then((highlighter) => {
  const themes = [MONACO_LIGHT_THEME, MONACO_DARK_THEME] as const;
  for (const themeName of themes) {
    const theme = textmateThemeToMonacoTheme(
      highlighter.getTheme(themeName),
    ) as MonacoApi.editor.IStandaloneThemeData;
    theme.colors = {
      ...theme.colors,
      'scrollbar.shadow': '#00000000',
    };
    themeRules.set(themeName, theme);
    themeSyntaxNames.set(themeName, themeName);
    monaco.editor.defineTheme(themeName, theme);
  }

  const nativeSetTheme = monaco.editor.setTheme.bind(monaco.editor);
  monaco.editor.setTheme = (themeName: string): void => {
    if (themeRules.has(themeName)) {
      const active = highlighter.setTheme(themeSyntaxNames.get(themeName) ?? themeName);
      colorMap.splice(0, colorMap.length, ...active.colorMap);
      colorStyleToScope.clear();
      // Token metadata uses syntax colors, even when the displayed foreground is customized.
      const syntaxRules = (
        textmateThemeToMonacoTheme(active.theme) as MonacoApi.editor.IStandaloneThemeData
      ).rules;
      for (const rule of syntaxRules) {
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

/** Defines a selected palette lazily while retaining the existing TextMate tokenizer. */
export async function ensureMonacoColorTheme(
  series: string,
  mode: ColorMode,
  colors?: { background: string; foreground: string; accent: string },
): Promise<string> {
  const syntax = getColorTheme(series)[mode].syntax;
  const name = `hearth-${series}-${mode}`;
  const fingerprint = JSON.stringify(colors ?? {});
  const highlighter = await setupPromise;
  if (paletteColors.get(name) !== fingerprint) {
    if (!highlighter.getLoadedThemes().includes(syntax))
      await highlighter.loadTheme(await loadSyntaxTheme(syntax));
    const rules = createMonacoColorTheme(highlighter.getTheme(syntax), colors);
    paletteColors.set(name, fingerprint);
    themeSyntaxNames.set(name, syntax);
    themeRules.set(name, rules);
    monaco.editor.defineTheme(name, rules);
  }
  return name;
}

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

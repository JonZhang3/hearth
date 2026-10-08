import { expect, test } from 'bun:test';
import { textmateThemeToMonacoTheme } from '@shikijs/monaco';
import { COLOR_THEMES, loadSyntaxTheme } from '@hearth/ui/lib/color-themes';
import { createHighlighterCore } from 'shiki/core';
import { createJavaScriptRegexEngine } from 'shiki/engine/javascript';
import { createMonacoColorTheme } from '../src/renderer/features/files/monaco-color-theme';

test('custom foreground reaches default-colored scopes without changing syntax colors or styles', async () => {
  const highlighter = await createHighlighterCore({
    themes: await Promise.all(
      [...new Set(COLOR_THEMES.flatMap((theme) => [theme.light.syntax, theme.dark.syntax]))].map(
        loadSyntaxTheme,
      ),
    ),
    langs: [],
    engine: createJavaScriptRegexEngine(),
  });
  try {
    for (const name of highlighter.getLoadedThemes()) {
      const syntax = highlighter.getTheme(name);
      const source = textmateThemeToMonacoTheme(syntax);
      const before = JSON.stringify(source);
      const defaultForeground = syntax.fg.slice(1).toLowerCase();
      // Also cover a custom foreground equal to a syntax color: classification must stay original.
      const syntaxColor = source.rules.find(
        (rule) => rule.foreground && rule.foreground.toLowerCase() !== defaultForeground,
      )!.foreground!;
      for (const foreground of ['#ffffff', '#' + syntaxColor]) {
        const theme = createMonacoColorTheme(syntax, {
          background: '#123456',
          foreground,
          accent: '#654321',
        });
        expect(theme.colors['editor.foreground']).toBe(foreground);
        expect(theme.colors['editor.background']).toBe('#123456');
        const originalRules = source.rules.filter((rule) => rule.token !== '');
        const displayedRules = theme.rules.slice(1);
        expect(displayedRules).toHaveLength(originalRules.length);
        const defaultScopes = originalRules.flatMap((rule, index) =>
          rule.foreground?.toLowerCase() === defaultForeground ? [index] : [],
        );
        expect(defaultScopes.length).toBeGreaterThan(0);
        for (const index of defaultScopes) {
          expect(displayedRules[index]!.foreground).toBe(foreground.slice(1));
          expect(displayedRules[index]!.fontStyle).toBe(originalRules[index]!.fontStyle);
          expect(displayedRules[index]!.token).toBe(originalRules[index]!.token);
        }
        const syntaxScopes = originalRules.flatMap((rule, index) =>
          rule.foreground?.toLowerCase() !== defaultForeground ? [index] : [],
        );
        expect(syntaxScopes.length).toBeGreaterThan(0);
        for (const index of syntaxScopes)
          expect(displayedRules[index]).toEqual(originalRules[index]!);
      }
      expect(JSON.stringify(textmateThemeToMonacoTheme(syntax))).toBe(before);
    }
  } finally {
    highlighter.dispose();
  }
});

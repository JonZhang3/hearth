import { textmateThemeToMonacoTheme } from '@shikijs/monaco';
import type { ThemeRegistrationResolved } from 'shiki';
import type { editor } from 'monaco-editor';

/** Updates default-colored scopes while preserving syntax colors and font styles. */
export function createMonacoColorTheme(
  syntax: ThemeRegistrationResolved,
  colors?: { background: string; foreground: string; accent: string },
): editor.IStandaloneThemeData {
  const theme = textmateThemeToMonacoTheme(syntax) as editor.IStandaloneThemeData;
  theme.colors = { ...theme.colors, 'scrollbar.shadow': '#00000000' };
  if (!colors) return theme;
  Object.assign(theme.colors, {
    'editor.background': colors.background,
    'editor.foreground': colors.foreground,
    'editorCursor.foreground': colors.foreground,
    focusBorder: colors.accent,
  });
  const defaultForeground = syntax.fg.slice(1).toLowerCase();
  theme.rules = [
    {
      token: '',
      foreground: colors.foreground.slice(1),
      background: colors.background.slice(1),
    },
    ...theme.rules
      .filter((rule) => rule.token !== '')
      .map((rule) => ({
        ...rule,
        foreground:
          rule.foreground?.toLowerCase() === defaultForeground
            ? colors.foreground.slice(1)
            : rule.foreground,
      })),
  ];
  return theme;
}

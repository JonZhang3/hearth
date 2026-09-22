import type { ITheme } from '@xterm/xterm';
import type { TerminalPaneConfig } from '@hearth/contracts';
import type { ResolvedTheme } from '../../theme/theme-provider';

export const TERMINAL_FONT_FAMILY =
  '"SF Mono", Menlo, Monaco, "Cascadia Mono", Consolas, "DejaVu Sans Mono", "Liberation Mono", "MesloLGS Nerd Font", "JetBrainsMono Nerd Font", "Hack Nerd Font", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei UI", "Noto Sans Mono CJK SC", monospace';

/** Serializes browser-resolved color channels to the alpha-aware hex format supported by xterm. */
export function terminalRgbaToHex(red: number, green: number, blue: number, alpha: number): string {
  const toHex = (channel: number) => channel.toString(16).padStart(2, '0');
  return `#${toHex(red)}${toHex(green)}${toHex(blue)}${toHex(alpha)}`;
}

/** Applies the App background token when it is already in xterm-compatible Hex syntax. */
export function terminalThemeWithBackground(theme: ITheme, backgroundToken: string): ITheme {
  const background = backgroundToken.trim();
  if (!/^#[\da-f]{6}$/i.test(background)) return { ...theme };
  return { ...theme, background, cursorAccent: background };
}

/** Returns a stable identity for changes that require a new PTY attachment. */
export function terminalPaneExecutionKey(pane: TerminalPaneConfig): string {
  return JSON.stringify({
    id: pane.id,
    target: pane.target,
    shellProfileId: pane.shellProfileId ?? null,
    cwd: pane.cwd,
  });
}

const DARK_ANSI = {
  black: '#1d1f21',
  red: '#cc6666',
  green: '#b5bd68',
  yellow: '#f0c674',
  blue: '#81a2be',
  magenta: '#b294bb',
  cyan: '#8abeb7',
  white: '#c5c8c6',
  brightBlack: '#666666',
  brightRed: '#d54e53',
  brightGreen: '#b9ca4a',
  brightYellow: '#e7c547',
  brightBlue: '#7aa6da',
  brightMagenta: '#c397d8',
  brightCyan: '#70c0b1',
  brightWhite: '#eaeaea',
} satisfies ITheme;

const LIGHT_ANSI = {
  black: '#2e3436',
  red: '#cc0000',
  green: '#4e9a06',
  yellow: '#8e7700',
  blue: '#3465a4',
  magenta: '#75507b',
  cyan: '#05727e',
  white: '#6a6a6a',
  brightBlack: '#555753',
  brightRed: '#ef2929',
  brightGreen: '#1b7a1b',
  brightYellow: '#6d5a00',
  brightBlue: '#204a87',
  brightMagenta: '#ad7fa8',
  brightCyan: '#034b50',
  brightWhite: '#3d3d3d',
} satisfies ITheme;

export const BUILTIN_TERMINAL_THEME_IDS = ['hearth-light', 'hearth-dark'] as const;
export type BuiltinTerminalThemeId = (typeof BUILTIN_TERMINAL_THEME_IDS)[number];

/** Keeps terminal colors independent from App CSS syntax so every xterm renderer receives supported values. */
const BUILTIN_TERMINAL_THEMES: Record<BuiltinTerminalThemeId, Readonly<ITheme>> = {
  'hearth-light': {
    ...LIGHT_ANSI,
    background: '#ffffff',
    foreground: '#2e3434',
    cursor: '#2e3434',
    cursorAccent: '#ffffff',
    selectionBackground: '#accef7',
    selectionForeground: '#2e3434',
    selectionInactiveBackground: '#c9ddf5',
    overviewRulerBorder: 'transparent',
  },
  'hearth-dark': {
    ...DARK_ANSI,
    background: '#282c34',
    foreground: '#ffffff',
    cursor: '#ffffff',
    cursorAccent: '#282c34',
    selectionBackground: '#5a7898',
    selectionForeground: '#ffffff',
    selectionInactiveBackground: '#42566a',
    overviewRulerBorder: 'transparent',
  },
};

/** Maps the App appearance to the built-in terminal theme used until user selection is introduced. */
export function defaultTerminalThemeId(mode: ResolvedTheme): BuiltinTerminalThemeId {
  return mode === 'dark' ? 'hearth-dark' : 'hearth-light';
}

/** Returns a fresh xterm theme so runtime OSC mutations cannot alter the shared built-in definition. */
export function getBuiltinTerminalTheme(id: BuiltinTerminalThemeId): ITheme {
  return { ...BUILTIN_TERMINAL_THEMES[id] };
}

import type { PlaceholderTabKind } from '@hearth/contracts';

export const DEFAULT_TAB_TITLES: Record<PlaceholderTabKind, string> = {
  chat: 'New Chat',
  terminal: 'New Terminal',
  browser: 'New Browser',
  file: 'Open File',
};

export const TAB_TITLE_KEYS = {
  chat: 'tabs.newChat',
  terminal: 'tabs.newTerminal',
  browser: 'tabs.newBrowser',
  file: 'tabs.openFile',
} as const;
type TabTitleKey = (typeof TAB_TITLE_KEYS)[PlaceholderTabKind];

/** Prefers an explicit Terminal title and localizes only canonical automatic defaults. */
export function getTabDisplayTitle(
  tab: { kind: string; title: string; customTitle?: string | null },
  translate: (key: TabTitleKey) => string,
): string {
  if (tab.kind === 'terminal' && tab.customTitle) return tab.customTitle;
  if (!(tab.kind in DEFAULT_TAB_TITLES)) return tab.title;
  const kind = tab.kind as PlaceholderTabKind;
  return DEFAULT_TAB_TITLES[kind] === tab.title ? translate(TAB_TITLE_KEYS[kind]) : tab.title;
}

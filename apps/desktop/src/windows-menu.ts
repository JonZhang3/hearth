/** Windows custom menus are desktop chrome, not Runtime transport. */
export const WINDOWS_MENU_COMMANDS = [
  'quit',
  'undo',
  'redo',
  'cut',
  'copy',
  'paste',
  'delete',
  'selectAll',
  'reload',
  'forceReload',
  'toggleDevTools',
  'resetZoom',
  'zoomIn',
  'zoomOut',
  'togglefullscreen',
  'minimize',
  'zoom',
  'close',
] as const;
export type WindowsMenuCommand = (typeof WINDOWS_MENU_COMMANDS)[number];
export const WINDOWS_EDIT_COMMANDS: readonly WindowsMenuCommand[] = [
  'undo',
  'redo',
  'cut',
  'copy',
  'paste',
  'delete',
  'selectAll',
];
export const WINDOWS_DEVELOPER_COMMANDS: readonly WindowsMenuCommand[] = [
  'reload',
  'forceReload',
  'toggleDevTools',
];
export const WINDOWS_MENU_GROUPS = {
  file: ['quit'],
  edit: ['undo', 'redo', null, 'cut', 'copy', 'paste', 'delete', null, 'selectAll'],
  view: [
    'reload',
    'forceReload',
    'toggleDevTools',
    null,
    'resetZoom',
    'zoomIn',
    'zoomOut',
    null,
    'togglefullscreen',
  ],
  window: ['minimize', 'zoom', 'close'],
} satisfies Record<string, (WindowsMenuCommand | null)[]>;
// Only shortcuts actually registered by the retained Windows application menu.
export const WINDOWS_MENU_SHORTCUTS: Partial<Record<WindowsMenuCommand, string>> = {
  undo: 'Ctrl+Z',
  redo: 'Ctrl+Y',
  cut: 'Ctrl+X',
  copy: 'Ctrl+C',
  paste: 'Ctrl+V',
  selectAll: 'Ctrl+A',
  toggleDevTools: 'Ctrl+Shift+I',
  togglefullscreen: 'F11',
  minimize: 'Ctrl+M',
};
export interface WindowsMenuState {
  sessionId: string;
  commands: WindowsMenuCommand[];
}
export function isWindowsMenuCommand(value: unknown): value is WindowsMenuCommand {
  return typeof value === 'string' && WINDOWS_MENU_COMMANDS.includes(value as WindowsMenuCommand);
}

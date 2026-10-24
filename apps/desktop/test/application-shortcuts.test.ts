import { afterEach, describe, expect, test } from 'bun:test';
import {
  ShortcutMatcher,
  commandAllowed,
  type ShortcutContext,
} from '../src/renderer/features/shortcuts/shortcut-dispatch';
import {
  SHORTCUT_COMMANDS,
  getShortcutChord,
  setShortcutOverrides,
  shortcutConflicts,
  validateShortcutOverrides,
  formatShortcut,
  matchesBinding,
  validCommandChord,
  normalizeCommandChord,
  shortcutIndex,
  type KeyboardShortcutBinding,
  type ShortcutCommandId,
} from '../src/renderer/features/shortcuts/shortcut-registry';
import {
  parseShortcutPreferences,
  initializeShortcutPreferences,
  writeShortcutPreferences,
} from '../src/renderer/features/shortcuts/shortcut-preferences';

// Each supported command names the existing operation or local adapter that owns execution.
const executionOwners: Record<ShortcutCommandId, string> = {
  'project.open': 'setAddProjectOpen',
  'workspace.new': 'openWorkspaceCreate',
  'workspace.previous': 'WorkspaceSidebar.onSelectWorkspace',
  'workspace.next': 'WorkspaceSidebar.onSelectWorkspace',
  'workspace.index': 'WorkspaceSidebar.onSelectWorkspace',
  'tab.new': 'CreateResourceControl',
  'tab.close': 'closeTab',
  'tab.pin': 'pinTab',
  'tab.chat': 'createTab',
  'tab.terminal': 'createTab',
  'tab.browser': 'createTab',
  'view.toggleRightSidebar': 'setWorkspaceSidebarVisible',
  'view.toggleSidebars': 'WorkspaceSidebarShortcut',
  'view.files': 'setWorkspaceSidebarTool/setWorkspaceSidebarVisible',
  'view.sourceControl': 'setWorkspaceSidebarTool/setWorkspaceSidebarVisible',
  'settings.toggle': 'openSettings/closeSettings',
  'theme.cycle': 'setTheme',
  'chat.focus': 'ChatComposer.editor.focus',
  'chat.archive': 'manageAgent',
  'browser.address': 'BrowserTabView.addressRef',
  'browser.reload': 'BrowserGuestManager.command/updateBrowserTab',
  'browser.hardReload': 'BrowserGuestManager.command/updateBrowserTab',
  'browser.zoomIn': 'BrowserGuestManager.command/updateBrowserTab',
  'browser.zoomOut': 'BrowserGuestManager.command/updateBrowserTab',
  'browser.zoomReset': 'BrowserGuestManager.command/updateBrowserTab',
  'file.saveAll': 'saveDirtyWorkingCopies',
  'tab.previous': 'activateTab',
  'tab.recentNext': 'TabSwitcher',
  'tab.recentPrevious': 'TabSwitcher',
  'tab.next': 'activateTab',
  'tab.index': 'activateTab',
  'view.toggleRightSidebarAlt': 'setWorkspaceSidebarVisible',
  'settings.shortcuts': 'openSettings',
  'chat.mode': 'configureChatThread',
  'chat.stop': 'ChatComposer.onStop',
  'browser.back': 'BrowserGuestManager.command/updateBrowserTab',
  'browser.forward': 'BrowserGuestManager.command/updateBrowserTab',
  'editor.undo': 'Monaco/native system editing',
  'editor.redo': 'Monaco/native system editing',
  'terminal.protocolShiftEnter': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.protocolCtrlEnter': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.protocolDeleteWord': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.protocolDeleteLine': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.protocolDeleteToEnd': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.protocolLineStart': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.protocolLineEnd': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.protocolWordLeft': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.protocolWordRight': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.paste': 'Terminal keyboard protocol/clipboard/link adapter',
  'group.splitRight': 'moveTab',
  'group.splitDown': 'moveTab',
  'group.focusLeft': 'activateTab/content focus',
  'group.focusRight': 'activateTab/content focus',
  'group.focusUp': 'activateTab/content focus',
  'group.focusDown': 'activateTab/content focus',
  'group.moveLeft': 'moveTab',
  'group.moveRight': 'moveTab',
  'group.moveUp': 'moveTab',
  'group.moveDown': 'moveTab',
  'navigation.quickOpen': 'GlobalSearchPalette',
  'view.toggleSidebar': 'WorkspaceSidebarShortcut',
  'file.save': 'saveFileTab',
  'editor.find': 'MonacoFindWidget/DiffViewer',
  'editor.replace': 'MonacoFindWidget/DiffViewer',
  'editor.cut': 'Monaco/native system editing',
  'editor.copy': 'Monaco/native system editing',
  'editor.paste': 'Monaco/native system editing',
  'terminal.copy': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.selectAll': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.find': 'TerminalTabView.search',
  'browser.find': 'BrowserFindBar',
  'terminal.openLinkInApp': 'Terminal keyboard protocol/clipboard/link adapter',
  'terminal.openLinkInSystem': 'Terminal keyboard protocol/clipboard/link adapter',
};

const context: ShortcutContext = { scope: 'other', editable: false, tabId: 'one', target: null };
const input = (key: string, extra = {}) => ({
  key,
  ctrlKey: false,
  metaKey: true,
  altKey: false,
  shiftKey: false,
  ...extra,
});
const binding = (
  key: string,
  modifiers: KeyboardShortcutBinding['modifiers'] = ['meta'],
): KeyboardShortcutBinding => ({ type: 'keyboard', key, modifiers });
afterEach(() => setShortcutOverrides({}));

describe('application shortcuts', () => {
  test('covers all enabled desktop command families', () => {
    expect(Object.keys(executionOwners).sort()).toEqual(
      SHORTCUT_COMMANDS.map((command) => command.id).sort(),
    );
    expect(Object.values(executionOwners).every((owner) => owner.length > 0)).toBe(true);
    for (const id of [
      'project.open',
      'workspace.new',
      'workspace.index',
      'tab.new',
      'tab.close',
      'tab.pin',
      'tab.chat',
      'tab.terminal',
      'tab.browser',
      'tab.index',
      'group.splitRight',
      'group.focusUp',
      'group.moveLeft',
      'view.toggleSidebars',
      'settings.shortcuts',
      'theme.cycle',
      'chat.mode',
      'chat.stop',
      'chat.archive',
      'file.saveAll',
      'browser.hardReload',
      'browser.zoomReset',
      'terminal.find',
    ]) {
      expect(SHORTCUT_COMMANDS.some((command) => command.id === id)).toBe(true);
    }
    const exclusions = {
      'voice.toggle': 'No voice surface exists.',
      'dictation.toggle': 'No dictation surface exists.',
      'group.close': 'Whole-group close is outside the supported tab lifecycle.',
      'view.focusMode': 'No dedicated focus mode exists.',
      'workspace.archive': 'Archiving applies to Chat.',
      'workspace.pin': 'Pinning applies to preview tabs.',
      'commandCenter.toggle': 'Search is the existing command entry point.',
    };
    const excluded = Object.keys(exclusions);
    expect(SHORTCUT_COMMANDS.some((command) => excluded.includes(command.id))).toBe(false);
  });
  test('defaults are unambiguous within their overlapping scopes', () => {
    for (const platform of ['darwin', 'win32', 'linux'])
      for (const { id } of SHORTCUT_COMMANDS) {
        expect(
          shortcutConflicts(id, getShortcutChord(id, platform, {}) ?? [], platform, {}),
        ).toEqual([]);
      }
  });
  test('matches new and close on all platforms without accepting extra modifiers', () => {
    const matcher = new ShortcutMatcher();
    expect(matcher.match(input('w'), context, 'darwin').id).toBe('tab.close');
    expect(matcher.match(input('t', { metaKey: false, ctrlKey: true }), context, 'linux').id).toBe(
      'tab.new',
    );
    expect(matcher.match(input('w', { altKey: true }), context, 'darwin').id).toBeUndefined();
  });
  test('preserves terminal Ctrl input but permits app commands on macOS', () => {
    const terminal = { ...context, scope: 'terminal' as const };
    expect(commandAllowed('tab.close', terminal, 'linux')).toBe(false);
    expect(commandAllowed('tab.close', terminal, 'darwin')).toBe(true);
    expect(commandAllowed('terminal.find', terminal, 'linux')).toBe(true);
    expect(commandAllowed('tab.index', terminal, 'linux')).toBe(true);
    setShortcutOverrides({ 'tab.close': [binding('w', ['alt'])] });
    expect(commandAllowed('tab.close', terminal, 'linux')).toBe(true);
    expect(shortcutConflicts('terminal.find', [binding('1', ['alt'])], 'linux', {})).toContain(
      'tab.index',
    );
  });
  test('separates address and composer focus, and permits group navigation from editors', () => {
    const matcher = new ShortcutMatcher();
    expect(matcher.match(input('l'), { ...context, scope: 'browser' }, 'darwin').id).toBe(
      'browser.address',
    );
    expect(matcher.match(input('l'), { ...context, scope: 'chat' }, 'darwin').id).toBe(
      'chat.focus',
    );
    expect(commandAllowed('group.focusLeft', { ...context, editable: true }, 'darwin')).toBe(true);
    expect(commandAllowed('tab.new', { ...context, workbench: false }, 'darwin')).toBe(false);
  });
  test('reserves macOS line and document selection while editing Chat text', () => {
    const matcher = new ShortcutMatcher();
    const chat = { ...context, scope: 'chat' as const, editable: true };
    for (const key of ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown']) {
      for (const repeat of [false, true])
        expect(matcher.match(input(key, { shiftKey: true, repeat }), chat, 'darwin')).toEqual({
          consumed: false,
        });
      expect(
        matcher.match(input(key, { shiftKey: true }), { ...chat, editable: false }, 'darwin').id,
      ).toMatch(/^group\.focus/);
      for (const scope of ['editor', 'terminal'] as const)
        expect(
          matcher.match(input(key, { shiftKey: true }), { ...chat, scope }, 'darwin').id,
        ).toMatch(/^group\.focus/);
      expect(
        matcher.match(input(key, { shiftKey: true, altKey: true }), chat, 'darwin').id,
      ).toMatch(/^group\.move/);
    }
  });
  test('keeps custom group navigation and unrelated Chat commands available', () => {
    const matcher = new ShortcutMatcher();
    const chat = { ...context, scope: 'chat' as const, editable: true };
    setShortcutOverrides({ 'group.focusLeft': [binding('j', ['meta', 'shift'])] });
    expect(matcher.match(input('j', { shiftKey: true }), chat, 'darwin').id).toBe(
      'group.focusLeft',
    );
    expect(matcher.match(input('l'), chat, 'darwin').id).toBe('chat.focus');
    expect(matcher.match(input('t'), chat, 'darwin').id).toBe('tab.new');
    for (const platform of ['win32', 'linux']) {
      setShortcutOverrides({ 'group.focusLeft': [binding('ArrowLeft', ['meta', 'shift'])] });
      expect(matcher.match(input('ArrowLeft', { shiftKey: true }), chat, platform).id).toBe(
        'group.focusLeft',
      );
    }
  });
  test('rejects legacy sequences, falls back to defaults and ignores IME and modifier keys', () => {
    const legacy = { 'tab.new': [binding('k'), binding('j')] };
    expect(validateShortcutOverrides(legacy)).toEqual({});
    expect(
      parseShortcutPreferences(JSON.stringify({ version: 1, platforms: { darwin: legacy } }))
        .platforms.darwin,
    ).toEqual({});
    setShortcutOverrides(legacy);
    const matcher = new ShortcutMatcher();
    expect(matcher.match(input('k'), context, 'darwin')).toEqual({ consumed: false });
    expect(matcher.match(input('j'), context, 'darwin')).toEqual({ consumed: false });
    expect(matcher.match(input('t'), context, 'darwin').id).toBe('tab.new');
    expect(matcher.match(input('Meta'), context, 'darwin').consumed).toBe(false);
    expect(matcher.match(input('w', { isComposing: true }), context, 'darwin').consumed).toBe(
      false,
    );
    expect(matcher.match(input('w', { repeat: true }), context, 'darwin')).toEqual({
      consumed: true,
    });
    expect(matcher.match(input('w'), context, 'darwin').id).toBe('tab.close');
    expect(formatShortcut('tab.new', 'darwin')).toBe('⌘T');
  });
  test('rejects duplicate bindings and digit wildcard conflicts while permitting local reuse', () => {
    expect(shortcutConflicts('tab.new', [binding('w')], 'darwin')).toContain('tab.close');
    expect(shortcutConflicts('tab.new', [binding('1')], 'darwin')).toContain('workspace.index');
    expect(shortcutConflicts('browser.find', [binding('f')], 'darwin')).toEqual([]);
    expect(shortcutConflicts('tab.new', [binding('c')], 'darwin')).toContain('editor.copy');
  });
  test('reserves system editing bindings across local surfaces', () => {
    expect(shortcutConflicts('browser.reload', [binding('c')], 'darwin', {})).toContain(
      'editor.copy',
    );
  });
  test('unassigned commands no longer match and restored defaults match again', () => {
    const matcher = new ShortcutMatcher();
    setShortcutOverrides({ 'tab.close': null });
    expect(matcher.match(input('w'), context, 'darwin').id).toBeUndefined();
    expect(formatShortcut('tab.close', 'darwin')).toBe('');
    setShortcutOverrides({});
    expect(matcher.match(input('w'), context, 'darwin').id).toBe('tab.close');
  });
  test('validates damaged storage and ignores read-only overrides', () => {
    expect(parseShortcutPreferences('broken').platforms).toEqual({});
    expect(parseShortcutPreferences('{"version":2}').platforms).toEqual({});
    expect(
      parseShortcutPreferences(
        JSON.stringify({ version: 1, platforms: { darwin: { 'tab.new': [binding('w')] } } }),
      ).platforms.darwin,
    ).toEqual({});
    const value = validateShortcutOverrides({
      'tab.close': null,
      'editor.copy': [binding('q')],
      unknown: [binding('a')],
      'tab.new': [binding('k'), binding('j'), binding('l')],
      'file.save': [{ ...binding('s'), modifiers: ['invalid'] }],
    });
    expect(value).toEqual({ 'tab.close': null });
    expect(
      parseShortcutPreferences(
        JSON.stringify({
          version: 1,
          platforms: {
            darwin: { 'tab.close': null },
            linux: { 'tab.new': [binding('t', ['ctrl'])] },
          },
        }),
      ).platforms.darwin,
    ).toEqual({ 'tab.close': null });
  });
  test('persists before publishing and keeps the last effective binding when storage fails', () => {
    const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'window');
    let raw: string | null = null;
    let fail = false;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: { getPlatform: () => 'darwin' },
        localStorage: {
          getItem: () => raw,
          setItem: (_key: string, value: string) => {
            if (fail) throw new Error('storage unavailable');
            raw = value;
          },
        },
        addEventListener: () => {},
        removeEventListener: () => {},
      },
    });
    try {
      const detach = initializeShortcutPreferences();
      writeShortcutPreferences({ 'tab.close': null });
      expect(getShortcutChord('tab.close', 'darwin')).toBeNull();
      expect(parseShortcutPreferences(raw).platforms.darwin).toEqual({ 'tab.close': null });
      expect(() => writeShortcutPreferences({ 'tab.index': [binding('j')] })).toThrow(
        'Invalid shortcut configuration',
      );
      fail = true;
      expect(() => writeShortcutPreferences({ 'tab.new': null })).toThrow('storage unavailable');
      expect(getShortcutChord('tab.new', 'darwin')?.[0]?.key).toBe('t');
      detach();
    } finally {
      if (descriptor) Object.defineProperty(globalThis, 'window', descriptor);
      else Reflect.deleteProperty(globalThis, 'window');
    }
  });
  test('validates and preserves the full numeric jump family for custom index bindings', () => {
    for (const id of ['tab.index', 'workspace.index'] as const) {
      expect(validCommandChord(id, [binding('j')])).toBe(false);
      expect(validCommandChord(id, [binding('k'), binding('0')])).toBe(false);
      expect(validateShortcutOverrides({ [id]: [binding('j')] })).toEqual({});
      const chord = normalizeCommandChord(id, [binding('3', ['meta', 'alt', 'shift'])]);
      expect(chord[0]?.key).toBe('Digit');
      expect(validateShortcutOverrides({ [id]: [binding('3', ['meta', 'alt', 'shift'])] })).toEqual(
        {
          [id]: chord,
        },
      );
      setShortcutOverrides({ [id]: chord });
      for (const digit of ['1', '3', '9']) {
        const matcher = new ShortcutMatcher();
        expect(
          matcher.match(input(digit, { altKey: true, shiftKey: true }), context, 'darwin').id,
        ).toBe(id);
        expect(shortcutIndex(input(digit))).toBe(Number(digit) - 1);
      }
    }
    expect(shortcutIndex(input('j', { code: 'KeyJ' }))).toBe(-1);
    expect(shortcutIndex(input('0', { code: 'Digit0' }))).toBe(-1);
    expect(shortcutIndex(input('£', { code: 'Digit3', altKey: true }))).toBe(2);
    expect(
      parseShortcutPreferences(
        JSON.stringify({ version: 1, platforms: { darwin: { 'tab.index': [binding('j')] } } }),
      ).platforms.darwin,
    ).toEqual({});
  });
  test('permits a search toggle in its overlay and rejects other commands', () => {
    setShortcutOverrides({ 'navigation.quickOpen': [binding('j')] });
    const overlay = {
      ...context,
      editable: true,
      allowedCommands: ['navigation.quickOpen'] as const,
    };
    const matcher = new ShortcutMatcher();
    expect(matcher.match(input('j'), overlay, 'darwin').id).toBe('navigation.quickOpen');
    expect(matcher.match(input('w'), overlay, 'darwin')).toEqual({ consumed: false });
  });
  test('matches logical layouts, option punctuation and page zoom aliases', () => {
    expect(
      matchesBinding(
        binding('[', ['alt', 'shift']),
        input('{', { metaKey: false, altKey: true, shiftKey: true, code: 'BracketLeft' }),
      ),
    ).toBe(true);
    expect(
      matchesBinding(
        binding('\\', ['meta', 'shift']),
        input('|', { shiftKey: true, code: 'Backslash' }),
      ),
    ).toBe(true);
    expect(matchesBinding(binding('+'), input('+', { shiftKey: true }))).toBe(true);
    expect(matchesBinding(binding('.'), input('v', { code: 'Period' }))).toBe(false);
  });
});

export type ShortcutCommandId = keyof typeof DEFAULT_SHORTCUTS;

export type ShortcutPlatform = 'darwin' | 'win32' | 'linux';
export type ShortcutModifier = 'ctrl' | 'alt' | 'shift' | 'meta';

export interface KeyboardShortcutBinding {
  type: 'keyboard';
  key: string;
  modifiers: readonly ShortcutModifier[];
}

export interface PointerShortcutBinding {
  type: 'pointer';
  button: number;
  label: string;
  modifiers: readonly ShortcutModifier[];
}

export type ShortcutBinding = KeyboardShortcutBinding | PointerShortcutBinding;

type PlatformShortcutBindings = Readonly<Record<ShortcutPlatform, ShortcutBinding>>;

/** Default bindings remain immutable while preferences override stable command IDs. */
export const DEFAULT_SHORTCUTS = {
  'project.open': keyboardDefaults('o'),
  'workspace.new': keyboardDefaults('n'),
  'workspace.previous': keyboardDefaults('['),
  'workspace.next': keyboardDefaults(']'),
  'workspace.index': keyboardDefaults('Digit'),
  'tab.new': keyboardDefaults('t'),
  'tab.close': keyboardDefaults('w'),
  'tab.pin': keyboardDefaults('p', 'shift'),
  'tab.chat': keyboardDefaults('a', 'shift'),
  'tab.terminal': keyboardDefaults('t', 'shift'),
  'tab.browser': keyboardDefaults('b', 'shift'),
  'view.toggleRightSidebar': keyboardDefaults('e'),
  'view.toggleSidebars': keyboardDefaults('.'),
  'view.files': keyboardDefaults('e', 'shift'),
  'view.sourceControl': keyboardDefaults('g', 'shift'),
  'settings.toggle': keyboardDefaults(','),
  'theme.cycle': keyboardDefaults('t', 'alt'),
  'chat.focus': keyboardDefaults('l'),
  'chat.archive': keyboardDefaults('Backspace', 'shift'),
  'browser.address': keyboardDefaults('l'),
  'browser.reload': keyboardDefaults('r'),
  'browser.hardReload': keyboardDefaults('r', 'shift'),
  'browser.zoomIn': keyboardDefaults('+'),
  'browser.zoomOut': keyboardDefaults('-'),
  'browser.zoomReset': keyboardDefaults('0'),
  'file.saveAll': keyboardDefaults(''),
  'tab.previous': sameKeyboard('[', 'alt', 'shift'),
  'tab.next': sameKeyboard(']', 'alt', 'shift'),
  'tab.recentNext': sameKeyboard('Tab', 'ctrl'),
  'tab.recentPrevious': sameKeyboard('Tab', 'ctrl', 'shift'),
  'tab.index': {
    darwin: keyboard('Digit', 'meta', 'alt'),
    win32: keyboard('Digit', 'alt'),
    linux: keyboard('Digit', 'alt'),
  },
  'view.toggleRightSidebarAlt': sameKeyboard('`', 'ctrl'),
  'settings.shortcuts': sameKeyboard('?', 'shift'),
  'chat.mode': sameKeyboard('Tab', 'shift'),
  'chat.stop': sameKeyboard('Escape'),
  'browser.back': sameKeyboard('ArrowLeft', 'alt'),
  'browser.forward': sameKeyboard('ArrowRight', 'alt'),
  'editor.undo': keyboardDefaults('z'),
  'editor.redo': {
    darwin: keyboard('z', 'meta', 'shift'),
    win32: keyboard('y', 'ctrl'),
    linux: keyboard('z', 'ctrl', 'shift'),
  },
  'terminal.protocolShiftEnter': sameKeyboard('Enter', 'shift'),
  'terminal.protocolCtrlEnter': sameKeyboard('Enter', 'ctrl'),
  'terminal.protocolDeleteWord': sameKeyboard('Backspace', 'ctrl'),
  'terminal.protocolDeleteLine': {
    darwin: keyboard('Backspace', 'meta'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'terminal.protocolDeleteToEnd': {
    darwin: keyboard('Delete', 'meta'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'terminal.protocolLineStart': {
    darwin: keyboard('ArrowLeft', 'meta'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'terminal.protocolLineEnd': {
    darwin: keyboard('ArrowRight', 'meta'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'terminal.protocolWordLeft': {
    darwin: keyboard('ArrowLeft', 'alt'),
    win32: keyboard(''),
    linux: keyboard('ArrowLeft', 'ctrl'),
  },
  'terminal.protocolWordRight': {
    darwin: keyboard('ArrowRight', 'alt'),
    win32: keyboard(''),
    linux: keyboard('ArrowRight', 'ctrl'),
  },
  'terminal.paste': terminalKeyboardDefaults('v'),
  'group.splitRight': { darwin: keyboard('\\', 'meta'), win32: keyboard(''), linux: keyboard('') },
  'group.splitDown': {
    darwin: keyboard('\\', 'meta', 'shift'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'group.focusLeft': {
    darwin: keyboard('ArrowLeft', 'meta', 'shift'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'group.focusRight': {
    darwin: keyboard('ArrowRight', 'meta', 'shift'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'group.focusUp': {
    darwin: keyboard('ArrowUp', 'meta', 'shift'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'group.focusDown': {
    darwin: keyboard('ArrowDown', 'meta', 'shift'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'group.moveLeft': {
    darwin: keyboard('ArrowLeft', 'meta', 'shift', 'alt'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'group.moveRight': {
    darwin: keyboard('ArrowRight', 'meta', 'shift', 'alt'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'group.moveUp': {
    darwin: keyboard('ArrowUp', 'meta', 'shift', 'alt'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'group.moveDown': {
    darwin: keyboard('ArrowDown', 'meta', 'shift', 'alt'),
    win32: keyboard(''),
    linux: keyboard(''),
  },
  'navigation.quickOpen': keyboardDefaults('p'),
  'view.toggleSidebar': keyboardDefaults('b'),
  'file.save': keyboardDefaults('s'),
  'editor.find': keyboardDefaults('f'),
  'editor.replace': {
    darwin: keyboard('f', 'alt', 'meta'),
    win32: keyboard('h', 'ctrl'),
    linux: keyboard('h', 'ctrl'),
  },
  'editor.cut': keyboardDefaults('x'),
  'editor.copy': keyboardDefaults('c'),
  'editor.paste': keyboardDefaults('v'),
  'terminal.copy': terminalKeyboardDefaults('c'),
  'terminal.selectAll': terminalKeyboardDefaults('a'),
  'terminal.find': keyboardDefaults('f'),
  'browser.find': keyboardDefaults('f'),
  'terminal.openLinkInApp': pointerDefaults(),
  'terminal.openLinkInSystem': {
    darwin: pointer('shift', 'meta'),
    win32: pointer('ctrl', 'shift'),
    linux: pointer('ctrl', 'shift'),
  },
} satisfies Readonly<Record<string, PlatformShortcutBindings>>;

export interface ShortcutModifierEvent {
  altKey: boolean;
  ctrlKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
}

export interface ShortcutKeyboardEvent extends ShortcutModifierEvent {
  key: string;
  code?: string;
  repeat?: boolean;
  isComposing?: boolean;
}

interface ShortcutPointerEvent extends ShortcutModifierEvent {
  button: number;
}

const MODIFIER_EVENT_FIELDS: Readonly<Record<ShortcutModifier, keyof ShortcutModifierEvent>> = {
  ctrl: 'ctrlKey',
  alt: 'altKey',
  shift: 'shiftKey',
  meta: 'metaKey',
};

const MODIFIER_DISPLAY_ORDER: readonly ShortcutModifier[] = ['ctrl', 'alt', 'shift', 'meta'];

const MAC_MODIFIER_LABELS: Readonly<Record<ShortcutModifier, string>> = {
  ctrl: '⌃',
  alt: '⌥',
  shift: '⇧',
  meta: '⌘',
};

const WINDOWS_MODIFIER_LABELS: Readonly<Record<ShortcutModifier, string>> = {
  ctrl: 'Ctrl',
  alt: 'Alt',
  shift: 'Shift',
  meta: 'Win',
};

const LINUX_MODIFIER_LABELS: Readonly<Record<ShortcutModifier, string>> = {
  ctrl: 'Ctrl',
  alt: 'Alt',
  shift: 'Shift',
  meta: 'Super',
};

/** Creates one keyboard binding while keeping modifier declarations immutable. */
function keyboard(key: string, ...modifiers: ShortcutModifier[]): KeyboardShortcutBinding {
  return { type: 'keyboard', key, modifiers };
}

/** Creates the conventional Command-on-macOS and Control-on-other-platforms keyboard defaults. */
function keyboardDefaults(key: string, ...extra: ShortcutModifier[]): PlatformShortcutBindings {
  return {
    darwin: keyboard(key, 'meta', ...extra),
    win32: keyboard(key, 'ctrl', ...extra),
    linux: keyboard(key, 'ctrl', ...extra),
  };
}

/** Keeps conventional macOS bindings while preserving shell control keys elsewhere. */
function sameKeyboard(key: string, ...modifiers: ShortcutModifier[]): PlatformShortcutBindings {
  const binding = keyboard(key, ...modifiers);
  return { darwin: binding, win32: binding, linux: binding };
}

function terminalKeyboardDefaults(key: string): PlatformShortcutBindings {
  return {
    darwin: keyboard(key, 'meta'),
    win32: keyboard(key, 'ctrl', 'shift'),
    linux: keyboard(key, 'ctrl', 'shift'),
  };
}

/** Creates one primary-button pointer binding. */
function pointer(...modifiers: ShortcutModifier[]): PointerShortcutBinding {
  return { type: 'pointer', button: 0, label: 'Click', modifiers };
}

/** Creates the conventional Command-click and Control-click pointer defaults. */
function pointerDefaults(): PlatformShortcutBindings {
  return {
    darwin: pointer('meta'),
    win32: pointer('ctrl'),
    linux: pointer('ctrl'),
  };
}

/** Normalizes Electron platforms to the three desktop configurations supported by Hearth. */
export function resolveShortcutPlatform(platform: string): ShortcutPlatform {
  if (platform === 'darwin' || platform === 'win32') return platform;
  return 'linux';
}

/** Returns the immutable default binding for one command and runtime platform. */
export function getShortcutBinding(
  commandId: ShortcutCommandId,
  platform: string,
): ShortcutBinding {
  return DEFAULT_SHORTCUTS[commandId][resolveShortcutPlatform(platform)];
}

/** Formats one command with platform-native modifier names and ordering. */
export function formatShortcut(commandId: ShortcutCommandId, platform: string): string {
  const resolvedPlatform = resolveShortcutPlatform(platform);
  const chord = getShortcutChord(commandId, resolvedPlatform);
  if (chord) return chord.map((binding) => formatBinding(binding, resolvedPlatform)).join(' → ');
  const binding = getShortcutBinding(commandId, resolvedPlatform);
  if (binding.type === 'keyboard') return '';
  const labels =
    resolvedPlatform === 'darwin'
      ? MAC_MODIFIER_LABELS
      : resolvedPlatform === 'win32'
        ? WINDOWS_MODIFIER_LABELS
        : LINUX_MODIFIER_LABELS;
  const modifiers = MODIFIER_DISPLAY_ORDER.filter((modifier) =>
    binding.modifiers.includes(modifier),
  ).map((modifier) => labels[modifier]);
  const trigger = binding.label;
  return resolvedPlatform === 'darwin'
    ? `${modifiers.join('')}${trigger}`
    : [...modifiers, trigger].join('+');
}

/** Matches a keyboard command exactly, rejecting every undeclared modifier. */
export function matchesKeyboardShortcut(
  commandId: ShortcutCommandId,
  event: ShortcutKeyboardEvent,
  platform: string,
): boolean {
  if (event.isComposing || event.key === 'Process') return false;
  const chord = getShortcutChord(commandId, platform);
  return chord?.length === 1 && matchesBinding(chord[0]!, event);
}

/** Matches a pointer command exactly, including its button and platform modifiers. */
export function matchesPointerShortcut(
  commandId: ShortcutCommandId,
  event: ShortcutPointerEvent,
  platform: string,
): boolean {
  const binding = getShortcutBinding(commandId, platform);
  if (binding.type !== 'pointer' || event.button !== binding.button) return false;
  return modifiersMatch(binding, event);
}

/** Compares all modifier states so an extra modifier never triggers another command. */
function modifiersMatch(binding: ShortcutBinding, event: ShortcutModifierEvent): boolean {
  return MODIFIER_DISPLAY_ORDER.every(
    (modifier) => event[MODIFIER_EVENT_FIELDS[modifier]] === binding.modifiers.includes(modifier),
  );
}

export type ShortcutScope =
  'app' | 'workbench' | 'editor' | 'chat' | 'terminal' | 'browser' | 'other';
export type ShortcutChord = readonly KeyboardShortcutBinding[];
export type ShortcutOverrides = Partial<Record<ShortcutCommandId, ShortcutChord | null>>;
export interface ShortcutDefinition {
  id: ShortcutCommandId;
  scope: ShortcutScope;
  editable: boolean;
}

/** Scope is part of a command's behavior and cannot be widened by rebinding it. */
export function shortcutDefinition(id: ShortcutCommandId): ShortcutDefinition {
  const scope: ShortcutScope = id.startsWith('browser.')
    ? 'browser'
    : id.startsWith('terminal.')
      ? 'terminal'
      : id.startsWith('editor.') || id === 'file.save'
        ? 'editor'
        : id.startsWith('chat.')
          ? 'chat'
          : [
                'navigation.quickOpen',
                'settings.toggle',
                'settings.shortcuts',
                'theme.cycle',
              ].includes(id)
            ? 'app'
            : 'workbench';
  const editable =
    !id.startsWith('terminal.protocol') &&
    ![
      'editor.cut',
      'editor.copy',
      'editor.paste',
      'editor.undo',
      'editor.redo',
      'terminal.copy',
      'terminal.paste',
      'terminal.selectAll',
      'terminal.openLinkInApp',
      'terminal.openLinkInSystem',
    ].includes(id);
  return { id, scope, editable };
}
export const SHORTCUT_COMMANDS = (Object.keys(DEFAULT_SHORTCUTS) as ShortcutCommandId[]).map(
  shortcutDefinition,
);
let activeOverrides: ShortcutOverrides = {};

/** Installs the validated effective preferences without depending on React or Electron. */
export function setShortcutOverrides(value: ShortcutOverrides): void {
  activeOverrides = validateShortcutOverrides(value);
}

export function getShortcutChord(
  id: ShortcutCommandId,
  platform: string,
  overrides = activeOverrides,
): ShortcutChord | null {
  if (shortcutDefinition(id).editable && id in overrides) return overrides[id] ?? null;
  const binding = getShortcutBinding(id, platform);
  return binding.type === 'keyboard' ? (binding.key ? [binding] : []) : null;
}

export function formatBinding(binding: KeyboardShortcutBinding, platform: string): string {
  const mac = platform === 'darwin';
  const labels = mac
    ? MAC_MODIFIER_LABELS
    : platform === 'win32'
      ? WINDOWS_MODIFIER_LABELS
      : LINUX_MODIFIER_LABELS;
  const key =
    binding.key === 'Digit'
      ? '1–9'
      : binding.key.length === 1
        ? binding.key.toUpperCase()
        : binding.key;
  const parts = MODIFIER_DISPLAY_ORDER.filter((m) => binding.modifiers.includes(m)).map(
    (m) => labels[m],
  );
  return mac ? parts.join('') + key : [...parts, key].join('+');
}

export function bindingFromEvent(event: ShortcutKeyboardEvent): KeyboardShortcutBinding {
  return keyboard(
    event.key.length === 1 ? event.key.toLowerCase() : event.key,
    ...MODIFIER_DISPLAY_ORDER.filter((m) => event[MODIFIER_EVENT_FIELDS[m]]),
  );
}

/** Logical keys preserve keyboard layouts; physical fallback handles Option punctuation only. */
export function matchesBinding(
  binding: KeyboardShortcutBinding,
  event: ShortcutKeyboardEvent,
): boolean {
  let match =
    binding.key === 'Digit'
      ? /^[1-9]$/.test(event.key) || /^Digit[1-9]$/.test(event.code ?? '')
      : binding.key.toLowerCase() === event.key.toLowerCase();
  if (!match && (binding.modifiers.includes('alt') || binding.modifiers.includes('shift'))) {
    const codes: Record<string, string> = {
      '[': 'BracketLeft',
      ']': 'BracketRight',
      '\\': 'Backslash',
    };
    match = codes[binding.key] === event.code && !!event.code;
  }
  if (binding.key === '+' && (event.key === '+' || event.key === '=')) {
    return modifiersMatch(binding, { ...event, shiftKey: binding.modifiers.includes('shift') });
  }
  return match && modifiersMatch(binding, event);
}

/** Global commands overlap local scopes, but local editor/terminal/browser bindings do not. */
export function scopesOverlap(a: ShortcutScope, b: ShortcutScope): boolean {
  return a === b || a === 'app' || b === 'app' || a === 'workbench' || b === 'workbench';
}

/** Ctrl-based app commands yield to terminal protocols outside macOS, including overrides. */
export function shortcutAvoidsTerminal(
  id: ShortcutCommandId,
  platform: string,
  overrides = activeOverrides,
): boolean {
  return (
    platform !== 'darwin' &&
    !['view.toggleRightSidebarAlt', 'tab.recentNext', 'tab.recentPrevious'].includes(id) &&
    ['app', 'workbench'].includes(shortcutDefinition(id).scope) &&
    !!getShortcutChord(id, platform, overrides)?.some((binding) =>
      binding.modifiers.includes('ctrl'),
    )
  );
}

export function shortcutConflicts(
  id: ShortcutCommandId,
  chord: ShortcutChord,
  platform: string,
  overrides = activeOverrides,
): ShortcutCommandId[] {
  if (chord.length !== 1) return [];
  return SHORTCUT_COMMANDS.filter(
    (other) =>
      other.id !== id &&
      (shortcutDefinition(id).editable || other.editable) &&
      (scopesOverlap(shortcutDefinition(id).scope, other.scope) ||
        ['editor.cut', 'editor.copy', 'editor.paste', 'editor.undo', 'editor.redo'].includes(
          other.id,
        ) ||
        ['editor.cut', 'editor.copy', 'editor.paste', 'editor.undo', 'editor.redo'].includes(id)) &&
      !(
        (other.scope === 'terminal' &&
          shortcutAvoidsTerminal(id, platform, { ...overrides, [id]: chord })) ||
        (shortcutDefinition(id).scope === 'terminal' &&
          shortcutAvoidsTerminal(other.id, platform, overrides))
      ),
  )
    .filter((other) => {
      const candidate = getShortcutChord(other.id, platform, overrides);
      if (!candidate?.length) return false;
      return (
        JSON.stringify(normalizedModifiers(candidate[0]!)) ===
          JSON.stringify(normalizedModifiers(chord[0]!)) &&
        keysOverlap(candidate[0]!.key, chord[0]!.key)
      );
    })
    .map((other) => other.id);
}

function normalizedModifiers(binding: KeyboardShortcutBinding): ShortcutModifier[] {
  return [...binding.modifiers]
    .filter((modifier) => !(['+', '='].includes(binding.key) && modifier === 'shift'))
    .sort();
}

function keysOverlap(a: string, b: string): boolean {
  if (a === 'Digit' || b === 'Digit') return a === b || /^[1-9]$/.test(a === 'Digit' ? b : a);
  if (['+', '='].includes(a) && ['+', '='].includes(b)) return true;
  return a.toLowerCase() === b.toLowerCase();
}

/** Index commands customize modifiers while keeping the whole 1–9 jump family. */
export function isIndexShortcut(id: ShortcutCommandId): boolean {
  return id === 'tab.index' || id === 'workspace.index';
}
export function validCommandChord(id: ShortcutCommandId, chord: ShortcutChord): boolean {
  const last = chord.at(-1);
  return (
    chord.length === 1 &&
    (!isIndexShortcut(id) || (!!last && (last.key === 'Digit' || /^[1-9]$/.test(last.key))))
  );
}
export function normalizeCommandChord(id: ShortcutCommandId, chord: ShortcutChord): ShortcutChord {
  return isIndexShortcut(id)
    ? chord.map((binding, index) =>
        index === chord.length - 1 ? { ...binding, key: 'Digit' } : binding,
      )
    : chord;
}
/** Returns -1 for non-index input instead of allowing NaN into navigation. */
export function shortcutIndex(event: Pick<ShortcutKeyboardEvent, 'key' | 'code'>): number {
  const digit = /^[1-9]$/.test(event.key)
    ? event.key
    : /^Digit[1-9]$/.test(event.code ?? '')
      ? event.code!.slice(-1)
      : undefined;
  return digit ? Number(digit) - 1 : -1;
}

/** Discards unknown commands, invalid chords and read-only overrides at the storage boundary. */
export function validateShortcutOverrides(value: unknown): ShortcutOverrides {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  const result: ShortcutOverrides = {};
  for (const { id, editable } of SHORTCUT_COMMANDS) {
    if (!editable || !(id in value)) continue;
    const chord = (value as Record<string, unknown>)[id];
    if (chord === null) {
      result[id] = null;
      continue;
    }
    if (!Array.isArray(chord) || chord.length !== 1) continue;
    if (
      !chord.every(
        (b) =>
          b &&
          b.type === 'keyboard' &&
          typeof b.key === 'string' &&
          b.key.length > 0 &&
          b.key.length < 32 &&
          !['Control', 'Meta', 'Alt', 'Shift', 'Process'].includes(b.key) &&
          Array.isArray(b.modifiers) &&
          b.modifiers.every((m: unknown) =>
            MODIFIER_DISPLAY_ORDER.includes(m as ShortcutModifier),
          ) &&
          new Set(b.modifiers).size === b.modifiers.length,
      )
    )
      continue;
    const parsed = chord.map((b) => keyboard(b.key, ...b.modifiers));
    if (validCommandChord(id, parsed)) result[id] = normalizeCommandChord(id, parsed);
  }
  return result;
}

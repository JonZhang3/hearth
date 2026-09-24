export type ShortcutCommandId =
  | 'navigation.quickOpen'
  | 'view.toggleSidebar'
  | 'file.save'
  | 'editor.find'
  | 'editor.replace'
  | 'editor.cut'
  | 'editor.copy'
  | 'editor.paste'
  | 'terminal.copy'
  | 'terminal.selectAll'
  | 'terminal.find'
  | 'browser.find'
  | 'terminal.openLinkInApp'
  | 'terminal.openLinkInSystem';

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

/** Default bindings are serializable so a future Settings adapter can override them by command ID. */
export const DEFAULT_SHORTCUTS: Readonly<Record<ShortcutCommandId, PlatformShortcutBindings>> = {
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
};

interface ShortcutModifierEvent {
  altKey: boolean;
  ctrlKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
}

interface ShortcutKeyboardEvent extends ShortcutModifierEvent {
  key: string;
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
function keyboardDefaults(key: string): PlatformShortcutBindings {
  return {
    darwin: keyboard(key, 'meta'),
    win32: keyboard(key, 'ctrl'),
    linux: keyboard(key, 'ctrl'),
  };
}

/** Keeps conventional macOS bindings while preserving shell control keys elsewhere. */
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
  const binding = getShortcutBinding(commandId, resolvedPlatform);
  const labels =
    resolvedPlatform === 'darwin'
      ? MAC_MODIFIER_LABELS
      : resolvedPlatform === 'win32'
        ? WINDOWS_MODIFIER_LABELS
        : LINUX_MODIFIER_LABELS;
  const modifiers = MODIFIER_DISPLAY_ORDER.filter((modifier) =>
    binding.modifiers.includes(modifier),
  ).map((modifier) => labels[modifier]);
  const trigger =
    binding.type === 'keyboard'
      ? binding.key.length === 1
        ? binding.key.toUpperCase()
        : binding.key
      : binding.label;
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
  const binding = getShortcutBinding(commandId, platform);
  if (binding.type !== 'keyboard' || event.key.toLowerCase() !== binding.key.toLowerCase())
    return false;
  return modifiersMatch(binding, event);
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

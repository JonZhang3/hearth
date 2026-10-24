import { useEffect, useRef } from 'react';
import {
  getShortcutChord,
  shortcutAvoidsTerminal,
  matchesBinding,
  SHORTCUT_COMMANDS,
  type ShortcutCommandId,
  type ShortcutKeyboardEvent,
  type ShortcutScope,
} from './shortcut-registry';

export interface ShortcutContext {
  scope: ShortcutScope;
  editable: boolean;
  workbench?: boolean;
  tabId?: string;
  groupId?: string;
  target: Element | null;
  allowedCommands?: readonly ShortcutCommandId[];
}
type Handler = (context: ShortcutContext, event: ShortcutKeyboardEvent) => boolean;
const handlers = new Map<ShortcutCommandId, Set<Handler>>();
/** Registers surface adapters without remounting their editors or native sessions. */
export function useShortcutHandler(id: ShortcutCommandId, handler: Handler): void {
  const ref = useRef(handler);
  ref.current = handler;
  useEffect(() => {
    const callback: Handler = (context, event) => ref.current(context, event);
    const set = handlers.get(id) ?? new Set<Handler>();
    set.add(callback);
    handlers.set(id, set);
    return () => {
      set.delete(callback);
    };
  }, [id]);
}
export function runShortcut(
  id: ShortcutCommandId,
  context: ShortcutContext,
  event: ShortcutKeyboardEvent,
): boolean {
  for (const handler of handlers.get(id) ?? []) if (handler(context, event)) return true;
  return false;
}
export function resolveShortcutContext(target: Element | null): ShortcutContext {
  const editable = !!target?.closest(
    'input,textarea,select,[contenteditable="true"],.monaco-editor',
  );
  const scope: ShortcutScope = target?.closest('.xterm')
    ? 'terminal'
    : target?.closest('[data-browser-shortcut-surface],webview')
      ? 'browser'
      : target?.closest('[data-chat-thread]')
        ? 'chat'
        : target?.closest('.monaco-editor,[data-editor-shortcut-surface]')
          ? 'editor'
          : 'other';
  return {
    target,
    editable,
    scope,
    groupId: target?.closest<HTMLElement>('[data-workspace-tab-group]')?.dataset.workspaceTabGroup,
    tabId: target?.closest<HTMLElement>('[data-workspace-tab-anchor]')?.dataset.workspaceTabAnchor,
  };
}
export function commandAllowed(
  id: ShortcutCommandId,
  context: ShortcutContext,
  platform: string,
): boolean {
  if (context.allowedCommands && !context.allowedCommands.includes(id)) return false;
  const definition = SHORTCUT_COMMANDS.find((command) => command.id === id)!;
  if (!definition.editable) return false;
  if (context.workbench === false && definition.scope !== 'app') return false;
  if (!['app', 'workbench'].includes(definition.scope) && definition.scope !== context.scope)
    return false;
  if (id === 'settings.shortcuts' && ['terminal', 'browser'].includes(context.scope)) return false;
  if (id === 'settings.shortcuts' && context.editable) return false;
  if (id === 'chat.mode' && !context.target?.closest('[contenteditable="true"]')) return false;
  if (context.scope === 'terminal' && shortcutAvoidsTerminal(id, platform)) return false;
  return true;
}

/** Matches a single combination for DOM and native guest input. */
export class ShortcutMatcher {
  match(
    event: ShortcutKeyboardEvent,
    context: ShortcutContext,
    platform: string,
  ): { id?: ShortcutCommandId; consumed: boolean } {
    if (event.isComposing || ['Process', 'Control', 'Meta', 'Alt', 'Shift'].includes(event.key))
      return { consumed: false };
    // Chat text selection takes precedence over the default macOS group-focus bindings.
    if (
      platform === 'darwin' &&
      context.scope === 'chat' &&
      context.editable &&
      event.metaKey &&
      event.shiftKey &&
      !event.ctrlKey &&
      !event.altKey &&
      ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(event.key)
    )
      return { consumed: false };
    const command = SHORTCUT_COMMANDS.find(({ id }) => {
      const binding = getShortcutChord(id, platform);
      return (
        commandAllowed(id, context, platform) &&
        binding?.length === 1 &&
        matchesBinding(binding[0]!, event)
      );
    });
    if (!command) return { consumed: false };
    return event.repeat && !['tab.recentNext', 'tab.recentPrevious'].includes(command.id)
      ? { consumed: true }
      : { id: command.id, consumed: true };
  }
}

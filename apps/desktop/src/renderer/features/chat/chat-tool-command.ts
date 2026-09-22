import type { ProviderToolActivityPayload } from '@hearth/contracts';

export interface ChatCommandAction {
  kind: 'read' | 'list-files' | 'search' | 'run';
  command: string;
  target?: string;
  path?: string;
  query?: string;
}

/** Reads an object-shaped value without trusting historical Provider payloads. */
function asRecord(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === 'object' ? (value as Record<string, unknown>) : undefined;
}

/** Extracts the Provider's structured command actions for detailed Timeline rows. */
export function resolveChatCommandActions(tool: ProviderToolActivityPayload): ChatCommandAction[] {
  const data = asRecord(tool.data);
  const params = asRecord(data?.params);
  const item = asRecord(data?.item) ?? asRecord(params?.item);
  if (!Array.isArray(item?.commandActions)) return [];
  return item.commandActions.flatMap<ChatCommandAction>((value) => {
    const action = asRecord(value);
    const type = typeof action?.type === 'string' ? action.type : undefined;
    const command = typeof action?.command === 'string' ? action.command : (tool.target ?? '');
    const path = typeof action?.path === 'string' && action.path ? action.path : undefined;
    const name = typeof action?.name === 'string' && action.name ? action.name : undefined;
    const query = typeof action?.query === 'string' && action.query ? action.query : undefined;
    if (type === 'read')
      return [
        {
          kind: 'read' as const,
          command,
          ...(path ? { path } : {}),
          ...(name || path ? { target: name ?? path } : {}),
        },
      ];
    if (type === 'listFiles')
      return [{ kind: 'list-files' as const, command, ...(path ? { path, target: path } : {}) }];
    if (type === 'search')
      return [
        {
          kind: 'search' as const,
          command,
          ...(path ? { path } : {}),
          ...(query ? { query } : {}),
          ...(path || query ? { target: path ?? query } : {}),
        },
      ];
    if (type === 'unknown')
      return [{ kind: 'run' as const, command, target: command || tool.target }];
    return [] as ChatCommandAction[];
  });
}

/** Maps one structured command action to the shared Timeline action vocabulary. */
export function chatCommandActionKind(
  action: ChatCommandAction,
): ProviderToolActivityPayload['action'] {
  if (action.kind === 'read' || action.kind === 'list-files') return 'read';
  if (action.kind === 'search') return 'search';
  return 'run';
}

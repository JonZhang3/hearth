import { describe, expect, test } from 'bun:test';
import { ProviderToolActivityPayloadSchema } from '@hearth/contracts';
import {
  chatCommandActionKind,
  resolveChatCommandActions,
} from '../src/renderer/features/chat/chat-tool-command';

describe('Chat command actions', () => {
  test('projects structured reads, searches, listings, and shell commands in source order', () => {
    const tool = ProviderToolActivityPayloadSchema.parse({
      toolName: 'commandExecution',
      itemType: 'command',
      action: 'run',
      status: 'completed',
      target: 'combined command',
      data: {
        item: {
          commandActions: [
            { type: 'search', command: 'rg needle src', query: 'needle', path: 'src' },
            {
              type: 'read',
              command: "sed -n '1,80p' src/app.ts",
              name: 'app.ts',
              path: '/workspace/src/app.ts',
            },
            { type: 'listFiles', command: 'rg --files test', path: 'test' },
            { type: 'unknown', command: 'bun test' },
          ],
        },
      },
    });

    const actions = resolveChatCommandActions(tool);
    expect(actions).toEqual([
      { kind: 'search', command: 'rg needle src', path: 'src', query: 'needle', target: 'src' },
      {
        kind: 'read',
        command: "sed -n '1,80p' src/app.ts",
        path: '/workspace/src/app.ts',
        target: 'app.ts',
      },
      { kind: 'list-files', command: 'rg --files test', path: 'test', target: 'test' },
      { kind: 'run', command: 'bun test', target: 'bun test' },
    ]);
    expect(actions.map(chatCommandActionKind)).toEqual(['search', 'read', 'read', 'run']);
  });
});

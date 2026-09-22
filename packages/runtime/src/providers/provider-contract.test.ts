import { describe, expect, test } from 'bun:test';
import { ProviderInstanceConfigSchema } from '@hearth/contracts';
import type { ProviderAdapter } from '../provider-adapter';
import { ClaudeAdapter } from './claude';
import { CodexAdapter } from './codex';
import { OpenCodeAdapter } from './opencode';
import { PiAdapter } from './pi';

const adapters: ProviderAdapter[] = [
  new CodexAdapter(
    ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: 'codex',
    }),
  ),
  new ClaudeAdapter(
    ProviderInstanceConfigSchema.parse({
      instanceId: 'claude',
      kind: 'claude',
      displayName: 'Claude',
      enabled: true,
      binaryPath: 'claude',
    }),
  ),
  new OpenCodeAdapter(
    ProviderInstanceConfigSchema.parse({
      instanceId: 'opencode',
      kind: 'opencode',
      displayName: 'OpenCode',
      enabled: true,
      binaryPath: 'opencode',
    }),
  ),
  new PiAdapter(
    ProviderInstanceConfigSchema.parse({
      instanceId: 'pi',
      kind: 'pi',
      displayName: 'Pi',
      enabled: true,
      binaryPath: 'pi',
    }),
  ),
];

describe('provider adapter contract', () => {
  for (const adapter of adapters) {
    test(`${adapter.config.kind} exposes the complete lifecycle contract`, () => {
      expect(typeof adapter.probe).toBe('function');
      expect(typeof adapter.startSession).toBe('function');
      expect(typeof adapter.recoverSession).toBe('function');
      expect(typeof adapter.sendTurn).toBe('function');
      expect(typeof adapter.interruptTurn).toBe('function');
      expect(typeof adapter.stopSession).toBe('function');
      expect(typeof adapter.dispose).toBe('function');
      expect(typeof adapter.events[Symbol.asyncIterator]).toBe('function');
    });
  }

  test('exposes provider-native operations without a shared optional interface', () => {
    const nativeMethods = new Map<string, string[]>([
      [
        'codex',
        [
          'steerTurn',
          'readThread',
          'forkThread',
          'revertThread',
          'listSkills',
          'startMcpOAuth',
          'accountUsage',
        ],
      ],
      [
        'claude',
        [
          'steerTurn',
          'forkThread',
          'rewindFiles',
          'configure',
          'commands',
          'agents',
          'reloadSkills',
          'contextUsage',
        ],
      ],
      [
        'opencode',
        [
          'steerTurn',
          'messages',
          'forkThread',
          'revert',
          'unrevert',
          'diff',
          'runCommand',
          'mcpConnect',
        ],
      ],
      [
        'pi',
        [
          'steerTurn',
          'followUp',
          'clearQueue',
          'forkThread',
          'navigateTree',
          'compact',
          'setThinkingLevel',
          'reloadResources',
          'respondExtensionUi',
        ],
      ],
    ]);
    for (const adapter of adapters) {
      for (const method of nativeMethods.get(adapter.kind) ?? []) {
        expect(typeof (adapter as unknown as Record<string, unknown>)[method]).toBe('function');
      }
    }
  });
});

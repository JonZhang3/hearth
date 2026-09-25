import { describe, expect, test } from 'bun:test';
import {
  chatPermissionOptions,
  normalizeChatRuntimeMode,
} from '../src/renderer/features/chat/chat-permissions';

describe('chat permission options', () => {
  test('exposes Provider-native runtime modes', () => {
    expect(
      chatPermissionOptions('codex', [
        'codex-default',
        'codex-auto-review',
        'codex-full-access',
      ]).map(({ value }) => value),
    ).toEqual(['codex-default', 'codex-auto-review', 'codex-full-access']);
    expect(
      chatPermissionOptions('claude', [
        'claude-default',
        'claude-accept-edits',
        'claude-auto',
        'claude-bypass',
      ]).map(({ value }) => value),
    ).toEqual(['claude-default', 'claude-accept-edits', 'claude-auto', 'claude-bypass']);
    expect(chatPermissionOptions('opencode', ['provider-default'])).toEqual([]);
    expect(chatPermissionOptions('pi', ['provider-default'])).toEqual([]);
  });

  test('falls back to the Provider-declared default', () => {
    expect(
      normalizeChatRuntimeMode(
        'claude-default',
        ['codex-default', 'codex-auto-review'],
        'codex-auto-review',
      ),
    ).toBe('codex-auto-review');
    expect(
      normalizeChatRuntimeMode(
        'codex-default',
        ['codex-default', 'codex-auto-review'],
        'codex-auto-review',
      ),
    ).toBe('codex-default');
  });
});

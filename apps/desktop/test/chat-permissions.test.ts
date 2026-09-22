import { describe, expect, test } from 'bun:test';
import {
  chatPermissionOptions,
  normalizeChatRuntimeMode,
} from '../src/renderer/features/chat/chat-permissions';

describe('chat permission options', () => {
  test('exposes Provider-native runtime modes', () => {
    expect(chatPermissionOptions('codex').map(({ value }) => value)).toEqual([
      'approval-required',
      'auto-accept-edits',
      'full-access',
    ]);
    expect(chatPermissionOptions('claude').map(({ value }) => value)).toEqual([
      'approval-required',
      'auto-accept-edits',
      'full-access',
    ]);
    expect(chatPermissionOptions('opencode').map(({ value }) => value)).toEqual([
      'approval-required',
      'auto-accept-edits',
      'full-access',
    ]);
    expect(chatPermissionOptions('pi').map(({ value }) => value)).toEqual([
      'approval-required',
      'full-access',
    ]);
  });

  test('maps Pi automatic editing to its equivalent full tool access', () => {
    expect(normalizeChatRuntimeMode('pi', 'auto-accept-edits')).toBe('full-access');
    expect(normalizeChatRuntimeMode('pi', 'approval-required')).toBe('approval-required');
    expect(normalizeChatRuntimeMode('codex', 'auto-accept-edits')).toBe('auto-accept-edits');
  });
});

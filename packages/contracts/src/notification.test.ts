import { describe, expect, test } from 'bun:test';
import {
  NotificationDispatchResultSchema,
  NotificationPermissionStatusSchema,
  SystemNotificationRequestSchema,
} from './notification.ts';
import { TerminalAgentStateSchema } from './terminal.ts';

describe('system notification contracts', () => {
  test('accepts authoritative permission details from the native helper', () => {
    expect(
      NotificationPermissionStatusSchema.parse({
        authorization: 'authorized',
        alert: 'enabled',
        sound: 'disabled',
        authoritative: true,
      }),
    ).toEqual({
      authorization: 'authorized',
      alert: 'enabled',
      sound: 'disabled',
      authoritative: true,
    });
  });

  test('keeps delivery failures distinct from policy and permission outcomes', () => {
    expect(
      NotificationDispatchResultSchema.parse({ state: 'failed', error: 'not allowed' }),
    ).toEqual({ state: 'failed', error: 'not allowed' });
    expect(NotificationDispatchResultSchema.parse({ state: 'permission-blocked' })).toEqual({
      state: 'permission-blocked',
    });
    expect(
      NotificationDispatchResultSchema.safeParse({ state: 'shown', error: 'x'.repeat(513) })
        .success,
    ).toBe(false);
  });

  test('validates user-visible limits by Unicode code points', () => {
    const assistantMessage = `${'a'.repeat(4_095)}😀`;
    const agent = {
      kind: 'codex',
      activity: 'done',
      generation: 1,
      statusSequence: 1,
      updatedAt: '2026-09-08T00:00:00.000Z',
      lastAssistantMessage: assistantMessage,
    };
    expect(TerminalAgentStateSchema.safeParse(agent).success).toBe(true);
    expect(
      TerminalAgentStateSchema.safeParse({ ...agent, lastAssistantMessage: `${assistantMessage}x` })
        .success,
    ).toBe(false);
    expect(TerminalAgentStateSchema.safeParse({ ...agent, lastAssistantMessage: '' }).success).toBe(
      false,
    );
    for (const field of ['interactionMessage', 'toolInput'] as const) {
      expect(
        TerminalAgentStateSchema.safeParse({ ...agent, [field]: assistantMessage }).success,
      ).toBe(true);
      expect(
        TerminalAgentStateSchema.safeParse({ ...agent, [field]: `${assistantMessage}x` }).success,
      ).toBe(false);
    }
    expect(
      TerminalAgentStateSchema.safeParse({ ...agent, toolName: '😀'.repeat(128) }).success,
    ).toBe(true);
    expect(
      TerminalAgentStateSchema.safeParse({ ...agent, toolName: '😀'.repeat(129) }).success,
    ).toBe(false);

    const request = {
      id: 'notification-1',
      category: 'agent-status',
      timing: 'always',
      title: '😀'.repeat(128),
      body: '😀'.repeat(512),
    };
    expect(SystemNotificationRequestSchema.safeParse(request).success).toBe(true);
    expect(SystemNotificationRequestSchema.parse(request).soundMode).toBeUndefined();
    expect(
      SystemNotificationRequestSchema.safeParse({ ...request, soundMode: 'application' }).success,
    ).toBe(true);
    expect(
      SystemNotificationRequestSchema.safeParse({ ...request, soundMode: 'custom' }).success,
    ).toBe(false);
    expect(
      SystemNotificationRequestSchema.safeParse({ ...request, title: `${request.title}x` }).success,
    ).toBe(false);
    expect(SystemNotificationRequestSchema.safeParse({ ...request, body: '' }).success).toBe(false);
  });
});

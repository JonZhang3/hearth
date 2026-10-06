import { describe, expect, test } from 'bun:test';
import type { TerminalAgentState } from '@hearth/contracts';
import {
  buildAgentNotification,
  buildAgentNotificationId,
  resolveNotificationWorkspaceName,
} from '../src/renderer/features/agent-notification';

const labels = {
  assistant: 'Assistant',
  workspace: 'Workspace',
  actions: {
    done: 'finished',
    'waiting-input': 'needs input',
    'waiting-permission': 'needs permission',
  },
  conversation: (title: string) => `Conversation: ${title}`,
  fallbacks: {
    done: 'Turn finished.',
    'waiting-input': 'Input required.',
    'waiting-permission': 'Permission required.',
  },
};
const baseAgent: TerminalAgentState = {
  kind: 'codex',
  activity: 'done',
  generation: 1,
  statusSequence: 2,
  updatedAt: '2026-09-08T00:00:00.000Z',
};

describe('Agent system notification formatting', () => {
  test('combines Project, Workspace, Provider, action, and the final assistant message', () => {
    expect(
      buildAgentNotification({
        agent: { ...baseAgent, lastAssistantMessage: '# Completed\nFixed `Electron` loading.' },
        projectName: 'Hearth',
        workspaceName: 'master',
        labels,
      }),
    ).toEqual({
      title: 'Hearth / master - Codex finished',
      body: 'Completed Fixed Electron loading.',
    });
  });

  test('uses concrete questions and permission tool previews', () => {
    expect(
      buildAgentNotification({
        agent: {
          ...baseAgent,
          kind: 'claude',
          activity: 'waiting-input',
          interactionMessage: 'Which environment?',
        },
        projectName: 'Hearth',
        workspaceName: 'feature',
        labels,
      })?.body,
    ).toBe('Which environment?');
    expect(
      buildAgentNotification({
        agent: {
          ...baseAgent,
          activity: 'waiting-permission',
          toolName: 'shell_command',
          toolInput: 'bun test',
        },
        projectName: 'Hearth',
        workspaceName: 'feature',
        labels,
      })?.body,
    ).toBe('shell_command: bun test');
  });

  test('truncates Unicode safely and derives a non-Git Workspace name', () => {
    const body = buildAgentNotification({
      agent: { ...baseAgent, lastAssistantMessage: '😀'.repeat(200) },
      projectName: 'Hearth',
      workspaceName: 'main',
      labels,
    })?.body;
    expect(Array.from(body ?? '')).toHaveLength(180);
    expect(body?.endsWith('…')).toBe(true);
    expect(resolveNotificationWorkspaceName(null, '/work/hearth')).toBe('hearth');
  });

  test('uses the completion transition sequence so consecutive turns remain distinct', () => {
    expect(buildAgentNotificationId('terminal-1', 1, 4, 'done')).toBe('terminal-1:1:4:done');
    expect(buildAgentNotificationId('terminal-1', 1, 7, 'done')).toBe('terminal-1:1:7:done');
  });

  test('keeps fenced code and following explanation in the notification body', () => {
    const body = buildAgentNotification({
      agent: {
        ...baseAgent,
        lastAssistantMessage: '```typescript\nconst answer = 42;\n```\nThis is the explanation.',
      },
      projectName: 'Hearth',
      workspaceName: 'main',
      labels,
    })?.body;
    expect(body).toContain('const answer = 42;');
    expect(body).toContain('This is the explanation.');
  });

  test('keeps collapsed and unclosed fenced content instead of swallowing it', () => {
    expect(
      buildAgentNotification({
        agent: {
          ...baseAgent,
          lastAssistantMessage: '```typescript const x = 1 Here is the explanation',
        },
        projectName: 'Hearth',
        workspaceName: 'main',
        labels,
      })?.body,
    ).toBe('typescript const x = 1 Here is the explanation');
  });

  test('falls back after Markdown cleanup produces an empty body', () => {
    expect(
      buildAgentNotification({
        agent: { ...baseAgent, lastAssistantMessage: '```', chatTitle: 'Current work' },
        projectName: 'Hearth',
        workspaceName: 'main',
        labels,
      })?.body,
    ).toBe('Conversation: Current work');
    expect(
      buildAgentNotification({
        agent: { ...baseAgent, lastAssistantMessage: '```' },
        projectName: 'Hearth',
        workspaceName: 'main',
        labels,
      })?.body,
    ).toBe('Turn finished.');
  });
});

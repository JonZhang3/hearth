import { describe, expect, test } from 'bun:test';
import { appendFileSync, mkdtempSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { TerminalAgentStateSchema } from '@hearth/contracts';
import {
  mergeAgentChatTitle,
  normalizeAgentChatTitle,
  readAgentSessionChatTitle,
  readAgentSessionLastAssistantMessage,
  readAgentSessionLastAssistantResponse,
  resolveAgentHookChatTitle,
} from './agent-session-title.ts';

describe('Agent Session title', () => {
  test('uses native hook titles before prompt fallbacks', () => {
    expect(
      resolveAgentHookChatTitle('claude', 'userpromptsubmit', {
        hook_event_name: 'UserPromptSubmit',
        prompt: 'Explain this repository',
      }),
    ).toEqual({ title: 'Explain this repository', source: 'prompt' });
    expect(
      resolveAgentHookChatTitle('opencode', 'sessionupdated', {
        type: 'session.updated',
        properties: { info: { title: 'Fix login flow' } },
      }),
    ).toEqual({ title: 'Fix login flow', source: 'native' });
  });

  test('keeps the first prompt until a native title arrives and resets it for a new Session', () => {
    const first = { title: 'First prompt', source: 'prompt' as const };
    expect(mergeAgentChatTitle(first, { title: 'Later prompt', source: 'prompt' }, false)).toEqual(
      first,
    );
    expect(mergeAgentChatTitle(first, { title: 'Native title', source: 'native' }, false)).toEqual({
      title: 'Native title',
      source: 'native',
    });
    expect(mergeAgentChatTitle(first, undefined, true)).toBeUndefined();
  });

  test('normalizes whitespace, controls, and Unicode length', () => {
    expect(normalizeAgentChatTitle('  Fix\n\tlogin\u0000 flow  ')).toBe('Fix login flow');
    expect(Array.from(normalizeAgentChatTitle('你'.repeat(100))!)).toHaveLength(80);
    expect(
      TerminalAgentStateSchema.parse({
        kind: 'codex',
        activity: 'working',
        generation: 1,
        statusSequence: 1,
        updatedAt: new Date(0).toISOString(),
        chatTitle: '😀'.repeat(80),
        chatTitleSource: 'prompt',
      }).chatTitle,
    ).toBe('😀'.repeat(80));
  });

  test('reads native Codex and Claude titles and Pi prompt fallbacks', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-title-'));
    try {
      writeFileSync(
        join(directory, 'session_index.jsonl'),
        [
          JSON.stringify({ id: 'codex-1', thread_name: 'Initial title' }),
          JSON.stringify({ id: 'codex-1', thread_name: 'Current title' }),
        ].join('\n'),
      );
      expect(
        await readAgentSessionChatTitle({
          kind: 'codex',
          providerSessionId: 'codex-1',
          config: { CODEX_HOME: directory },
        }),
      ).toEqual({ title: 'Current title', source: 'native' });

      const claudeFile = join(directory, 'claude.jsonl');
      writeFileSync(
        claudeFile,
        [
          JSON.stringify({
            type: 'message',
            sessionId: 'claude-1',
            message: { role: 'user', content: 'First question' },
          }),
          JSON.stringify({
            type: 'ai-title',
            sessionId: 'claude-1',
            aiTitle: 'Generated discussion title',
          }),
        ].join('\n'),
      );
      expect(
        await readAgentSessionChatTitle({
          kind: 'claude',
          providerSessionId: 'claude-1',
          sessionFile: claudeFile,
          config: {},
        }),
      ).toEqual({ title: 'Generated discussion title', source: 'native' });

      const piFile = join(directory, 'pi.jsonl');
      writeFileSync(
        piFile,
        JSON.stringify({
          type: 'message',
          message: { role: 'user', content: [{ type: 'text', text: 'Build the feature' }] },
        }),
      );
      expect(
        await readAgentSessionChatTitle({
          kind: 'pi',
          providerSessionId: 'pi-1',
          sessionFile: piFile,
          config: {},
        }),
      ).toEqual({ title: 'Build the feature', source: 'prompt' });
      writeFileSync(
        piFile,
        [
          JSON.stringify({
            type: 'message',
            message: { role: 'user', content: 'Build the feature' },
          }),
          JSON.stringify({
            type: 'message',
            timestamp: '2026-01-01T00:02:00.000Z',
            message: { role: 'assistant', content: [{ type: 'text', text: 'Implemented it.' }] },
          }),
        ].join('\n'),
      );
      expect(
        await readAgentSessionLastAssistantMessage({
          kind: 'pi',
          providerSessionId: 'pi-1',
          sessionFile: piFile,
          config: {},
        }),
      ).toBe('Implemented it.');
      expect(
        await readAgentSessionLastAssistantResponse({
          kind: 'pi',
          providerSessionId: 'pi-1',
          sessionFile: piFile,
          config: {},
        }),
      ).toEqual({ message: 'Implemented it.', respondedAt: '2026-01-01T00:02:00.000Z' });
      const turnBoundary = statSync(piFile).size;
      appendFileSync(
        piFile,
        `\n${JSON.stringify({ type: 'message', message: { role: 'user', content: 'Next turn' } })}`,
      );
      expect(
        await readAgentSessionLastAssistantMessage({
          kind: 'pi',
          providerSessionId: 'pi-1',
          sessionFile: piFile,
          config: {},
          afterByteOffset: turnBoundary,
        }),
      ).toBeUndefined();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });
});

test('Pi session_info entry IDs do not hide the latest name or admit a foreign session', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-pi-title-'));
  const sessionFile = join(directory, 'pi.jsonl');
  try {
    writeFileSync(
      sessionFile,
      [
        { type: 'session', id: 'session-id', version: 3 },
        { type: 'message', id: 'entry-1', message: { role: 'user', content: 'First prompt' } },
        { type: 'session_info', id: 'entry-2', parentId: 'entry-1', name: 'Generated title' },
        { type: 'session_info', id: 'entry-3', parentId: 'entry-2', name: 'Renamed title' },
      ]
        .map((entry) => JSON.stringify(entry))
        .join('\n'),
    );
    const input = { kind: 'pi' as const, providerSessionId: 'session-id', sessionFile, config: {} };
    expect(await readAgentSessionChatTitle(input)).toEqual({
      title: 'Renamed title',
      source: 'native',
    });
    expect(
      await readAgentSessionChatTitle({ ...input, providerSessionId: 'foreign' }),
    ).toBeUndefined();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('OpenCode default labels do not displace the first prompt as a native title', () => {
  expect(
    resolveAgentHookChatTitle('opencode', 'sessioncreated', {
      properties: { info: { title: 'New session - 2026-10-17T00:00:00.000Z' } },
    }),
  ).toBeUndefined();
});

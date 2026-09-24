import { expect, test } from 'bun:test';
import { rm } from 'node:fs/promises';
import { dirname } from 'node:path';
import type { TerminalAnnotationDraftParams } from '@hearth/contracts';
import { TerminalManager } from './terminal-manager.ts';

const onePixelPng =
  'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScL/nwAAAABJRU5ErkJggg==';

function harness(activity: string) {
  const writes: string[] = [];
  const session = {
    state: 'running',
    workspaceId: 'workspace',
    tabId: 'terminal',
    paneId: 'pane',
    target: { kind: 'local' },
    agent: { activity, generation: 1, statusSequence: 1 },
  };
  const managed = { session, process: { write: (value: string) => writes.push(value) } };
  const manager = { require: () => managed, sshTargets: {} } as unknown as TerminalManager;
  const input = {
    workspaceId: 'workspace',
    tabId: 'terminal',
    paneId: 'pane',
    sessionId: 'session',
    prompt: 'Feedback: move this\nScreenshot: [[SCREENSHOT_1]]',
    screenshots: [onePixelPng],
  } as TerminalAnnotationDraftParams;
  return { manager, input, writes };
}

test('fills an idle terminal agent with an image path without submitting Enter', async () => {
  const { manager, input, writes } = harness('idle');
  const result = await TerminalManager.prototype.stageAnnotationDraft.call(manager, input);
  expect(result.accepted).toBeTrue();
  expect(writes).toHaveLength(1);
  expect(writes[0]!).toStartWith('\u001b[200~');
  expect(writes[0]!).toEndWith('\u001b[201~');
  expect(writes[0]!).not.toContain('[[SCREENSHOT_1]]');
  const path = /Screenshot: (.+?)\u001b\[201~/.exec(writes[0]!)?.[1];
  expect(path).toEndWith('/1.png');
  await rm(dirname(path!), { recursive: true, force: true });
});

test('does not stage files or paste while the agent is working', async () => {
  const { manager, input, writes } = harness('working');
  await expect(TerminalManager.prototype.stageAnnotationDraft.call(manager, input)).rejects.toThrow(
    'not ready',
  );
  expect(writes).toEqual([]);
});

import { afterEach, describe, expect, test } from 'bun:test';
import type { GenerateCommitMessageResult, WorkspaceId } from '@hearth/contracts';

import {
  clearSourceControlSessionState,
  generateSourceControlCommitMessage,
  getSourceControlComposerState,
  setSourceControlCommitMessage,
} from '../src/renderer/features/source-control/source-control-session-state';

const workspaceId = 'workspace-source-control-session' as WorkspaceId;
const previousWindow = globalThis.window;

function deferred<T>(): { promise: Promise<T>; resolve(value: T): void } {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((next) => {
    resolve = next;
  });
  return { promise, resolve };
}

afterEach(() => {
  clearSourceControlSessionState(workspaceId);
  Object.defineProperty(globalThis, 'window', { configurable: true, value: previousWindow });
});

describe('Source Control composer session state', () => {
  test('keeps generation alive without a mounted panel', async () => {
    const generation = deferred<GenerateCommitMessageResult>();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { hearth: { providers: { generateCommitMessage: () => generation.promise } } },
    });

    const pending = generateSourceControlCommitMessage(workspaceId);
    expect(getSourceControlComposerState(workspaceId).generating).toBe(true);
    generation.resolve({
      status: 'completed',
      message: 'feat: retain state',
      source: 'working-tree',
    });
    await pending;

    expect(getSourceControlComposerState(workspaceId)).toEqual({
      generating: false,
      message: 'feat: retain state',
    });
  });

  test('does not overwrite edits made while generation is running', async () => {
    const generation = deferred<GenerateCommitMessageResult>();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { hearth: { providers: { generateCommitMessage: () => generation.promise } } },
    });
    setSourceControlCommitMessage(workspaceId, 'initial');

    const pending = generateSourceControlCommitMessage(workspaceId);
    setSourceControlCommitMessage(workspaceId, 'manual edit');
    generation.resolve({ status: 'completed', message: 'generated', source: 'staged' });
    await pending;

    expect(getSourceControlComposerState(workspaceId).message).toBe('manual edit');
  });

  test('returns and installs a fresh generated message for an explicit quick commit', async () => {
    let requestedScope: string | undefined;
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: {
        hearth: {
          providers: {
            generateCommitMessage: async (input: { scope: string }) => {
              requestedScope = input.scope;
              return {
                status: 'completed',
                message: 'feat: generated fresh',
                source: 'working-tree',
              };
            },
          },
        },
      },
    });
    setSourceControlCommitMessage(workspaceId, 'manual draft');

    const message = await generateSourceControlCommitMessage(workspaceId, {
      replaceDraft: 'always',
      scope: 'working-tree',
    });

    expect(message).toBe('feat: generated fresh');
    expect(requestedScope).toBe('working-tree');
    expect(getSourceControlComposerState(workspaceId).message).toBe('feat: generated fresh');
  });
});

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
  test('does not overwrite edits made while generation is running', async () => {
    const generation = deferred<GenerateCommitMessageResult>();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      value: { hearth: { providers: { generateCommitMessage: () => generation.promise } } },
    });
    setSourceControlCommitMessage(workspaceId, 'initial');

    const pending = generateSourceControlCommitMessage(workspaceId);
    setSourceControlCommitMessage(workspaceId, 'manual edit');
    generation.resolve({ status: 'completed', message: 'generated' });
    await pending;

    expect(getSourceControlComposerState(workspaceId).message).toBe('manual edit');
  });
});

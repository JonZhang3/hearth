import { describe, expect, test } from 'bun:test';
import { WorkspaceIdSchema } from '@hearth/contracts';

import { CommitMessageGenerator } from './commit-message-generator.ts';
import { HearthRuntimeError } from './errors.ts';
import type { GitManager } from './git-manager.ts';
import type { ProviderRegistry } from './provider-registry.ts';

const workspaceId = WorkspaceIdSchema.parse('10000000-0000-4000-8000-000000000001');

describe('commit message generation', () => {
  test('uses Runtime-owned context and preserves complete plain-text output', async () => {
    let prompt = '';
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Use a Conventional Commit subject.',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'codex', model: 'gpt-5' }),
      generateText: async (_selection: unknown, _cwd: string, input: string) => {
        prompt = input;
        return '  Update Provider settings.\n\nKeep the configuration consistent.  ';
      },
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: async () => ({
        source: 'staged' as const,
        branch: 'feature/provider-settings',
        summary: '1 file changed',
        patch: 'diff --git a/a.ts b/a.ts',
      }),
    } as unknown as GitManager;

    await expect(new CommitMessageGenerator(providers, git).generate(workspaceId)).resolves.toEqual(
      {
        status: 'completed',
        message: 'Update Provider settings.\n\nKeep the configuration consistent.',
        source: 'staged',
      },
    );
    expect(prompt).toContain('Branch: feature/provider-settings');
    expect(prompt).toContain('Writing instructions:\nUse a Conventional Commit subject.');
    expect(prompt).toContain('Do not use tools, inspect files, or modify the workspace.');
    expect(prompt).toContain('Return only the complete commit message as plain text.');
    expect(prompt).not.toContain('one JSON object');
  });

  test('requires an explicit commit-message model', async () => {
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: null,
        commitMessagePrompt: 'Write a concise subject.',
      }),
      resolveCommitMessageSelection: () => null,
    } as unknown as ProviderRegistry;
    const git = {} as GitManager;

    await expect(
      new CommitMessageGenerator(providers, git).generate(workspaceId),
    ).rejects.toMatchObject({ code: 'MODEL_NOT_FOUND' });
  });

  test('cancels only the active generation for the requested Workspace', async () => {
    let activeSignal: AbortSignal | undefined;
    let resolveStarted!: () => void;
    const started = new Promise<void>((resolve) => {
      resolveStarted = resolve;
    });
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Write a concise subject.',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'codex', model: 'gpt-5' }),
      generateText: async (
        _selection: unknown,
        _cwd: string,
        _prompt: string,
        signal: AbortSignal,
      ) => {
        activeSignal = signal;
        resolveStarted();
        return new Promise<string>((_resolve, reject) => {
          signal.addEventListener(
            'abort',
            () => reject(new HearthRuntimeError('TEXT_GENERATION_CANCELLED', 'cancelled')),
            { once: true },
          );
        });
      },
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: async () => ({
        source: 'staged' as const,
        branch: 'main',
        summary: '',
        patch: '',
      }),
    } as unknown as GitManager;
    const generator = new CommitMessageGenerator(providers, git);

    const generation = generator.generate(workspaceId);
    await started;

    expect(generator.cancel(workspaceId)).toEqual({ cancelled: true });
    expect(activeSignal?.aborted).toBe(true);
    await expect(generation).resolves.toEqual({ status: 'cancelled' });
    expect(generator.cancel(workspaceId)).toEqual({ cancelled: false });
  });

  test('settles cancellation while Git context collection is still pending', async () => {
    let contextSignal: AbortSignal | undefined;
    let resolveContextStarted!: () => void;
    const contextStarted = new Promise<void>((resolve) => {
      resolveContextStarted = resolve;
    });
    let providerCalls = 0;
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Write a concise subject.',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'codex', model: 'gpt-5' }),
      generateText: async () => {
        providerCalls += 1;
        return 'Unexpected';
      },
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: (_workspaceId: unknown, _scope: unknown, signal: AbortSignal) => {
        contextSignal = signal;
        resolveContextStarted();
        return new Promise<never>(() => undefined);
      },
    } as unknown as GitManager;
    const generator = new CommitMessageGenerator(providers, git);

    const generation = generator.generate(workspaceId);
    await contextStarted;

    expect(generator.cancel(workspaceId)).toEqual({ cancelled: true });
    await expect(generation).resolves.toEqual({ status: 'cancelled' });
    expect(contextSignal?.aborted).toBe(true);
    expect(providerCalls).toBe(0);
  });

  test('preserves Git context failures when generation was not cancelled', async () => {
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Write a concise subject.',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'codex', model: 'gpt-5' }),
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: async () => {
        throw new HearthRuntimeError('GIT_OPERATION_FAILED', 'Git failed.');
      },
    } as unknown as GitManager;

    await expect(
      new CommitMessageGenerator(providers, git).generate(workspaceId),
    ).rejects.toMatchObject({
      code: 'GIT_OPERATION_FAILED',
    });
  });

  test('rejects an empty plain-text response', async () => {
    const providers = {
      getApplicationSettings: () => ({
        checkForUpdates: true,
        commitMessageModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: 'Write a concise message.',
      }),
      resolveCommitMessageSelection: () => ({ instanceId: 'codex', model: 'gpt-5' }),
      generateText: async () => ' \n ',
    } as unknown as ProviderRegistry;
    const git = {
      getWorkspacePath: () => '/trusted/workspace',
      commitMessageContext: async () => ({
        source: 'staged' as const,
        branch: 'main',
        summary: '',
        patch: 'diff',
      }),
    } as unknown as GitManager;

    await expect(
      new CommitMessageGenerator(providers, git).generate(workspaceId),
    ).rejects.toMatchObject({ code: 'TEXT_GENERATION_INVALID' });
  });
});

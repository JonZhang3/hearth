import { describe, expect, test } from 'bun:test';

import { flushChatDrafts, registerChatDraftFlusher } from '../src/renderer/features/chat/chat-draft-save-coordinator';

describe('Chat draft save coordinator', () => {
  test('flushes mounted Chat editors before shutdown', async () => {
    let flushCount = 0;
    const unregister = registerChatDraftFlusher('thread-mounted', async () => {
      flushCount += 1;
    });

    await flushChatDrafts();
    expect(flushCount).toBe(1);
    unregister();
    await flushChatDrafts();
  });

  test('waits for an unmount-triggered save', async () => {
    let resolveSave: (() => void) | undefined;
    const unregister = registerChatDraftFlusher('thread-unmounted', () => new Promise<void>((resolve) => {
      resolveSave = resolve;
    }));

    unregister();
    const shutdown = flushChatDrafts();
    await Promise.resolve();
    expect(resolveSave).toBeDefined();
    resolveSave?.();
    await shutdown;
  });

  test('rejects shutdown after a draft save failure', async () => {
    const unregister = registerChatDraftFlusher('thread-failed', async () => {
      throw new Error('draft write failed');
    });

    await expect(flushChatDrafts()).rejects.toThrow('Chat drafts could not be saved');
    unregister();
    await expect(flushChatDrafts()).rejects.toThrow('Chat drafts could not be saved');
    const clearFailure = registerChatDraftFlusher('thread-failed', async () => undefined);
    await flushChatDrafts();
    clearFailure();
    await flushChatDrafts();
  });

  test('retries a failed unmounted draft on the next shutdown request', async () => {
    let attempts = 0;
    const unregister = registerChatDraftFlusher('thread-retry', async () => {
      attempts += 1;
      if (attempts === 1) throw new Error('transient failure');
    });

    unregister();
    await Promise.resolve();
    await flushChatDrafts();
    expect(attempts).toBe(2);
  });
});

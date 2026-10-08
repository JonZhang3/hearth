import { expect, test } from 'bun:test';
import { createHighlighter } from 'shiki';
import { COLOR_THEMES } from '@hearth/ui/lib/color-themes';
import type { AgentCodeTokenLines } from '../../../packages/ui/src/components/agents/agent-code';
import {
  agentCodeKey,
  cachedAgentCode,
  requestAgentCode,
} from '../../../packages/ui/src/components/agents/agent-code-resource';

test('Worker highlighting matches the selected palette and both modes', async () => {
  const worker = new Worker(
    new URL('../../../packages/ui/src/components/agents/agent-code.worker.ts', import.meta.url),
    { type: 'module' },
  );
  const engine = await createHighlighter({
    themes: ['github-light', 'github-dark'],
    langs: ['typescript'],
  });
  try {
    const code = 'const value = { unicode: "你好 👩‍💻", count: 42 };\n// complete highlighting';
    const received = new Promise<AgentCodeTokenLines>((resolve, reject) => {
      worker.onmessage = (event) => resolve(event.data.lines);
      worker.onerror = reject;
    });
    worker.postMessage({ id: 1, language: 'typescript', code });
    const expected = engine
      .codeToTokensWithThemes(code, {
        lang: 'typescript',
        themes: { light: 'github-light', dark: 'github-dark' },
      })
      .map((line) =>
        line.map((token) => ({
          content: token.content,
          offset: token.offset,
          light:
            token.variants.light?.color === engine.getTheme('github-light').fg
              ? undefined
              : token.variants.light?.color,
          dark:
            token.variants.dark?.color === engine.getTheme('github-dark').fg
              ? undefined
              : token.variants.dark?.color,
        })),
      );
    const colors = (lines: AgentCodeTokenLines) =>
      lines.map((line) =>
        line.flatMap((token) =>
          token.content.split('').map((content, index) => ({
            content,
            offset: token.offset + index,
            light: token.light,
            dark: token.dark,
          })),
        ),
      );
    expect(colors(await received)).toEqual(colors(expected));
  } finally {
    worker.terminate();
    engine.dispose();
  }
});

test('Worker switches all theme families without reusing another family tokens', async () => {
  const worker = new Worker(
    new URL('../../../packages/ui/src/components/agents/agent-code.worker.ts', import.meta.url),
    { type: 'module' },
  );
  const themes = [
    ...new Set(COLOR_THEMES.flatMap((theme) => [theme.light.syntax, theme.dark.syntax])),
  ];
  const engine = await createHighlighter({ themes, langs: ['typescript'] });
  try {
    for (const theme of COLOR_THEMES) {
      const code = 'const greeting = "你好";';
      const received = new Promise<AgentCodeTokenLines>((resolve, reject) => {
        worker.onmessage = (event) =>
          event.data.error ? reject(new Error(theme.id)) : resolve(event.data.lines);
        worker.onerror = reject;
      });
      worker.postMessage({ id: 1, language: 'typescript', code, theme: theme.id });
      const expected = engine.codeToTokensWithThemes(code, {
        lang: 'typescript',
        themes: { light: theme.light.syntax, dark: theme.dark.syntax },
      });
      const flatten = (lines: AgentCodeTokenLines) =>
        lines.flatMap((line) =>
          line.flatMap((token) =>
            [...token.content].map((content) => ({
              content,
              light: token.light,
              dark: token.dark,
            })),
          ),
        );
      expect(flatten(await received)).toEqual(
        flatten(
          expected.map((line) =>
            line.map((token) => ({
              content: token.content,
              offset: token.offset,
              light:
                token.variants.light?.color === engine.getTheme(theme.light.syntax).fg
                  ? undefined
                  : token.variants.light?.color,
              dark:
                token.variants.dark?.color === engine.getTheme(theme.dark.syntax).fg
                  ? undefined
                  : token.variants.dark?.color,
            })),
          ),
        ),
      );
    }
  } finally {
    worker.terminate();
    engine.dispose();
  }
});

test('highlight jobs deduplicate, cancel queued work, recover failure, and obey byte budgets', async () => {
  const original = globalThis.Worker;
  const workers: FakeWorker[] = [];
  class FakeWorker {
    onmessage?: (event: { data: unknown }) => void;
    onerror?: () => void;
    onmessageerror?: () => void;
    sent: Array<{ id: number; code: string }> = [];
    constructor() {
      workers.push(this);
    }
    terminate() {}
    postMessage(message: { id: number; code: string }) {
      this.sent.push(message);
    }
    finish() {
      const request = this.sent.at(-1)!;
      this.onmessage?.({
        data: { id: request.id, lines: [[{ content: request.code, offset: 0 }]] },
      });
    }
  }
  globalThis.Worker = FakeWorker as never;
  try {
    const first = requestAgentCode('dedup', 'text');
    const duplicate = requestAgentCode('dedup', 'text');
    const canceled = requestAgentCode('cancel-queued', 'text');
    canceled.release();
    expect(first.promise).toBe(duplicate.promise);
    expect(workers[0]!.sent).toHaveLength(1);
    workers[0]!.finish();
    await first.promise;
    await canceled.promise;
    expect(workers[0]!.sent).toHaveLength(1);
    expect(cachedAgentCode(agentCodeKey('dedup', 'text'))).toBeDefined();
    expect(cachedAgentCode(agentCodeKey('dedup', 'text', 'catppuccin'))).toBeUndefined();
    const themed = requestAgentCode('dedup', 'text', 'catppuccin');
    workers[0]!.finish();
    await themed.promise;
    themed.release();
    expect(cachedAgentCode(agentCodeKey('dedup', 'text', 'catppuccin'))).toBeDefined();
    first.release();
    duplicate.release();
    const failed = requestAgentCode('failed-job', 'text');
    workers[0]!.onerror?.();
    expect(await failed.promise).toBeUndefined();
    const retry = requestAgentCode('retry-job', 'text');
    expect(workers).toHaveLength(2);
    workers[1]!.finish();
    await retry.promise;
    retry.release();
    const oversizedCode = 'x'.repeat(1024 * 1024);
    const oversized = requestAgentCode(oversizedCode, 'text');
    workers[1]!.finish();
    await oversized.promise;
    oversized.release();
    expect(cachedAgentCode(agentCodeKey(oversizedCode, 'text'))).toBeUndefined();
    for (let index = 0; index < 50; index++) {
      const code = `budget-${index}:${'x'.repeat(100_000)}`;
      const request = requestAgentCode(code, 'text');
      workers[1]!.finish();
      await request.promise;
      request.release();
    }
    expect(
      cachedAgentCode(agentCodeKey(`budget-0:${'x'.repeat(100_000)}`, 'text')),
    ).toBeUndefined();
    expect(cachedAgentCode(agentCodeKey(`budget-49:${'x'.repeat(100_000)}`, 'text'))).toBeDefined();
  } finally {
    workers.at(-1)?.onerror?.();
    globalThis.Worker = original;
  }
});

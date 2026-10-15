import fs from 'node:fs';
import { describe, expect, test } from 'bun:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { TooltipProvider } from '@hearth/ui/components/tooltip';

import { ChatMarkdown, parseChatCodeBlockNode } from '../src/renderer/features/chat/chat-markdown';

describe('Chat Markdown code blocks', () => {
  for (const language of ['', 'text', 'typescript', 'python', 'unknown', 'diff', 'patch', 'DIFF']) {
    test(`hides all code controls in user messages for ${language || 'unlabelled'} fences`, () => {
      const render = (codeBlockVariant: 'compact' | 'default') =>
        renderToStaticMarkup(
          createElement(
            TooltipProvider,
            null,
            createElement(ChatMarkdown, {
              content: `\`\`\`${language}\n-example before\n+example after\n\`\`\``,
              streaming: false,
              codeBlockVariant,
              onOpenFile: () => {},
            }),
          ),
        );
      const user = render('compact');
      expect(user).toContain('data-slot="code-block"');
      expect(user).toContain('example');
      expect(user).not.toContain('<button');
      expect(user).not.toContain('<header');
      expect(render('default')).toContain('<button');
    });
  }

  test('uses the CodeBlock path for an unlabelled fence', () => {
    expect(
      parseChatCodeBlockNode({
        type: 'element',
        tagName: 'pre',
        children: [
          {
            type: 'element',
            tagName: 'code',
            properties: {},
            children: [{ type: 'text', value: 'const value = 1;\n' }],
            position: { start: { offset: 12, line: 2 } },
          },
        ],
      }),
    ).toEqual({ code: 'const value = 1;', language: 'text', sourceOffset: 12 });
  });

  test('preserves a fence language for CodeBlock normalization', () => {
    expect(
      parseChatCodeBlockNode({
        type: 'element',
        tagName: 'pre',
        children: [
          {
            type: 'element',
            tagName: 'code',
            properties: { className: ['language-python'] },
            children: [{ type: 'text', value: 'print("hello")\n' }],
            position: { start: { line: 4 } },
          },
        ],
      }),
    ).toEqual({ code: 'print("hello")', language: 'python', sourceOffset: 4 });
  });

  test('does not classify a non-code pre node as a code block', () => {
    expect(
      parseChatCodeBlockNode({
        type: 'element',
        tagName: 'pre',
        children: [{ type: 'text', value: 'plain preformatted text' }],
      }),
    ).toBeUndefined();
  });

  test('isolates the CodeBlock surface from message bubble descendant styles', () => {
    const chatMarkdownSource = fs.readFileSync(
      new URL('../src/renderer/features/chat/chat-markdown.tsx', import.meta.url),
      'utf8',
    );
    const codeBlockSource = fs.readFileSync(
      new URL('../../../packages/ui/src/components/agents/code-block.tsx', import.meta.url),
      'utf8',
    );

    expect(chatMarkdownSource).toContain("'not-prose my-4'");
    expect(codeBlockSource).toContain('data-slot="code-block"');
    expect(codeBlockSource).toContain('!m-0 !rounded-none !bg-transparent !p-0');
    expect(codeBlockSource).toContain('!rounded-none !bg-transparent !p-0 !text-[length:inherit]');
  });
});

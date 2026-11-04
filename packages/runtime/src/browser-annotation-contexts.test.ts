import { expect, test } from 'bun:test';
import type { ChatContext } from '@hearth/contracts';
import { formatAgentContexts } from './chat-manager.ts';

const context = (id: string, comment: string): ChatContext => ({
  id,
  kind: 'browser',
  label: comment,
  text: `Feedback: ${comment}\nRegion 1: x=10, y=20, 30x40`,
  browserAnnotation: {
    comment,
    targetLabel: 'region',
    baseText: 'Region 1: x=10, y=20, 30x40',
    pageUrl: 'https://example.com/page',
    pageTitle: 'Example',
    viewport: { width: 800, height: 600 },
    imageId: '00000000-0000-4000-8000-000000000001',
  },
});

test('removes query credentials from older Browser contexts', () => {
  const older = {
    ...context('00000000-0000-4000-8000-000000000014', 'Older'),
    text: 'Browser annotation:\nURL: https://example.com/page?token=secret#part\nComment: Older',
    browserAnnotation: {
      comment: 'Older',
      targetLabel: 'region',
      baseText: 'Browser annotation:',
    },
  } satisfies ChatContext;
  const output = formatAgentContexts([older]).join('\n');
  expect(output).toContain('URL: https://example.com/page');
  expect(output).not.toContain('secret');
});

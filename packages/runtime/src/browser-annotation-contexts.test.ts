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

test('groups ordered Browser contexts and binds each screenshot to its feedback', () => {
  const output = formatAgentContexts(
    [
      context('00000000-0000-4000-8000-000000000011', 'First'),
      context('00000000-0000-4000-8000-000000000012', 'Second'),
      {
        id: '00000000-0000-4000-8000-000000000013',
        kind: 'file',
        label: 'file',
        text: 'File: src/app.ts',
      },
    ],
    [
      {
        id: '00000000-0000-4000-8000-000000000001',
        name: 'browser.png',
        mimeType: 'image/png',
        sizeBytes: 100,
      },
    ],
  ).join('\n\n');
  expect(output.match(/## Browser feedback/g)).toHaveLength(1);
  expect(output).toContain('URL: https://example.com/page');
  expect(output).toContain('Viewport: 800x600');
  expect(output.indexOf('Feedback: First')).toBeLessThan(output.indexOf('Feedback: Second'));
  expect(output.indexOf('Screenshot: attached image')).toBeGreaterThan(
    output.indexOf('Feedback: First'),
  );
  expect(output).toContain('Screenshot: attached image 1');
  expect(output.indexOf('File: src/app.ts')).toBeGreaterThan(output.indexOf('Feedback: Second'));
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

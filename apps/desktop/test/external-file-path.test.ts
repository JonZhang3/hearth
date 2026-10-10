import { expect, test } from 'bun:test';
import { resolveExternalFilePath } from '../src/renderer/features/files/external-file-path';

test('resolves external Markdown resources without treating web URLs or anchors as files', () => {
  expect(resolveExternalFilePath('/outside/docs/read me.md', '../images/picture.png')).toBe(
    '/outside/images/picture.png',
  );
  expect(resolveExternalFilePath('/outside/docs/read me.md', '/other/source.ts#L7')).toBe(
    '/other/source.ts',
  );
  expect(resolveExternalFilePath('C:\\outside\\docs\\read me.md', '../picture.png')).toBe(
    'C:/outside/picture.png',
  );
  expect(resolveExternalFilePath('/outside/doc.md', 'file:///other/read%20me.md')).toBe(
    '/other/read me.md',
  );
  for (const target of [
    'https://example.com',
    'javascript:alert(1)',
    '#heading',
    'file://remote/share',
    'file:///bad%00name',
  ])
    expect(resolveExternalFilePath('/outside/doc.md', target)).toBeUndefined();
});

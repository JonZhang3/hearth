import { describe, expect, test } from 'bun:test';
import {
  buildChatFileParentSuffixes,
  chatFileReferencePaths,
  chatExternalReferencePaths,
  confirmChatFileLink,
  extractChatFileLinks,
  resolveChatFileLink,
  resolveChatDirectoryCandidate,
  resolveChatInlineCodeFileLink,
} from '../src/renderer/features/chat/chat-file-links';

describe('Chat file links', () => {
  // Synthetic paths exercise link parsing without accessing the host filesystem.
  const workspace = '/workspace/hearth';

  test('bounds and deduplicates external reference queries', () => {
    const links = Array.from({ length: 105 }, (_, index) =>
      resolveChatFileLink(`/outside/path${index}`, workspace)!,
    );
    expect(chatExternalReferencePaths([...links, links[0]!])).toEqual(
      links.slice(0, 100).map(({ path }) => path),
    );
  });

  test('resolves Workspace-relative paths with source positions', () => {
    expect(resolveChatFileLink('packages/ui/src/index.ts:42:7', workspace)).toEqual({
      path: 'packages/ui/src/index.ts',
      sourcePath: 'packages/ui/src/index.ts',
      relativePath: 'packages/ui/src/index.ts',
      line: 42,
      column: 7,
      openable: false,
    });
  });

  test('marks only Runtime-confirmed paths as openable', () => {
    const parsed = resolveChatFileLink('preload/index.ts:8', workspace);
    expect(parsed).toBeDefined();
    expect(
      confirmChatFileLink(parsed!, 'apps/desktop/src/preload/index.ts', workspace),
    ).toMatchObject({
      path: `${workspace}/apps/desktop/src/preload/index.ts`,
      relativePath: 'apps/desktop/src/preload/index.ts',
      line: 8,
      openable: true,
    });
  });

  test('confirms directory icons without making directories openable as files', () => {
    const target = resolveChatDirectoryCandidate('apps', workspace)!;
    expect(target).toMatchObject({ relativePath: 'apps', openable: false });
    expect(confirmChatFileLink(target, 'apps', workspace, 'directory')).toMatchObject({
      path: `${workspace}/apps`,
      pathKind: 'directory',
      openable: false,
    });
    for (const value of [
      'https://example.com',
      '/api/v1',
      '../apps',
      'npm run',
      '*.ts',
      'node.meta',
    ])
      expect(resolveChatDirectoryCandidate(value, workspace)).toBeUndefined();
    expect(
      extractChatFileLinks('[Apps](apps) and `apps` and `apps/desktop`', workspace).map(
        ({ relativePath }) => relativePath,
      ),
    ).toEqual(['apps', 'apps', 'apps/desktop']);
  });

  test('keeps explicit links and Composer references ahead of 100 ordinary code probes', () => {
    const code = Array.from({ length: 100 }, (_, index) => `\`symbol${index}\``).join(' ');
    const links = extractChatFileLinks(
      `${code} [File](AGENTS.md) [Folder](apps) \`src/main.ts\``,
      workspace,
    );
    const context = {
      path: 'selected',
      sourcePath: 'selected',
      relativePath: 'selected',
      openable: false,
    };
    const paths = chatFileReferencePaths([context, ...links]);
    expect(paths).toHaveLength(100);
    expect(paths.slice(0, 4)).toEqual(['selected', 'AGENTS.md', 'apps', 'src/main.ts']);
    expect(paths).not.toContain('symbol99');
    expect(
      chatFileReferencePaths(extractChatFileLinks('`apps` [Folder](apps)', workspace)),
    ).toEqual(['apps']);
  });

  test('supports file URLs and keeps outside-Workspace files non-openable', () => {
    expect(resolveChatFileLink('file:///outside/file.ts#L8C2', workspace)).toEqual({
      path: '/outside/file.ts',
      sourcePath: '/outside/file.ts',
      line: 8,
      column: 2,
      openable: false,
    });
  });

  test('does not reinterpret web links as files', () => {
    expect(resolveChatFileLink('https://example.com/file.ts', workspace)).toBeUndefined();
  });

  test('requires strong path evidence before linking inline code', () => {
    expect(resolveChatInlineCodeFileLink('0.04', workspace)).toBeUndefined();
    expect(resolveChatInlineCodeFileLink('0.10–0.12', workspace)).toBeUndefined();
    expect(resolveChatInlineCodeFileLink('node.meta', workspace)).toBeUndefined();
    expect(resolveChatInlineCodeFileLink('origin/main', workspace)).toBeUndefined();
    expect(resolveChatInlineCodeFileLink('127.0.0.1:3000', workspace)).toBeUndefined();
    expect(resolveChatInlineCodeFileLink('example.com/index.html', workspace)).toBeUndefined();
    expect(resolveChatInlineCodeFileLink('src/main.ts', workspace)).toMatchObject({
      relativePath: 'src/main.ts',
    });
    expect(resolveChatInlineCodeFileLink('script.ts:10', workspace)).toMatchObject({
      relativePath: 'script.ts',
      line: 10,
    });
  });

  test('does not reinterpret root-relative web routes as files', () => {
    expect(resolveChatInlineCodeFileLink('/api/v1', workspace)).toBeUndefined();
    expect(resolveChatInlineCodeFileLink('/api/v2', workspace)).toBeUndefined();
    expect(resolveChatInlineCodeFileLink('/public', workspace)).toBeUndefined();
    expect(resolveChatInlineCodeFileLink('/assets/app.js', workspace)).toMatchObject({
      sourcePath: '/assets/app.js',
    });
    expect(resolveChatInlineCodeFileLink('/usr/local/bin', workspace)).toMatchObject({
      sourcePath: '/usr/local/bin',
    });
    expect(resolveChatInlineCodeFileLink(`${workspace}/packages/ui`, workspace)).toMatchObject({
      relativePath: 'packages/ui',
    });
  });

  test('supports angle brackets and strips query or hash decorations', () => {
    expect(resolveChatFileLink('<packages/ui/src/index.ts?plain=1#L12>', workspace)).toMatchObject({
      relativePath: 'packages/ui/src/index.ts',
      line: 12,
      openable: false,
    });
  });

  test('compares Windows Workspace paths without case sensitivity', () => {
    expect(
      resolveChatFileLink('c:\\work\\hearth\\src\\index.ts:9', 'C:\\Work\\Hearth'),
    ).toMatchObject({
      relativePath: 'src/index.ts',
      line: 9,
      openable: false,
    });
  });

  test('preserves UNC paths and rejects executable URL schemes', () => {
    expect(resolveChatFileLink('\\\\server\\share\\file.ts', '\\\\server\\share')).toMatchObject({
      relativePath: 'file.ts',
      openable: false,
    });
    expect(resolveChatFileLink('javascript:alert(1)', workspace)).toBeUndefined();
  });

  test('extracts file references outside fenced code only', () => {
    const links = extractChatFileLinks(
      '[main](apps/desktop/src/main/index.ts) and `preload/index.ts`\n```ts\n`ignored.ts`\n```',
      workspace,
    );
    expect(links.map(({ sourcePath }) => sourcePath)).toEqual([
      'apps/desktop/src/main/index.ts',
      'preload/index.ts',
    ]);
  });

  test('keeps ambiguous inline code while preserving explicit file links', () => {
    const links = extractChatFileLinks(
      '`0.04` and `node.meta` and [package](package.json) and `src/main.ts`',
      workspace,
    );
    expect(links.map(({ sourcePath }) => sourcePath)).toEqual(['package.json', 'src/main.ts']);
  });

  test('extracts reference-style links and raw HTML anchors', () => {
    const links = extractChatFileLinks(
      '[main][entry]\n\n[entry]: apps/desktop/src/main/index.ts\n\n<a href="apps/desktop/src/preload/index.ts">preload</a>',
      workspace,
    );

    expect(links.map(({ sourcePath }) => sourcePath)).toEqual([
      'apps/desktop/src/main/index.ts',
      'apps/desktop/src/preload/index.ts',
    ]);
  });

  test('ignores inline code inside fenced code and external or dangerous links', () => {
    const links = extractChatFileLinks(
      '[web](https://example.com/file.ts) [unsafe](javascript:alert(1)) `src/kept.ts`\n```ts\n`src/ignored.ts`\n```',
      workspace,
    );

    expect(links.map(({ sourcePath }) => sourcePath)).toEqual(['src/kept.ts']);
  });

  test('adds the shortest distinguishing parent suffix for matching filename stems', () => {
    const suffixes = buildChatFileParentSuffixes([
      '/workspace/apps/desktop/src/main/index.ts',
      '/workspace/apps/desktop/src/preload/index.ts',
      '/workspace/apps/desktop/src/renderer/index.tsx',
    ]);
    expect(suffixes.get('/workspace/apps/desktop/src/main/index.ts')).toBe('src/main');
    expect(suffixes.get('/workspace/apps/desktop/src/preload/index.ts')).toBe('src/preload');
    expect(suffixes.get('/workspace/apps/desktop/src/renderer/index.tsx')).toBe('src/renderer');
  });

  test('expands through colliding parent names and ignores repeated references', () => {
    const suffixes = buildChatFileParentSuffixes([
      '/workspace/packages/a/src/index.ts',
      '/workspace/apps/a/src/index.ts',
      '/workspace/apps/a/src/index.ts',
    ]);
    expect(suffixes.get('/workspace/packages/a/src/index.ts')).toBe('packages/a/src');
    expect(suffixes.get('/workspace/apps/a/src/index.ts')).toBe('apps/a/src');
    expect(suffixes.size).toBe(2);
  });
});

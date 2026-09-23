import { describe, expect, test } from 'bun:test';
import { ProviderToolActivityPayloadSchema } from '@hearth/contracts';
import {
  resolveChatToolPath,
  resolveChatToolSearch,
} from '../src/renderer/features/chat/chat-tool-presentation';

describe('Chat tool targets', () => {
  test('shows full relative paths inside the Workspace and absolute paths outside it', () => {
    expect(resolveChatToolPath('/repo/src/deep/file.ts', '/repo')).toEqual({
      displayPath: 'src/deep/file.ts',
      fullPath: '/repo/src/deep/file.ts',
      relativePath: 'src/deep/file.ts',
      directory: false,
    });
    expect(resolveChatToolPath('/other/src/deep/file.ts', '/repo')).toEqual({
      displayPath: '/other/src/deep/file.ts',
      fullPath: '/other/src/deep/file.ts',
      directory: false,
    });
    expect(resolveChatToolPath('src', '/repo', true)).toEqual({
      displayPath: 'src',
      fullPath: '/repo/src',
      relativePath: 'src',
      directory: true,
    });
  });

  test('compares Windows paths without losing the complete path', () => {
    expect(resolveChatToolPath('C:\\Work\\App\\src\\main.ts', 'c:\\work\\app')).toEqual({
      displayPath: 'src/main.ts',
      fullPath: 'C:/Work/App/src/main.ts',
      relativePath: 'src/main.ts',
      directory: false,
    });
    expect(resolveChatToolPath('D:\\notes\\readme.md', 'c:\\work\\app')?.displayPath).toBe(
      'D:\\notes\\readme.md',
    );
  });

  test('resolves extensionless files and nested directories from structured targets', () => {
    expect(resolveChatToolPath('Dockerfile', '/repo')).toEqual({
      displayPath: 'Dockerfile',
      fullPath: '/repo/Dockerfile',
      relativePath: 'Dockerfile',
      directory: false,
    });
    expect(resolveChatToolPath('src/components', '/repo', true)).toEqual({
      displayPath: 'src/components',
      fullPath: '/repo/src/components',
      relativePath: 'src/components',
      directory: true,
    });
    expect(resolveChatToolPath('../shared/Dockerfile', '/repo')).toEqual({
      displayPath: '/shared/Dockerfile',
      fullPath: '/shared/Dockerfile',
      directory: false,
    });
    expect(resolveChatToolPath('src/../Dockerfile', '/repo')).toEqual({
      displayPath: 'Dockerfile',
      fullPath: '/repo/Dockerfile',
      relativePath: 'Dockerfile',
      directory: false,
    });
  });

  test('keeps workspace roots and Windows paths normalized', () => {
    expect(resolveChatToolPath('Dockerfile', '/')).toMatchObject({
      fullPath: '/Dockerfile',
      relativePath: 'Dockerfile',
    });
    expect(resolveChatToolPath('Dockerfile', 'C:\\Work\\App\\')).toMatchObject({
      fullPath: 'C:/Work/App/Dockerfile',
      relativePath: 'Dockerfile',
    });
    expect(
      resolveChatToolPath('C:\\Work\\App\\src\\components', 'c:\\work\\app', true),
    ).toMatchObject({
      fullPath: 'C:/Work/App/src/components',
      relativePath: 'src/components',
    });
    expect(
      resolveChatToolPath('\\\\Server\\Share\\src\\Dockerfile', '\\\\server\\share'),
    ).toMatchObject({
      fullPath: '//Server/Share/src/Dockerfile',
      relativePath: 'src/Dockerfile',
    });
  });

  test('keeps search queries distinct from explicit scopes', () => {
    const tool = ProviderToolActivityPayloadSchema.parse({
      toolName: 'grep',
      itemType: 'search',
      action: 'search',
      target: 'token',
      input: { query: 'token', path: 'src' },
      status: 'completed',
    });
    expect(resolveChatToolSearch(tool)).toEqual({ query: 'token', scope: 'src' });
    expect(resolveChatToolPath(undefined, '/repo')).toBeUndefined();
  });
});

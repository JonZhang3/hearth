import { describe, expect, test } from 'bun:test';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { PluginRegistry } from './plugin-registry.ts';
import { bundledPluginFiles } from './bundled-plugins.ts';

function fixture() {
  let disabled: string[] = [];
  let changes = 0;
  const plugins = new PluginRegistry(
    () => disabled,
    (ids) => {
      disabled = ids;
    },
    () => changes++,
  );
  return {
    plugins,
    changes: () => changes,
    reload: () =>
      new PluginRegistry(
        () => disabled,
        (ids) => {
          disabled = ids;
        },
      ),
  };
}
const id = 'hearth.code-simplifier';

describe('bundled plugins', () => {
  test('rejects unknown plugins, malformed paths and missing resources', () => {
    expect(() => fixture().plugins.read('../LICENSE')).toThrow();
    expect(
      () =>
        new PluginRegistry(
          () => [],
          () => {},
          undefined,
          { ...bundledPluginFiles, 'code-simplifier/.mcp.json': '{}' },
        ),
    ).toThrow('Unsupported');
    expect(
      () =>
        new PluginRegistry(
          () => [],
          () => {},
          undefined,
          { '../x': 'x' },
        ),
    ).toThrow();
    const files = { ...bundledPluginFiles };
    delete files['code-simplifier/skills/code-simplifier/SKILL.md'];
    expect(
      () =>
        new PluginRegistry(
          () => [],
          () => {},
          undefined,
          files,
        ),
    ).toThrow();
  });
  test('expands only explicit unquoted invocations and blocks disabled old messages', () => {
    const { plugins } = fixture();
    expect(plugins.expand('Please review this.')).toBe('Please review this.');
    expect(plugins.expand('> /hearth-code-simplifier:code-simplifier')).toBe(
      '> /hearth-code-simplifier:code-simplifier',
    );
    expect(plugins.expand('```\n/hearth-code-simplifier:code-simplifier\n```')).toBe(
      '```\n/hearth-code-simplifier:code-simplifier\n```',
    );
    expect(plugins.expand('/simplify')).toBe('/simplify');
    expect(plugins.expand('/hearth-code-simplifier:code-simplifier src')).toContain(
      plugins.read(id).markdown,
    );
    expect(
      plugins.expand('hello', 'other skill body /hearth-code-simplifier:code-simplifier'),
    ).toBe('other skill body /hearth-code-simplifier:code-simplifier');
    plugins.setEnabled(id, false);
    expect(plugins.expand('/simplify')).toBe('/simplify');
    expect(plugins.expand('/custom-skill')).toBe('/custom-skill');
    expect(() => plugins.expand('/hearth-code-simplifier:code-simplifier src')).toThrow(
      'Enable its plugin',
    );
  });

  test('keeps relay clients isolated and uses the latest policy for queued dispatch', async () => {
    const { plugins } = fixture();
    const a = { owner: 'desktop-a', revision: 1, disabled: [] };
    const b = { owner: 'desktop-b', revision: 1, disabled: [id] };
    plugins.run(a, () => plugins.bindInvocation('thread-a'));
    plugins.run(b, () => plugins.bindInvocation('thread-b'));
    expect(plugins.runForInvocation('thread-a', () => plugins.resources())).toHaveLength(1);
    expect(plugins.runForInvocation('thread-b', () => plugins.resources())).toHaveLength(0);
    plugins.sync({ ...a, revision: 2, disabled: [id] });
    plugins.sync(a);
    expect(() =>
      plugins.runForInvocation('thread-a', () =>
        plugins.expand('/hearth-code-simplifier:code-simplifier'),
      ),
    ).toThrow();
    expect(plugins.read(id).enabled).toBe(true);
    await plugins.run(b, async () => {
      await Promise.resolve();
      expect(plugins.resources()).toEqual([]);
    });
  });

  test('a restarted relay fails closed until a desktop supplies policy', () => {
    const plugins = new PluginRegistry(
      () => [],
      () => {},
      undefined,
      bundledPluginFiles,
      true,
    );
    expect(() => plugins.expand('/hearth-code-simplifier:code-simplifier')).toThrow();
    expect(
      plugins.run({ owner: 'desktop', revision: 0, disabled: [] }, () => plugins.resources()),
    ).toHaveLength(1);
    expect(
      plugins.run({ owner: 'desktop', revision: 0, disabled: [] }, () =>
        plugins.runForInvocation('unbound-restored-command', () => plugins.resources()),
      ),
    ).toEqual([]);
  });

  test('materializes immutable host-local snapshots and detects modified resources', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-plugin-resource-'));
    try {
      const { plugins } = fixture();
      const root = plugins.materialize(directory);
      expect(plugins.materialize(directory)).toBe(root);
      plugins.setEnabled(id, false);
      expect(plugins.materialize(directory)).toBe(root);
      writeFileSync(join(root, 'code-simplifier/skills/code-simplifier/SKILL.md'), 'changed');
      expect(() => plugins.materialize(directory)).toThrow('modified');
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });
});

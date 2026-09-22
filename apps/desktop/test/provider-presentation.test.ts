import { describe, expect, test } from 'bun:test';

import {
  providerDisplayName,
  terminalSessionDisplayTitle,
} from '../src/renderer/features/providers/provider-presentation';

describe('Provider presentation', () => {
  test('uses stable product-facing Provider names', () => {
    expect(providerDisplayName('codex')).toBe('Codex');
    expect(providerDisplayName('claude')).toBe('Claude Code');
    expect(providerDisplayName('pi')).toBe('Pi');
    expect(providerDisplayName('opencode')).toBe('OpenCode');
  });

  test('uses a chat title while retaining Provider identity as the fallback', () => {
    expect(
      terminalSessionDisplayTitle({ kind: 'pi', chatTitle: 'Build a release' }, 'π - hearth'),
    ).toBe('Build a release');
    expect(terminalSessionDisplayTitle({ kind: 'codex' }, 'codex - hearth')).toBe('Codex');
  });

  test('restores a terminal-owned title after the Agent exits', () => {
    expect(terminalSessionDisplayTitle(undefined, 'zsh in hearth')).toBe('zsh in hearth');
  });

  test('keeps a manual Terminal title above the Agent chat title', () => {
    expect(
      terminalSessionDisplayTitle(
        { kind: 'codex', chatTitle: 'Generated title' },
        'codex',
        'My task',
      ),
    ).toBe('My task');
  });
});

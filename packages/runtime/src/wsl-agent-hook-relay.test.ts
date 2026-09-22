import { describe, expect, test } from 'bun:test';
import { buildWslAgentHookRelaySource } from './wsl-agent-hook-relay.ts';

describe('WSL Agent hook relay', () => {
  test('builds a guest-local relay and marker-scoped installers', () => {
    const source = buildWslAgentHookRelaySource(
      '// hearth-agent-session\nopen-code',
      '// hearth-agent-session\npi',
    );
    expect(source).toContain("server.listen(0, '127.0.0.1'");
    expect(source).toContain("crypto.createHash('sha256')");
    expect(source).toContain("[features]', 'hooks = true");
    expect(source).toContain("'[hooks.state.\"'");
    expect(source).toContain("type: 'hook'");
    expect(source).toContain("path.join(codexHome, 'hooks.json')");
    expect(source).toContain("path.join(claudeHome, 'settings.json')");
    expect(source).toContain('hearth-agent-session');
    expect(source).toContain('open-code');
  });
});

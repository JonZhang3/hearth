import { describe, expect, test } from 'bun:test';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { RuntimeStorage, TerminalAgentRecoveryRecord } from './storage.ts';
import {
  AgentSessionBridge,
  buildAgentResumeArgv,
  installManagedAgentHooks,
  readAgentConfigEnvironment,
  removeManagedAgentHooks,
  type AgentRuntimeProbe,
} from './agent-session-bridge.ts';

const base: TerminalAgentRecoveryRecord = {
  workspaceId: 'workspace-1',
  tabId: 'tab-1',
  paneId: 'pane-1',
  agentKind: 'codex',
  providerSessionId: 'session-1',
  cwd: '/workspace',
  config: {},
  status: 'quit',
  capturedAt: '2026-08-22T00:00:00.000Z',
  updatedAt: '2026-08-22T00:00:00.000Z',
};

describe('agent session recovery', () => {
  test('builds only fixed provider-native resume argv', () => {
    expect(buildAgentResumeArgv(base)).toEqual(['resume', 'session-1']);
    expect(buildAgentResumeArgv({ ...base, agentKind: 'claude' })).toEqual(['--resume', 'session-1']);
    expect(buildAgentResumeArgv({ ...base, agentKind: 'opencode' })).toEqual(['--session', 'session-1']);
  });

  test('resumes Pi only from an existing authoritative session file', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-pi-session-'));
    const sessionFile = join(directory, 'session.jsonl');
    try {
      expect(buildAgentResumeArgv({ ...base, agentKind: 'pi', sessionFile })).toBeUndefined();
      writeFileSync(sessionFile, '{}\n');
      expect(buildAgentResumeArgv({ ...base, agentKind: 'pi', sessionFile })).toEqual(['--session', sessionFile]);
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('persists only absolute allowlisted configuration locations', () => {
    expect(readAgentConfigEnvironment({
      CODEX_HOME: '/tmp/codex',
      CLAUDE_CONFIG_DIR: 'relative',
      API_KEY: 'secret',
    })).toEqual({ CODEX_HOME: '/tmp/codex' });
  });

  test('binds hook reports to a random token and rejects malicious session identities', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-bridge-'));
    const saved: TerminalAgentRecoveryRecord[] = [];
    const deleted: string[][] = [];
    const storage = {
      saveTerminalAgentRecovery(record: TerminalAgentRecoveryRecord) { saved.push(record); },
      deleteTerminalAgentRecovery(...identity: string[]) { deleted.push(identity); },
    } as unknown as RuntimeStorage;
    const bridge = new AgentSessionBridge(storage, directory);
    const updates: Array<{ kind: string; activity: string; ended: boolean; chatTitle?: string; chatTitleSource?: string }> = [];
    try {
      await bridge.start();
      bridge.onUpdate(({ kind, activity, ended, chatTitle, chatTitleSource }) => updates.push({
        kind,
        activity,
        ended,
        ...(chatTitle ? { chatTitle, chatTitleSource } : {}),
      }));
      const registration = bridge.register({
        workspaceId: 'workspace-1',
        tabId: 'tab-1',
        paneId: 'pane-1',
        cwd: '/workspace',
        config: {},
      });
      const endpoint = registration.env.HEARTH_AGENT_SESSION_ENDPOINT!;
      const token = registration.env.HEARTH_AGENT_SESSION_TOKEN!;
      const post = (sessionId: string, requestToken = token, eventName = 'Stop') => fetch(`${endpoint}/hook/codex`, {
        method: 'POST',
        headers: { 'content-type': 'application/json', 'x-hearth-agent-session-token': requestToken },
        body: JSON.stringify({ hook_event_name: eventName, session_id: sessionId }),
      });

      expect((await post('session-1', 'invalid-token')).status).toBe(404);
      expect((await post('-resume-flag')).status).toBe(202);
      expect(saved).toHaveLength(0);
      expect((await post('session-1')).status).toBe(204);
      expect(saved[0]).toMatchObject({
        workspaceId: 'workspace-1',
        tabId: 'tab-1',
        paneId: 'pane-1',
        providerSessionId: 'session-1',
      });
      expect(deleted).toHaveLength(0);
      expect((await post('session-1', token, 'SessionEnd')).status).toBe(204);
      expect(deleted).toHaveLength(1);
      expect(updates).toContainEqual({ kind: 'codex', activity: 'done', ended: true });
      expect((await fetch(`${endpoint}/hook/codex`, {
        method: 'POST',
        headers: { 'content-type': 'application/json', 'x-hearth-agent-session-token': token },
        body: JSON.stringify({ hook_event_name: 'UserPromptSubmit', session_id: 'session-1', prompt: 'Fix the login flow' }),
      })).status).toBe(204);
      expect(updates).toContainEqual({
        kind: 'codex',
        activity: 'working',
        ended: false,
        chatTitle: 'Fix the login flow',
        chatTitleSource: 'prompt',
      });
      expect((await post('session-1')).status).toBe(204);
      bridge.preserveRecoveryOnEnd(token);
      expect((await post('session-1', token, 'SessionEnd')).status).toBe(204);
      expect(deleted).toHaveLength(1);
      const plannedPiFile = join(directory, 'planned-pi-session.jsonl');
      const postPi = () => fetch(`${endpoint}/hook/pi`, {
        method: 'POST',
        headers: { 'content-type': 'application/json', 'x-hearth-agent-session-token': token },
        body: JSON.stringify({ eventName: 'session_start', session_id: 'pi-session-1', session_file: plannedPiFile }),
      });
      expect((await postPi()).status).toBe(204);
      expect(saved).toHaveLength(3);
      expect(updates).toContainEqual({ kind: 'pi', activity: 'idle', ended: false });
      writeFileSync(plannedPiFile, '{}\n');
      expect((await postPi()).status).toBe(204);
      expect(saved.at(-1)).toMatchObject({ agentKind: 'pi', sessionFile: plannedPiFile });
      const oversizedStatus = await fetch(`${endpoint}/hook/codex`, {
        method: 'POST',
        headers: { 'content-type': 'application/json', 'x-hearth-agent-session-token': token },
        body: JSON.stringify({ session_id: `session-${'x'.repeat(256 * 1024)}` }),
      }).then((response) => response.status).catch(() => 0);
      expect(oversizedStatus).not.toBe(204);
      expect(saved).toHaveLength(4);
    } finally {
      await bridge.close();
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('installs hooks idempotently, preserves user entries, and removes only managed entries', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-hooks-'));
    const scripts = join(directory, 'scripts');
    const codexHome = join(directory, 'codex');
    const claudeHome = join(directory, 'claude');
    const openCodeHome = join(directory, 'opencode');
    const piHome = join(directory, 'pi');
    mkdirSync(codexHome, { recursive: true });
    mkdirSync(claudeHome, { recursive: true });
    writeFileSync(join(codexHome, 'hooks.json'), JSON.stringify({ hooks: { Stop: [{ hooks: [{ command: 'user-hook' }] }] } }));
    writeFileSync(join(codexHome, 'config.toml'), 'hooks = false\nmodel = "test"\n\n[other]\nhooks = true\n');
    writeFileSync(join(claudeHome, 'settings.json'), JSON.stringify({ hooks: { Stop: [{ hooks: [{ command: 'user-hook' }] }] } }));
    const probe: AgentRuntimeProbe = {
      environment: {
        CODEX_HOME: codexHome,
        CLAUDE_CONFIG_DIR: claudeHome,
        OPENCODE_CONFIG_DIR: openCodeHome,
        PI_CODING_AGENT_DIR: piHome,
      },
      executables: { codex: '/bin/sh', claude: '/bin/sh', opencode: '/bin/sh', pi: '/bin/sh' },
    };
    try {
      installManagedAgentHooks(scripts, probe);
      const firstCodexHooks = readFileSync(join(codexHome, 'hooks.json'), 'utf8');
      const firstClaudeSettings = readFileSync(join(claudeHome, 'settings.json'), 'utf8');
      const firstCodexTrust = readFileSync(join(codexHome, 'config.toml'), 'utf8');
      const firstCodexModifiedAt = statSync(join(codexHome, 'hooks.json')).mtimeMs;
      const firstClaudeModifiedAt = statSync(join(claudeHome, 'settings.json')).mtimeMs;
      const firstCodexTrustModifiedAt = statSync(join(codexHome, 'config.toml')).mtimeMs;
      installManagedAgentHooks(scripts, probe);
      const codexHooks = readFileSync(join(codexHome, 'hooks.json'), 'utf8');
      const claudeSettings = readFileSync(join(claudeHome, 'settings.json'), 'utf8');
      expect(codexHooks).toBe(firstCodexHooks);
      expect(claudeSettings).toBe(firstClaudeSettings);
      expect(readFileSync(join(codexHome, 'config.toml'), 'utf8')).toBe(firstCodexTrust);
      expect(statSync(join(codexHome, 'hooks.json')).mtimeMs).toBe(firstCodexModifiedAt);
      expect(statSync(join(claudeHome, 'settings.json')).mtimeMs).toBe(firstClaudeModifiedAt);
      expect(statSync(join(codexHome, 'config.toml')).mtimeMs).toBe(firstCodexTrustModifiedAt);
      expect(codexHooks.match(/hearth-agent-session/g)?.length).toBe(3);
      expect(claudeSettings.match(/hearth-agent-session/g)?.length).toBe(6);
      expect(codexHooks.match(/"timeout": 10/g)?.length).toBe(3);
      expect(claudeSettings.match(/"timeout": 10/g)?.length).toBe(6);
      expect(codexHooks).toContain('user-hook');
      expect(claudeSettings).toContain('user-hook');
      const piExtension = readFileSync(join(piHome, 'extensions', 'hearth-agent-session.ts'), 'utf8');
      expect(piExtension).toContain('existsSync(session_file)');
      expect(piExtension).toContain('event.prompt.slice(0, 4096)');
      expect(readFileSync(join(openCodeHome, 'plugins', 'hearth-agent-session.js'), 'utf8')).toContain('UserPromptSubmit');
      expect(firstCodexTrust).toContain('[features]\nhooks = true');
      expect(firstCodexTrust).toContain('[other]\nhooks = true');
      expect(firstCodexTrust.split(/\n\s*\[/, 1)[0]).not.toMatch(/^hooks\s*=/m);

      removeManagedAgentHooks(scripts, probe);
      expect(readFileSync(join(codexHome, 'hooks.json'), 'utf8')).toContain('user-hook');
      expect(readFileSync(join(codexHome, 'hooks.json'), 'utf8')).not.toContain('hearth-agent-session');
      expect(readFileSync(join(claudeHome, 'settings.json'), 'utf8')).toContain('user-hook');
      expect(existsSync(join(openCodeHome, 'plugins', 'hearth-agent-session.js'))).toBeFalse();
      expect(existsSync(join(piHome, 'extensions', 'hearth-agent-session.ts'))).toBeFalse();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('rebases managed Codex trust without retaining stale index blocks', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-trust-'));
    const codexHome = join(directory, 'codex');
    mkdirSync(codexHome, { recursive: true });
    const hooksPath = join(codexHome, 'hooks.json');
    const configPath = join(codexHome, 'config.toml');
    writeFileSync(hooksPath, JSON.stringify({ hooks: { Stop: [{ hooks: [{ command: 'user-one' }] }] } }));
    writeFileSync(configPath, 'model = "test"\n\n[features]\nhooks = false\n');
    const probe: AgentRuntimeProbe = {
      environment: { CODEX_HOME: codexHome },
      executables: { codex: '/bin/sh' },
    };
    try {
      installManagedAgentHooks(join(directory, 'scripts'), probe);
      const installed = JSON.parse(readFileSync(hooksPath, 'utf8')) as {
        hooks: { Stop: Array<{ hooks?: Array<{ command: string }> }> };
      };
      installed.hooks.Stop.at(-1)?.hooks?.unshift({ command: 'user-adjacent' });
      installed.hooks.Stop.unshift({ hooks: [{ command: 'user-two' }] });
      writeFileSync(hooksPath, `${JSON.stringify(installed, null, 2)}\n`);
      installManagedAgentHooks(join(directory, 'scripts'), probe);

      const hooks = readFileSync(hooksPath, 'utf8');
      const trust = readFileSync(configPath, 'utf8');
      expect(hooks.match(/hearth-agent-session/g)?.length).toBe(3);
      expect(hooks).toContain('user-one');
      expect(hooks).toContain('user-two');
      expect(hooks).toContain('user-adjacent');
      expect(trust).not.toContain(`${hooksPath}:stop:1:0`);
      expect(trust.match(new RegExp(`${escapeRegExp(hooksPath)}:stop:3:0`, 'g'))?.length).toBe(1);
      expect(trust.match(/enabled = true/g)).toBeNull();
      expect(trust.match(/^hooks = true$/gm)).toHaveLength(1);
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('does not overwrite malformed user configuration', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-malformed-'));
    const codexHome = join(directory, 'codex');
    mkdirSync(codexHome, { recursive: true });
    const hooksPath = join(codexHome, 'hooks.json');
    writeFileSync(hooksPath, '{ malformed');
    try {
      installManagedAgentHooks(join(directory, 'scripts'), {
        environment: { CODEX_HOME: codexHome },
        executables: { codex: '/bin/sh' },
      });
      expect(readFileSync(hooksPath, 'utf8')).toBe('{ malformed');
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });
});

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

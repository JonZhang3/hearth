import { describe, expect, test } from 'bun:test';
import type { PermissionRequest, QuestionRequest } from '@opencode-ai/sdk/v2';
import {
  ProviderAccountIdSchema,
  ProviderInstanceIdSchema,
  ProviderApplicationSettingsSchema,
} from '@hearth/contracts';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  statSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { ProviderRegistry } from './provider-registry.ts';
import type { RuntimeStorage, TerminalAgentRecoveryRecord } from './storage.ts';
import {
  AgentSessionBridge,
  buildWindowsManagedHookCommand,
  buildWindowsAgentHookScript,
  buildOpenCodePluginSource,
  buildAgentResumeArgv,
  buildPiExtensionSource,
  buildPosixClaudeStatusLineScript,
  installManagedAgentHooks,
  readAgentConfigEnvironment,
  readAgentShellConfigEnvironment,
  removeManagedAgentHooks,
  type AgentRuntimeProbe,
  type AgentHookUpdate,
} from './agent-session-bridge.ts';

test('Provider hook recovery retains instance ownership and excludes unrelated config roots', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-provider-recovery-env-'));
  const restore = isolateAgentConfigEnv(directory);
  let record: TerminalAgentRecoveryRecord | undefined;
  const bridge = new AgentSessionBridge(
    {
      saveTerminalAgentRecovery: (value: TerminalAgentRecoveryRecord) => {
        record = value;
      },
      getTerminalAgentRecovery: () => record,
      deleteTerminalAgentRecovery() {},
    } as unknown as RuntimeStorage,
    directory,
  );
  try {
    await bridge.start();
    const registration = bridge.register({
      workspaceId: 'workspace',
      tabId: 'tab',
      paneId: 'pane',
      cwd: directory,
      config: { CLAUDE_CONFIG_DIR: join(directory, 'instance-claude') },
      providerInstanceId: ProviderInstanceIdSchema.parse('claude-instance'),
      providerAccountId: null,
      providerKind: 'claude',
    });
    const post = () =>
      fetch(`${registration.env.HEARTH_AGENT_SESSION_ENDPOINT}/hook/claude`, {
        method: 'POST',
        headers: { 'x-hearth-agent-session-token': registration.token },
        body: JSON.stringify({ hook_event_name: 'SessionStart', session_id: 'session-owned' }),
      });
    expect((await post()).status).toBe(204);
    expect(record?.config).toEqual({ CLAUDE_CONFIG_DIR: join(directory, 'instance-claude') });
    expect(record?.metadata).toEqual({
      providerInstanceId: ProviderInstanceIdSchema.parse('claude-instance'),
      providerAccountId: null,
    });
    if (record) record.metadata!.title = 'Keep title';
    expect((await post()).status).toBe(204);
    expect(record?.metadata?.title).toBe('Keep title');
    expect(bridge.getProviderLaunchEnvironment().CODEX_HOME).toBeUndefined();
  } finally {
    await bridge.close();
    restore();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('a shell-launched Agent uses its own config root after a Provider CLI exits', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-switched-agent-config-'));
  const restore = isolateAgentConfigEnv(directory);
  let record: TerminalAgentRecoveryRecord | undefined;
  const bridge = new AgentSessionBridge(
    {
      saveTerminalAgentRecovery: (value: TerminalAgentRecoveryRecord) => {
        record = value;
      },
      getTerminalAgentRecovery: () => record,
      deleteTerminalAgentRecovery() {},
    } as unknown as RuntimeStorage,
    directory,
  );
  try {
    await bridge.start();
    const ownCodex = join(directory, 'own-codex');
    const registration = bridge.register({
      workspaceId: 'workspace',
      tabId: 'tab',
      paneId: 'pane',
      cwd: directory,
      config: { CODEX_HOME: ownCodex },
      shellConfig: readAgentShellConfigEnvironment({
        CODEX_HOME: ownCodex,
        CLAUDE_CONFIG_DIR: join(directory, 'config-claude'),
      }),
      providerInstanceId: ProviderInstanceIdSchema.parse('codex-instance'),
      providerAccountId: null,
      providerKind: 'codex',
    });
    const post = async (kind: 'codex' | 'claude') => {
      const response = await fetch(
        `${registration.env.HEARTH_AGENT_SESSION_ENDPOINT}/hook/${kind}`,
        {
          method: 'POST',
          headers: { 'x-hearth-agent-session-token': registration.token },
          body: JSON.stringify(
            kind === 'claude'
              ? { hook_event_name: 'SessionStart', session_id: 'claude-switched' }
              : { hook_event_name: 'SessionStart', session_id: 'codex-original' },
          ),
        },
      );
      expect(response.status).toBe(204);
    };
    await post('codex');
    expect(record?.config).toEqual({ CODEX_HOME: ownCodex });
    await post('claude');
    expect(record?.agentKind).toBe('claude');
    expect(record?.config).toEqual({ CLAUDE_CONFIG_DIR: join(directory, 'config-claude') });
    expect(record?.metadata?.providerInstanceId).toBeUndefined();
    await post('codex');
    expect(record?.config).toEqual({ CODEX_HOME: ownCodex });
    expect(record?.metadata?.providerInstanceId).toBe(
      ProviderInstanceIdSchema.parse('codex-instance'),
    );
  } finally {
    await bridge.close();
    restore();
    rmSync(directory, { recursive: true, force: true });
  }
});

test.each([false, true])(
  'shell-launched Agent recovery uses instance HOME and explicit roots (explicit: %s)',
  async (explicitRoot) => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-shell-default-agent-roots-'));
    const restore = isolateAgentConfigEnv(directory);
    let record: TerminalAgentRecoveryRecord | undefined;
    const bridge = new AgentSessionBridge(
      {
        saveTerminalAgentRecovery: (value: TerminalAgentRecoveryRecord) => {
          record = value;
        },
        getTerminalAgentRecovery: () => record,
        deleteTerminalAgentRecovery() {},
      } as unknown as RuntimeStorage,
      directory,
    );
    try {
      await bridge.start();
      const home = join(directory, 'instance-home');
      const xdg = join(directory, 'instance-xdg');
      const codexRoot = explicitRoot ? join(directory, 'explicit-codex') : join(home, '.codex');
      const environment = {
        HOME: home,
        XDG_CONFIG_HOME: xdg,
        ...(explicitRoot ? { CODEX_HOME: codexRoot } : {}),
      };
      const shellConfig = readAgentShellConfigEnvironment(environment);
      expect(shellConfig).toEqual({
        CODEX_HOME: codexRoot,
        CLAUDE_CONFIG_DIR: join(home, '.claude'),
        OPENCODE_CONFIG_DIR: join(xdg, 'opencode'),
        PI_CODING_AGENT_DIR: join(home, '.pi', 'agent'),
      });
      const registration = bridge.register({
        workspaceId: 'workspace',
        tabId: 'tab',
        paneId: 'pane',
        cwd: directory,
        config: readAgentConfigEnvironment(environment, 'claude'),
        shellConfig,
        providerKind: 'claude',
        ...(explicitRoot
          ? {
              providerInstanceId: ProviderInstanceIdSchema.parse('claude-custom-home'),
              providerAccountId: null,
            }
          : {}),
      });
      const response = await fetch(`${registration.env.HEARTH_AGENT_SESSION_ENDPOINT}/hook/codex`, {
        method: 'POST',
        headers: { 'x-hearth-agent-session-token': registration.token },
        body: JSON.stringify({ hook_event_name: 'SessionStart', session_id: 'codex-under-home' }),
      });
      expect(response.status).toBe(204);
      expect(record?.config).toEqual({ CODEX_HOME: codexRoot });
      expect(record?.metadata?.providerInstanceId).toBeUndefined();
      const defaultRegistration = bridge.register({
        workspaceId: 'workspace',
        tabId: 'tab',
        paneId: 'default-pane',
        cwd: directory,
        config: {},
        shellConfig: readAgentShellConfigEnvironment({}),
        providerKind: 'claude',
      });
      const defaultResponse = await fetch(
        `${defaultRegistration.env.HEARTH_AGENT_SESSION_ENDPOINT}/hook/codex`,
        {
          method: 'POST',
          headers: { 'x-hearth-agent-session-token': defaultRegistration.token },
          body: JSON.stringify({ hook_event_name: 'SessionStart', session_id: 'codex-default' }),
        },
      );
      expect(defaultResponse.status).toBe(204);
      expect(record?.config).toEqual({});
    } finally {
      await bridge.close();
      restore();
      rmSync(directory, { recursive: true, force: true });
    }
  },
);

test.each([false, true])(
  'shared hook directories retain other Provider owners (account deletion: %s)',
  async (accountDeletion) => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-shared-provider-hooks-'));
    const restore = isolateAgentConfigEnv(directory);
    const bridge = new AgentSessionBridge(
      {} as unknown as RuntimeStorage,
      join(directory, 'scripts'),
    );
    const root = join(directory, 'shared-claude');
    const settingsPath = join(root, 'settings.json');
    const first = {
      instanceId: ProviderInstanceIdSchema.parse('claude-first'),
      accountId: null,
    };
    const second = {
      instanceId: ProviderInstanceIdSchema.parse('claude-second'),
      accountId: ProviderAccountIdSchema.parse('11111111-1111-4111-8111-111111111111'),
    };
    try {
      await bridge.start();
      bridge.prepareProviderHooks('claude', { CLAUDE_CONFIG_DIR: root }, '/custom/claude', first);
      bridge.prepareProviderHooks('claude', { CLAUDE_CONFIG_DIR: root }, '/custom/claude', second);
      expect(readFileSync(settingsPath, 'utf8')).toContain('hearth-agent-session');
      bridge.forgetProviderHooks(second.instanceId, accountDeletion ? second.accountId : undefined);
      await bridge.setManagedHooksEnabled(false);
      expect(readFileSync(settingsPath, 'utf8')).not.toContain('hearth-agent-session');
      await bridge.setManagedHooksEnabled(true);
      expect(readFileSync(settingsPath, 'utf8')).toContain('hearth-agent-session');
      bridge.forgetProviderHooks(first.instanceId);
      rmSync(root, { recursive: true });
      await bridge.setManagedHooksEnabled(false);
      await bridge.setManagedHooksEnabled(true);
      expect(existsSync(root)).toBeFalse();
    } finally {
      await bridge.close();
      restore();
      rmSync(directory, { recursive: true, force: true });
    }
  },
);

test('Provider hooks follow final instance directories and the hooks preference', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-instance-hook-targets-'));
  const restore = isolateAgentConfigEnv(directory);
  const bridge = new AgentSessionBridge(
    {} as unknown as RuntimeStorage,
    join(directory, 'scripts'),
  );
  const codex = join(directory, 'managed-codex');
  const claudeHome = join(directory, 'managed-claude-home');
  const claudeSettings = join(claudeHome, '.claude', 'settings.json');
  try {
    await bridge.start();
    const owner = {
      instanceId: ProviderInstanceIdSchema.parse('codex-hook-owner'),
      accountId: ProviderAccountIdSchema.parse('11111111-1111-4111-8111-111111111111'),
    };
    bridge.prepareProviderHooks('codex', { CODEX_HOME: codex }, '/custom/codex', owner);
    bridge.prepareProviderHooks('claude', { HOME: claudeHome }, '/custom/claude');
    expect(readFileSync(join(codex, 'hooks.json'), 'utf8')).toContain('hearth-agent-session');
    expect(JSON.parse(readFileSync(claudeSettings, 'utf8')).statusLine.command).toContain(
      'hearth-agent-session',
    );
    const foreignSettings = join(directory, 'foreign-settings');
    mkdirSync(foreignSettings);
    writeFileSync(join(foreignSettings, 'settings.json'), '{"user":true}');
    await bridge.setManagedHooksEnabled(false);
    expect(readFileSync(join(codex, 'hooks.json'), 'utf8')).not.toContain('hearth-agent-session');
    expect(readFileSync(claudeSettings, 'utf8')).not.toContain('hearth-agent-session');
    const disabledHome = join(directory, 'disabled-claude');
    bridge.prepareProviderHooks('claude', { CLAUDE_CONFIG_DIR: disabledHome }, '/custom/claude');
    expect(readFileSync(join(disabledHome, 'settings.json'), 'utf8')).not.toContain(
      'hearth-agent-session',
    );
    await bridge.setManagedHooksEnabled(true);
    expect(readFileSync(claudeSettings, 'utf8')).toContain('hearth-agent-session');
    expect(readFileSync(join(disabledHome, 'settings.json'), 'utf8')).toContain(
      'hearth-agent-session',
    );
    expect(readFileSync(join(foreignSettings, 'settings.json'), 'utf8')).toBe('{"user":true}');
    bridge.forgetProviderHooks(owner.instanceId, owner.accountId);
    rmSync(codex, { recursive: true });
    await bridge.setManagedHooksEnabled(false);
    await bridge.setManagedHooksEnabled(true);
    expect(existsSync(codex)).toBeFalse();
  } finally {
    await bridge.close();
    restore();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('deleting a Provider forgets every account hook target before preference reconciliation', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-deleted-provider-hooks-'));
  const restore = isolateAgentConfigEnv(directory);
  const bridge = new AgentSessionBridge(
    {} as unknown as RuntimeStorage,
    join(directory, 'scripts'),
  );
  const instanceId = ProviderInstanceIdSchema.parse('custom-codex-delete');
  const roots = [join(directory, 'account-one'), join(directory, 'account-two')];
  const settings = ProviderApplicationSettingsSchema.parse({});
  const registry = new ProviderRegistry(
    {
      listProviders: () => [],
      deleteProvider: () => true,
      getProviderApplicationSettings: () => settings,
    } as never,
    { publish() {} } as never,
    undefined,
    undefined,
    undefined,
    {
      removeAll: async () => {
        for (const root of roots) rmSync(root, { recursive: true, force: true });
      },
    } as never,
    (id) => bridge.forgetProviderHooks(id),
  );
  try {
    await bridge.start();
    for (const [index, root] of roots.entries()) {
      bridge.prepareProviderHooks('codex', { CODEX_HOME: root }, '/custom/codex', {
        instanceId,
        accountId: ProviderAccountIdSchema.parse(`11111111-1111-4111-8111-11111111111${index}`),
      });
      expect(existsSync(join(root, 'hooks.json'))).toBeTrue();
    }
    expect((await registry.deleteSettings(instanceId)).removed).toBeTrue();
    await bridge.setManagedHooksEnabled(false);
    await bridge.setManagedHooksEnabled(true);
    expect(roots.some((root) => existsSync(root))).toBeFalse();
  } finally {
    await registry.dispose();
    await bridge.close();
    restore();
    rmSync(directory, { recursive: true, force: true });
  }
});

/**
 * `AgentSessionBridge.start()` probes the real login shell and, when it finds a
 * live Provider CLI, installs hooks into that Provider's real config file
 * (e.g. `~/.claude/settings.json`) unless CLAUDE_CONFIG_DIR/CODEX_HOME/etc.
 * point elsewhere. Tests that call `start()` must redirect these into the
 * test's temp directory, or they leave the developer's real Provider config
 * pointing at a script path that gets deleted when the test cleans up.
 */
function isolateAgentConfigEnv(directory: string): () => void {
  const keys = [
    'CODEX_HOME',
    'CLAUDE_CONFIG_DIR',
    'OPENCODE_CONFIG_DIR',
    'PI_CODING_AGENT_DIR',
  ] as const;
  const previous = Object.fromEntries(keys.map((key) => [key, process.env[key]]));
  process.env.CODEX_HOME = join(directory, 'config-codex');
  process.env.CLAUDE_CONFIG_DIR = join(directory, 'config-claude');
  process.env.OPENCODE_CONFIG_DIR = join(directory, 'config-opencode');
  process.env.PI_CODING_AGENT_DIR = join(directory, 'config-pi');
  return () => {
    for (const key of keys) {
      if (previous[key] === undefined) delete process.env[key];
      else process.env[key] = previous[key];
    }
  };
}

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
  test('refreshes application-owned hook scripts that predate the content marker', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-hook-refresh-'));
    const scripts = join(directory, 'scripts');
    const script = join(scripts, 'hearth-agent-session-codex.sh');
    mkdirSync(scripts, { recursive: true });
    writeFileSync(script, '#!/bin/sh\nexit 0\n');
    const probe: AgentRuntimeProbe = {
      environment: { CODEX_HOME: join(directory, 'codex') },
      executables: { codex: '/bin/sh' },
    };
    try {
      installManagedAgentHooks(scripts, probe);
      const installed = readFileSync(script, 'utf8');
      expect(installed).toContain('# hearth-agent-session');
      expect(installed).toContain('HEARTH_AGENT_SESSION_SPOOL_FILE');
      expect(installed).toContain('HEARTH_AGENT_SESSION_ENDPOINT_FILE');
      installManagedAgentHooks(scripts, probe);
      expect(readFileSync(script, 'utf8')).toBe(installed);
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('builds only fixed provider-native resume argv', () => {
    expect(buildAgentResumeArgv(base)).toEqual(['resume', 'session-1']);
    expect(buildAgentResumeArgv({ ...base, agentKind: 'claude' })).toEqual([
      '--resume',
      'session-1',
    ]);
    expect(buildAgentResumeArgv({ ...base, agentKind: 'opencode' })).toEqual([
      '--session',
      'session-1',
    ]);
  });

  test('resumes Pi only from an existing authoritative session file', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-pi-session-'));
    const sessionFile = join(directory, 'session.jsonl');
    try {
      expect(buildAgentResumeArgv({ ...base, agentKind: 'pi', sessionFile })).toBeUndefined();
      writeFileSync(sessionFile, '{}\n');
      expect(buildAgentResumeArgv({ ...base, agentKind: 'pi', sessionFile })).toEqual([
        '--session',
        sessionFile,
      ]);
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('persists only absolute allowlisted configuration locations', () => {
    expect(
      readAgentConfigEnvironment({
        CODEX_HOME: '/tmp/codex',
        CLAUDE_CONFIG_DIR: 'relative',
        API_KEY: 'secret',
      }),
    ).toEqual({ CODEX_HOME: '/tmp/codex' });
  });

  test('gates live and replayed reports while managed hooks are disabled', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-hooks-disabled-'));
    const restoreAgentConfigEnv = isolateAgentConfigEnv(directory);
    const bridge = new AgentSessionBridge(
      {
        saveTerminalAgentRecovery: () => undefined,
        deleteTerminalAgentRecovery: () => undefined,
      } as unknown as RuntimeStorage,
      directory,
    );
    const updates: string[] = [];
    try {
      await bridge.start(false);
      bridge.onUpdate((update) => updates.push(update.activity));
      const registration = bridge.register({
        workspaceId: 'workspace-1',
        tabId: 'tab-1',
        paneId: 'pane-1',
        cwd: '/workspace',
        config: {},
      });
      expect(registration.env.HEARTH_AGENT_SESSION_TOKEN).toBe(registration.token);
      expect(registration.env.HEARTH_AGENT_SESSION_ENDPOINT).toBeTruthy();
      expect(existsSync(registration.env.HEARTH_AGENT_SESSION_SPOOL_FILE!)).toBeTrue();
      const wslRegistration = await bridge.registerWsl('Ubuntu', {
        workspaceId: 'workspace-1',
        tabId: 'tab-wsl',
        paneId: 'pane-wsl',
        cwd: '/workspace',
        config: {},
      });
      expect(wslRegistration.env).toMatchObject({
        HEARTH_AGENT_SESSION_ENDPOINT: '',
        HEARTH_AGENT_SESSION_TOKEN: wslRegistration.token,
        HEARTH_AGENT_SESSION_SPOOL_FILE: '',
      });
      expect(wslRegistration.env.HEARTH_AGENT_SESSION_ENDPOINT_FILE).toMatch(
        /^\.cache\/hearth\/agent-hooks\/.+\/endpoint\.env$/,
      );
      const endpoint = readFileSync(join(directory, 'endpoint.env'), 'utf8').trim().split('=')[1]!;
      const post = () =>
        fetch(`${endpoint}/hook/codex`, {
          method: 'POST',
          headers: {
            'content-type': 'application/json',
            'x-hearth-agent-session-token': registration.token,
          },
          body: JSON.stringify({ hook_event_name: 'Stop', session_id: 'session-1' }),
        });
      const response = await post();
      expect(response.status).toBe(204);
      expect(updates).toEqual([]);

      await bridge.setManagedHooksEnabled(true);
      expect((await post()).status).toBe(204);
      expect(updates).toEqual(['done']);
    } finally {
      await bridge.close();
      restoreAgentConfigEnv();
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('builds a bounded Windows hook launcher without interpolating payloads into commands', () => {
    const source = buildWindowsAgentHookScript('claude');
    expect(source).toContain('# hearth-agent-session');
    expect(source).toContain("[Console]::Out.WriteLine('{}')");
    expect(source).toContain('[Console]::In.ReadToEnd()');
    expect(source).toContain('-TimeoutSec 1');
    expect(source).toContain('HEARTH_AGENT_SESSION_SPOOL_FILE');
    expect(source).toContain('$spoolSize -lt 5242880');
  });

  test('runs generated Windows hooks with a process-scoped execution-policy override', () => {
    const command = buildWindowsManagedHookCommand(
      'C:\\Users\\Test User\\hooks\\hearth-agent-session-codex.ps1',
      'C:\\Windows',
    );
    expect(command).toContain(
      'powershell.exe" -NoProfile -NonInteractive -ExecutionPolicy Bypass -File',
    );
    expect(command).toContain('"C:\\Users\\Test User\\hooks\\hearth-agent-session-codex.ps1"');
  });

  test('binds hook reports to a random token and rejects malicious session identities', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-bridge-'));
    const restoreAgentConfigEnv = isolateAgentConfigEnv(directory);
    const saved: TerminalAgentRecoveryRecord[] = [];
    const deleted: string[][] = [];
    const storage = {
      saveTerminalAgentRecovery(record: TerminalAgentRecoveryRecord) {
        saved.push(record);
      },
      deleteTerminalAgentRecovery(...identity: string[]) {
        deleted.push(identity);
      },
    } as unknown as RuntimeStorage;
    const bridge = new AgentSessionBridge(storage, directory);
    const updates: Array<{
      kind: string;
      activity: string;
      ended: boolean;
      chatTitle?: string;
      chatTitleSource?: string;
      lastAssistantMessage?: string;
      interactionMessage?: string;
      toolName?: string;
      toolInput?: string;
    }> = [];
    try {
      await bridge.start();
      bridge.onUpdate(
        ({
          kind,
          activity,
          ended,
          chatTitle,
          chatTitleSource,
          lastAssistantMessage,
          interactionMessage,
          toolName,
          toolInput,
        }) =>
          updates.push({
            kind,
            activity,
            ended,
            ...(chatTitle ? { chatTitle, chatTitleSource } : {}),
            ...(lastAssistantMessage ? { lastAssistantMessage } : {}),
            ...(interactionMessage ? { interactionMessage } : {}),
            ...(toolName ? { toolName } : {}),
            ...(toolInput ? { toolInput } : {}),
          }),
      );
      const registration = bridge.register({
        workspaceId: 'workspace-1',
        tabId: 'tab-1',
        paneId: 'pane-1',
        cwd: '/workspace',
        config: {},
      });
      const endpoint = registration.env.HEARTH_AGENT_SESSION_ENDPOINT!;
      const token = registration.env.HEARTH_AGENT_SESSION_TOKEN!;
      const post = (sessionId: string, requestToken = token, eventName = 'Stop') =>
        fetch(`${endpoint}/hook/codex`, {
          method: 'POST',
          headers: {
            'content-type': 'application/json',
            'x-hearth-agent-session-token': requestToken,
          },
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
      expect(updates).toContainEqual({ kind: 'codex', activity: 'unknown', ended: true });
      expect(
        (
          await fetch(`${endpoint}/hook/codex`, {
            method: 'POST',
            headers: { 'content-type': 'application/json', 'x-hearth-agent-session-token': token },
            body: JSON.stringify({
              hook_event_name: 'UserPromptSubmit',
              session_id: 'session-1',
              prompt: 'Fix the login flow',
            }),
          })
        ).status,
      ).toBe(204);
      expect(updates).toContainEqual({
        kind: 'codex',
        activity: 'working',
        ended: false,
        chatTitle: 'Fix the login flow',
        chatTitleSource: 'prompt',
      });
      expect(
        (
          await fetch(`${endpoint}/hook/codex`, {
            method: 'POST',
            headers: { 'content-type': 'application/json', 'x-hearth-agent-session-token': token },
            body: JSON.stringify({
              hook_event_name: 'PreToolUse',
              session_id: 'session-1',
              tool_name: 'request_user_input',
              tool_input: { questions: [{ question: 'Which environment should I use?' }] },
            }),
          })
        ).status,
      ).toBe(204);
      expect(updates).toContainEqual({
        kind: 'codex',
        activity: 'waiting-input',
        ended: false,
        interactionMessage: 'Which environment should I use?',
        toolName: 'request_user_input',
        toolInput: 'Which environment should I use?',
      });
      expect(
        (
          await fetch(`${endpoint}/hook/codex`, {
            method: 'POST',
            headers: { 'content-type': 'application/json', 'x-hearth-agent-session-token': token },
            body: JSON.stringify({
              hook_event_name: 'Stop',
              session_id: 'session-1',
              last_assistant_message: 'Implemented the notification content.',
            }),
          })
        ).status,
      ).toBe(204);
      expect(updates).toContainEqual({
        kind: 'codex',
        activity: 'done',
        ended: false,
        lastAssistantMessage: 'Implemented the notification content.',
      });
      expect((await post('session-1')).status).toBe(204);
      bridge.preserveRecoveryOnEnd(token);
      expect((await post('session-1', token, 'SessionEnd')).status).toBe(204);
      expect(deleted).toHaveLength(1);
      const plannedPiFile = join(directory, 'planned-pi-session.jsonl');
      const postPi = () =>
        fetch(`${endpoint}/hook/pi`, {
          method: 'POST',
          headers: { 'content-type': 'application/json', 'x-hearth-agent-session-token': token },
          body: JSON.stringify({
            eventName: 'session_start',
            session_id: 'pi-session-1',
            session_file: plannedPiFile,
          }),
        });
      expect((await postPi()).status).toBe(204);
      expect(saved).toHaveLength(5);
      expect(updates).toContainEqual({ kind: 'pi', activity: 'idle', ended: false });
      writeFileSync(plannedPiFile, '{}\n');
      expect((await postPi()).status).toBe(204);
      expect(saved.at(-1)).toMatchObject({ agentKind: 'pi', sessionFile: plannedPiFile });
      const oversizedStatus = await fetch(`${endpoint}/hook/codex`, {
        method: 'POST',
        headers: { 'content-type': 'application/json', 'x-hearth-agent-session-token': token },
        body: JSON.stringify({ session_id: `session-${'x'.repeat(256 * 1024)}` }),
      })
        .then((response) => response.status)
        .catch(() => 0);
      expect(oversizedStatus).not.toBe(204);
      expect(saved).toHaveLength(6);
    } finally {
      await bridge.close();
      restoreAgentConfigEnv();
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
    writeFileSync(
      join(codexHome, 'hooks.json'),
      JSON.stringify({ hooks: { Stop: [{ hooks: [{ command: 'user-hook' }] }] } }),
    );
    writeFileSync(
      join(codexHome, 'config.toml'),
      'hooks = false\nmodel = "test"\n\n[other]\nhooks = true\n',
    );
    writeFileSync(
      join(claudeHome, 'settings.json'),
      JSON.stringify({ hooks: { Stop: [{ hooks: [{ command: 'user-hook' }] }] } }),
    );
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
      expect(codexHooks.match(/hearth-agent-session/g)?.length).toBe(5);
      expect(claudeSettings.match(/hearth-agent-session/g)?.length).toBe(12);
      expect(codexHooks.match(/"timeout": 10/g)?.length).toBe(5);
      expect(claudeSettings.match(/"timeout": 10/g)?.length).toBe(11);
      expect(codexHooks).toContain('user-hook');
      expect(claudeSettings).toContain('user-hook');
      expect(JSON.parse(claudeSettings).statusLine).toMatchObject({
        type: 'command',
        command: expect.stringContaining('hearth-agent-session-claude-statusline'),
      });
      expect(
        readFileSync(
          join(
            scripts,
            `hearth-agent-session-claude-statusline.${process.platform === 'win32' ? 'ps1' : 'sh'}`,
          ),
          'utf8',
        ),
      ).toContain('/statusline/claude');
      const piExtension = readFileSync(
        join(piHome, 'extensions', 'hearth-agent-session.ts'),
        'utf8',
      );
      expect(piExtension).toContain('pendingPayload =');
      expect(piExtension).toContain('lastAssistantMessage ? { lastAssistantMessage }');
      expect(piExtension).toContain('event.prompt.slice(0, 4096)');
      expect(
        readFileSync(join(openCodeHome, 'plugins', 'hearth-agent-session.js'), 'utf8'),
      ).toContain('UserPromptSubmit');
      expect(firstCodexTrust).toContain('[features]\nhooks = true');
      expect(firstCodexTrust).toContain('[other]\nhooks = true');
      expect(firstCodexTrust.split(/\n\s*\[/, 1)[0]).not.toMatch(/^hooks\s*=/m);

      removeManagedAgentHooks(scripts, probe);
      expect(readFileSync(join(codexHome, 'hooks.json'), 'utf8')).toContain('user-hook');
      expect(readFileSync(join(codexHome, 'hooks.json'), 'utf8')).not.toContain(
        'hearth-agent-session',
      );
      expect(readFileSync(join(claudeHome, 'settings.json'), 'utf8')).toContain('user-hook');
      expect(JSON.parse(readFileSync(join(claudeHome, 'settings.json'), 'utf8')).statusLine).toBe(
        undefined,
      );
      expect(existsSync(join(openCodeHome, 'plugins', 'hearth-agent-session.js'))).toBeFalse();
      expect(existsSync(join(piHome, 'extensions', 'hearth-agent-session.ts'))).toBeFalse();
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('does not replace a user-owned Claude statusLine', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-claude-statusline-user-'));
    const scripts = join(directory, 'scripts');
    const claudeHome = join(directory, 'claude');
    mkdirSync(claudeHome, { recursive: true });
    writeFileSync(
      join(claudeHome, 'settings.json'),
      JSON.stringify({ statusLine: { type: 'command', command: '/usr/local/bin/my-statusline' } }),
    );
    const probe: AgentRuntimeProbe = {
      environment: {
        CLAUDE_CONFIG_DIR: claudeHome,
        CODEX_HOME: join(directory, 'codex'),
        OPENCODE_CONFIG_DIR: join(directory, 'opencode'),
        PI_CODING_AGENT_DIR: join(directory, 'pi'),
      },
      executables: { claude: '/bin/sh' },
    };
    try {
      installManagedAgentHooks(scripts, probe);
      expect(
        JSON.parse(readFileSync(join(claudeHome, 'settings.json'), 'utf8')).statusLine,
      ).toEqual({ type: 'command', command: '/usr/local/bin/my-statusline' });
      removeManagedAgentHooks(scripts, probe);
      expect(
        JSON.parse(readFileSync(join(claudeHome, 'settings.json'), 'utf8')).statusLine,
      ).toEqual({ type: 'command', command: '/usr/local/bin/my-statusline' });
    } finally {
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('accepts Claude statusline usage only from an account-bound Claude terminal', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-claude-statusline-post-'));
    const restoreAgentConfigEnv = isolateAgentConfigEnv(directory);
    const bridge = new AgentSessionBridge(
      {
        saveTerminalAgentRecovery() {},
        deleteTerminalAgentRecovery() {},
      } as unknown as RuntimeStorage,
      directory,
    );
    try {
      await bridge.start();
      const updates: unknown[] = [];
      bridge.onClaudeStatusLine((update) => updates.push(update));
      const registration = bridge.register({
        workspaceId: 'workspace-1',
        tabId: 'tab-1',
        paneId: 'pane-1',
        cwd: '/workspace',
        config: {},
        providerInstanceId: ProviderInstanceIdSchema.parse('claude-default'),
        providerAccountId: null,
        providerKind: 'claude',
      });
      const response = await fetch(
        `${registration.env.HEARTH_AGENT_SESSION_ENDPOINT}/statusline/claude`,
        {
          method: 'POST',
          headers: {
            'content-type': 'application/json',
            'x-hearth-agent-session-token': registration.token,
          },
          body: JSON.stringify({ rate_limits: { five_hour: { used_percentage: 37 } } }),
        },
      );
      expect(response.status).toBe(204);
      expect(updates).toEqual([
        {
          providerInstanceId: 'claude-default',
          accountId: null,
          payload: { rate_limits: { five_hour: { used_percentage: 37 } } },
        },
      ]);
    } finally {
      await bridge.close();
      restoreAgentConfigEnv();
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test.skipIf(process.platform === 'win32')(
    'forwards consecutive Claude quota changes without dropping the last statusline update',
    async () => {
      const directory = mkdtempSync(join(tmpdir(), 'hearth-claude-statusline-burst-'));
      const restoreAgentConfigEnv = isolateAgentConfigEnv(directory);
      const bridge = new AgentSessionBridge({} as RuntimeStorage, directory);
      try {
        await bridge.start();
        const updates: unknown[] = [];
        bridge.onClaudeStatusLine((update) => updates.push(update.payload));
        const registration = bridge.register({
          workspaceId: 'workspace-1',
          tabId: 'tab-1',
          paneId: 'pane-1',
          cwd: '/workspace',
          config: {},
          providerInstanceId: ProviderInstanceIdSchema.parse('claude-default'),
          providerAccountId: null,
          providerKind: 'claude',
        });
        const scriptPath = join(directory, 'statusline.sh');
        writeFileSync(scriptPath, buildPosixClaudeStatusLineScript());
        for (const used of [37, 38]) {
          const child = Bun.spawn(['sh', scriptPath], {
            env: { ...process.env, ...registration.env },
            stdin: 'pipe',
            stdout: 'pipe',
            stderr: 'pipe',
          });
          child.stdin.write(
            JSON.stringify({ rate_limits: { five_hour: { used_percentage: used } } }),
          );
          child.stdin.end();
          expect(await child.exited).toBe(0);
          expect(await new Response(child.stdout).text()).toBe('');
        }
        expect(updates).toEqual([
          { rate_limits: { five_hour: { used_percentage: 37 } } },
          { rate_limits: { five_hour: { used_percentage: 38 } } },
        ]);
      } finally {
        await bridge.close();
        restoreAgentConfigEnv();
        rmSync(directory, { recursive: true, force: true });
      }
    },
  );

  test('requests Claude completion quotas for the bound account without requiring statusline data', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-claude-completion-usage-'));
    const restoreAgentConfigEnv = isolateAgentConfigEnv(directory);
    const bridge = new AgentSessionBridge(
      { deleteTerminalAgentRecovery() {} } as unknown as RuntimeStorage,
      directory,
    );
    try {
      await bridge.start();
      const completed: unknown[] = [];
      const dispose = bridge.onClaudeTurnCompleted((account) => completed.push(account));
      const accountId = ProviderAccountIdSchema.parse('aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa');
      const input = {
        workspaceId: 'workspace-1',
        tabId: 'tab-1',
        paneId: 'pane-1',
        cwd: '/workspace',
        config: {},
      };
      const owned = bridge.register({
        ...input,
        providerInstanceId: ProviderInstanceIdSchema.parse('claude-default'),
        providerAccountId: accountId,
        providerKind: 'claude',
      });
      const shell = bridge.register({ ...input, paneId: 'pane-2' });
      const post = async (registration: typeof owned, hook: string) => {
        const response = await fetch(
          `${registration.env.HEARTH_AGENT_SESSION_ENDPOINT}/hook/claude`,
          {
            method: 'POST',
            headers: {
              'content-type': 'application/json',
              'x-hearth-agent-session-token': registration.token,
            },
            body: JSON.stringify({ hook_event_name: hook }),
          },
        );
        expect(response.status).toBe(204);
      };
      await post(owned, 'UserPromptSubmit');
      await post(shell, 'Stop');
      expect(completed).toEqual([]);
      await post(owned, 'Stop');
      expect(completed).toEqual([{ providerInstanceId: 'claude-default', accountId }]);
      dispose();
      await post(owned, 'Stop');
      expect(completed).toHaveLength(1);
    } finally {
      await bridge.close();
      restoreAgentConfigEnv();
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('preserves concrete completion messages from every Provider hook shape', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-completions-'));
    const restoreAgentConfigEnv = isolateAgentConfigEnv(directory);
    const bridge = new AgentSessionBridge(
      {
        saveTerminalAgentRecovery() {},
        deleteTerminalAgentRecovery() {},
      } as unknown as RuntimeStorage,
      directory,
    );
    const completions: Array<{ kind: string; message?: string; respondedAt?: string }> = [];
    try {
      await bridge.start();
      bridge.onUpdate((update) => {
        if (update.activity === 'done')
          completions.push({
            kind: update.kind,
            message: update.lastAssistantMessage,
            respondedAt: update.lastAssistantMessageAt,
          });
      });
      const registration = bridge.register({
        workspaceId: 'workspace-1',
        tabId: 'tab-1',
        paneId: 'pane-1',
        cwd: '/workspace',
        config: {},
      });
      const endpoint = registration.env.HEARTH_AGENT_SESSION_ENDPOINT!;
      const headers = {
        'content-type': 'application/json',
        'x-hearth-agent-session-token': registration.env.HEARTH_AGENT_SESSION_TOKEN!,
      };
      const post = (provider: string, payload: Record<string, unknown>) =>
        fetch(`${endpoint}/hook/${provider}`, {
          method: 'POST',
          headers,
          body: JSON.stringify(payload),
        });

      expect(
        (
          await post('codex', {
            hook_event_name: 'Stop',
            session_id: 'codex-1',
            timestamp: '2026-01-01T00:02:00.000Z',
            last_assistant_message: 'Codex reply.',
          })
        ).status,
      ).toBe(204);
      expect(
        (
          await post('claude', {
            hook_event_name: 'Stop',
            session_id: 'claude-1',
            last_assistant_message: 'Claude reply.',
          })
        ).status,
      ).toBe(204);
      expect(
        (
          await post('pi', {
            eventName: 'agent_settled',
            session_id: 'pi-1',
            lastAssistantMessage: 'Pi reply.',
          })
        ).status,
      ).toBe(204);
      expect(
        (
          await post('opencode', {
            type: 'session.idle',
            properties: { sessionID: 'opencode-1', lastAssistantMessage: 'OpenCode reply.' },
          })
        ).status,
      ).toBe(204);

      expect(completions).toEqual([
        { kind: 'codex', message: 'Codex reply.', respondedAt: '2026-01-01T00:02:00.000Z' },
        { kind: 'claude', message: 'Claude reply.', respondedAt: expect.any(String) },
        { kind: 'pi', message: 'Pi reply.', respondedAt: expect.any(String) },
        { kind: 'opencode', message: 'OpenCode reply.', respondedAt: expect.any(String) },
      ]);
    } finally {
      await bridge.close();
      restoreAgentConfigEnv();
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('publishes transcript enrichment only for the current binding and turn', async () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-enrichment-race-'));
    const restoreAgentConfigEnv = isolateAgentConfigEnv(directory);
    const transcript = join(directory, 'pi-session.jsonl');
    writeFileSync(
      transcript,
      JSON.stringify({
        type: 'message',
        message: { role: 'assistant', content: [{ type: 'text', text: 'Stale reply.' }] },
      }),
    );
    const bridge = new AgentSessionBridge(
      {
        saveTerminalAgentRecovery() {},
        deleteTerminalAgentRecovery() {},
      } as unknown as RuntimeStorage,
      directory,
    );
    const updates: string[] = [];
    try {
      await bridge.start();
      bridge.onUpdate((update) => {
        if (update.lastAssistantMessage) updates.push(update.lastAssistantMessage);
      });
      const registration = bridge.register({
        workspaceId: 'workspace-1',
        tabId: 'tab-1',
        paneId: 'pane-1',
        cwd: '/workspace',
        config: {},
      });
      const internal = bridge as unknown as {
        bindings: Map<string, { turnSequence: number }>;
        enrichCompletion(
          token: string,
          kind: 'pi',
          normalized: { session: { id: string }; ended: boolean },
          sessionFile: string,
          afterByteOffset: number,
          turnSequence: number,
        ): Promise<void>;
      };
      const token = registration.env.HEARTH_AGENT_SESSION_TOKEN!;
      const enrichment = internal.enrichCompletion(
        token,
        'pi',
        { session: { id: 'pi-session-1' }, ended: false },
        transcript,
        0,
        0,
      );
      // A prompt hook increments this sequence while transcript I/O is pending.
      internal.bindings.get(token)!.turnSequence += 1;
      await enrichment;
      expect(updates).toEqual([]);

      const removed = bridge.register({
        workspaceId: 'workspace-1',
        tabId: 'tab-2',
        paneId: 'pane-2',
        cwd: '/workspace',
        config: {},
      });
      const removedToken = removed.env.HEARTH_AGENT_SESSION_TOKEN!;
      const removedEnrichment = internal.enrichCompletion(
        removedToken,
        'pi',
        { session: { id: 'pi-session-1' }, ended: false },
        transcript,
        0,
        0,
      );
      bridge.unregister(removedToken);
      await removedEnrichment;
      expect(updates).toEqual([]);

      const current = bridge.register({
        workspaceId: 'workspace-1',
        tabId: 'tab-3',
        paneId: 'pane-3',
        cwd: '/workspace',
        config: {},
      });
      await internal.enrichCompletion(
        current.env.HEARTH_AGENT_SESSION_TOKEN!,
        'pi',
        { session: { id: 'pi-session-1' }, ended: false },
        transcript,
        0,
        0,
      );
      expect(updates).toEqual(['Stale reply.']);
    } finally {
      await bridge.close();
      restoreAgentConfigEnv();
      rmSync(directory, { recursive: true, force: true });
    }
  });

  test('rebases managed Codex trust without retaining stale index blocks', () => {
    const directory = mkdtempSync(join(tmpdir(), 'hearth-agent-trust-'));
    const codexHome = join(directory, 'codex');
    mkdirSync(codexHome, { recursive: true });
    const hooksPath = join(codexHome, 'hooks.json');
    const configPath = join(codexHome, 'config.toml');
    writeFileSync(
      hooksPath,
      JSON.stringify({ hooks: { Stop: [{ hooks: [{ command: 'user-one' }] }] } }),
    );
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
      expect(hooks.match(/hearth-agent-session/g)?.length).toBe(5);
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

  test('bounds Pi hook delivery and attaches the current assistant reply to completion', async () => {
    const handlers = new Map<string, (event: unknown, context: unknown) => void>();
    const requests: Array<Record<string, unknown>> = [];
    let releaseFirst: (() => void) | undefined;
    const fetchMock = (async (_url: string, init: { body?: string }) => {
      requests.push(JSON.parse(init.body ?? '{}') as Record<string, unknown>);
      if (requests.length === 1)
        await new Promise<void>((resolve) => {
          releaseFirst = resolve;
        });
      return { ok: true };
    }) as typeof fetch;
    const source = buildPiExtensionSource().replace(
      'export default function (pi)',
      'return function (pi)',
    );
    const factory = Function(
      'fetch',
      'process',
      'AbortSignal',
      'require',
      source,
    )(
      fetchMock,
      {
        env: {
          HEARTH_AGENT_SESSION_ENDPOINT: 'http://127.0.0.1:1',
          HEARTH_AGENT_SESSION_TOKEN: 'token',
        },
      },
      { timeout: () => undefined },
      undefined,
    ) as (pi: {
      on: (name: string, handler: (event: unknown, context: unknown) => void) => void;
    }) => void;
    factory({ on: (name, handler) => handlers.set(name, handler) });
    const context = {
      sessionManager: {
        getSessionId: () => 'pi-session',
        getSessionFile: () => '/not-created-yet.jsonl',
      },
    };

    handlers.get('before_agent_start')?.({ prompt: 'hi' }, context);
    handlers.get('message_end')?.(
      {
        message: {
          role: 'assistant',
          content: [
            { type: 'thinking', thinking: 'private' },
            { type: 'text', text: 'Hi! What can I help you with today?' },
          ],
        },
      },
      context,
    );
    handlers.get('agent_settled')?.({}, context);
    await waitFor(() => requests.length === 1);
    releaseFirst?.();
    await waitFor(() => requests.length === 2);

    expect(requests.map(({ eventName }) => eventName)).toEqual([
      'before_agent_start',
      'agent_settled',
    ]);
    expect(requests[1]).toMatchObject({
      session_id: 'pi-session',
      session_file: '/not-created-yet.jsonl',
      lastAssistantMessage: 'Hi! What can I help you with today?',
    });
    expect(JSON.stringify(requests)).not.toContain('private');
  });

  test('binds OpenCode assistant parts to their session and carries them into idle', async () => {
    const requests: Array<Record<string, unknown>> = [];
    const source = buildOpenCodePluginSource()
      .replace('export const HearthAgentSession =', 'const HearthAgentSession =')
      .replace('export default HearthAgentSession;', 'return HearthAgentSession;');
    const factory = Function(
      'fetch',
      'process',
      'AbortSignal',
      source,
    )(
      (async (_url: string, init: { body?: string }) => {
        requests.push(JSON.parse(init.body ?? '{}') as Record<string, unknown>);
        return { ok: true };
      }) as typeof fetch,
      {
        env: {
          HEARTH_AGENT_SESSION_ENDPOINT: 'http://127.0.0.1:1',
          HEARTH_AGENT_SESSION_TOKEN: 'token',
        },
      },
      { timeout: () => undefined },
    ) as () => Promise<{ event: (input: { event: unknown }) => Promise<void> }>;
    const plugin = await factory();

    await plugin.event({
      event: {
        type: 'message.updated',
        properties: { sessionID: 'session-1', info: { id: 'message-1', role: 'assistant' } },
      },
    });
    await plugin.event({
      event: {
        type: 'message.part.updated',
        properties: {
          sessionID: 'session-1',
          part: { messageID: 'message-1', type: 'text', text: 'OpenCode reply.' },
        },
      },
    });
    await plugin.event({ event: { type: 'session.idle', properties: { sessionID: 'session-1' } } });

    expect(requests[1]).toMatchObject({
      type: 'AssistantMessage',
      properties: { sessionID: 'session-1' },
      role: 'assistant',
      text: 'OpenCode reply.',
    });
    expect(requests[2]).toMatchObject({
      type: 'session.idle',
      properties: { sessionID: 'session-1', lastAssistantMessage: 'OpenCode reply.' },
    });

    await plugin.event({
      event: {
        type: 'message.updated',
        properties: { sessionID: 'session-1', info: { id: 'message-2', role: 'user' } },
      },
    });
    await plugin.event({
      event: {
        type: 'message.part.updated',
        properties: {
          sessionID: 'session-1',
          part: { messageID: 'message-2', type: 'text', text: 'Next turn' },
        },
      },
    });
    await plugin.event({ event: { type: 'session.idle', properties: { sessionID: 'session-1' } } });
    expect(requests.at(-1)).toMatchObject({
      type: 'session.idle',
      properties: { sessionID: 'session-1' },
    });
    expect(
      (requests.at(-1)?.properties as Record<string, unknown>).lastAssistantMessage,
    ).toBeUndefined();
  });
});

async function waitFor(predicate: () => boolean): Promise<void> {
  for (let attempt = 0; attempt < 100; attempt += 1) {
    if (predicate()) return;
    await Bun.sleep(5);
  }
  throw new Error('Timed out waiting for generated hook delivery.');
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

test('Bridge startup shares discovery and shutdown prevents a late server', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-bridge-startup-'));
  let release!: () => void;
  let calls = 0;
  const discovery = new Promise<void>((resolve) => {
    release = resolve;
  });
  const bridge = new AgentSessionBridge({} as RuntimeStorage, directory, undefined, async () => {
    calls++;
    await discovery;
    return { environment: {}, executables: {} };
  });
  try {
    const first = bridge.start(false);
    const second = bridge.start(false);
    expect(second).toBe(first);
    const rejected = Promise.allSettled([first, second]);
    const closing = bridge.close();
    release();
    expect((await rejected).every((result) => result.status === 'rejected')).toBe(true);
    await closing;
    expect(calls).toBe(1);
    expect(existsSync(join(directory, 'endpoint.env'))).toBe(false);
    await expect(bridge.start()).rejects.toThrow('closed');
  } finally {
    await bridge.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

test('Bridge startup can retry failed discovery', async () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-bridge-retry-'));
  let calls = 0;
  const bridge = new AgentSessionBridge({} as RuntimeStorage, directory, undefined, async () => {
    calls++;
    throw new Error('discovery failed');
  });
  try {
    await expect(bridge.start()).rejects.toThrow('discovery failed');
    await expect(bridge.start()).rejects.toThrow('discovery failed');
    expect(calls).toBe(2);
  } finally {
    await bridge.close();
    rmSync(directory, { recursive: true, force: true });
  }
});

async function withLiveHookBridge(
  run: (fixture: {
    directory: string;
    env: Record<string, string>;
    updates: AgentHookUpdate[];
    replay: () => void;
    post: (kind: string, payload: Record<string, unknown>) => Promise<number>;
  }) => Promise<void>,
): Promise<void> {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-hook-lifecycle-'));
  const environment = Object.fromEntries(
    ['CODEX_HOME', 'CLAUDE_CONFIG_DIR', 'OPENCODE_CONFIG_DIR', 'PI_CODING_AGENT_DIR'].map((key) => [
      key,
      join(directory, key),
    ]),
  );
  const bridge = new AgentSessionBridge(
    {
      saveTerminalAgentRecovery() {},
      deleteTerminalAgentRecovery() {},
    } as unknown as RuntimeStorage,
    directory,
    undefined,
    async () => ({ environment, executables: { claude: '/bin/sh' } }),
  );
  const updates: AgentHookUpdate[] = [];
  try {
    await bridge.start();
    bridge.onUpdate((update) => updates.push(update));
    const registration = bridge.register({
      workspaceId: 'workspace',
      tabId: 'tab',
      paneId: 'pane',
      cwd: directory,
      config: {},
    });
    await run({
      directory,
      env: registration.env,
      updates,
      replay: registration.replay,
      post: async (kind, payload) =>
        (
          await fetch(registration.env.HEARTH_AGENT_SESSION_ENDPOINT + '/hook/' + kind, {
            method: 'POST',
            headers: { 'x-hearth-agent-session-token': registration.token },
            body: JSON.stringify(payload),
          })
        ).status,
    });
  } finally {
    await bridge.close();
    rmSync(directory, { recursive: true, force: true });
  }
}

describe('CLI hook activity lifecycles', () => {
  test('replays child lifecycles conservatively without an early parent completion', async () => {
    await withLiveHookBridge(async ({ env, updates, replay }) => {
      const spool = env.HEARTH_AGENT_SESSION_SPOOL_FILE!;
      const write = (events: Record<string, unknown>[]) =>
        writeFileSync(
          spool,
          events
            .map((payload) =>
              JSON.stringify({
                source: 'claude',
                receivedAt: Date.now(),
                payload: { session_id: 'main', ...payload },
              }),
            )
            .join('\n') + '\n',
        );
      write([
        { hook_event_name: 'UserPromptSubmit' },
        { hook_event_name: 'SubagentStart', agent_id: 'child' },
        { hook_event_name: 'Stop' },
      ]);
      replay();
      expect(updates.every((update) => update.replayed && update.activity === 'unknown')).toBe(
        true,
      );
      write([{ hook_event_name: 'SubagentStop', agent_id: 'child' }]);
      replay();
      expect(updates.at(-1)).toMatchObject({ activity: 'done', replayed: true });
    });
  });

  test('maps tool work, permission resolution, questions and failures without unknown transitions', async () => {
    await withLiveHookBridge(async ({ post, updates, directory }) => {
      const settings = JSON.parse(
        readFileSync(join(directory, 'CLAUDE_CONFIG_DIR', 'settings.json'), 'utf8'),
      );
      const events = [
        ['UserPromptSubmit', 'working', undefined],
        ['PreToolUse', 'working', 'Bash'],
        ['PermissionRequest', 'waiting-permission', 'Bash'],
        ['PostToolUse', 'working', 'Bash'],
        ['PreToolUse', 'waiting-input', 'AskUserQuestion'],
        ['PostToolUse', 'working', 'AskUserQuestion'],
        ['PostToolUseFailure', 'working', 'Bash'],
        ['StopFailure', 'failed', undefined],
      ] as const;
      for (const [event, activity, tool] of events) {
        // Verify the installed subscription and the HTTP consumer together.
        expect(settings.hooks[event!]).toHaveLength(1);
        expect(
          await post('claude', { hook_event_name: event, session_id: 'main', tool_name: tool }),
        ).toBe(204);
        expect(updates.at(-1)?.activity).toBe(activity);
      }
      await post('codex', { hook_event_name: 'UserPromptSubmit', session_id: 'codex' });
      await post('codex', {
        hook_event_name: 'PreToolUse',
        session_id: 'codex',
        tool_name: 'exec_command',
      });
      expect(updates.at(-1)?.activity).toBe('working');
      const count = updates.length;
      expect(
        await post('codex', { hook_event_name: 'FutureBookkeepingEvent', session_id: 'codex' }),
      ).toBe(202);
      expect(updates).toHaveLength(count);
    });
  });

  test('tracks concurrent Claude children without completing or replacing their parent', async () => {
    await withLiveHookBridge(async ({ post, updates, directory }) => {
      const settings = JSON.parse(
        readFileSync(join(directory, 'CLAUDE_CONFIG_DIR', 'settings.json'), 'utf8'),
      );
      expect(settings.hooks.SubagentStart).toHaveLength(1);
      expect(settings.hooks.SubagentStop).toHaveLength(1);
      const send = (event: string, extra = {}) =>
        post('claude', { hook_event_name: event, session_id: 'main', ...extra });
      await send('UserPromptSubmit');
      await send('SubagentStart', { agent_id: 'a' });
      await send('SubagentStart', { agent_id: 'b' });
      await send('PermissionRequest', { agent_id: 'a', tool_name: 'Bash' });
      expect(updates.at(-1)?.activity).toBe('waiting-permission');
      await send('PreToolUse', { agent_id: 'b', tool_name: 'Read' });
      expect(updates.at(-1)?.activity).toBe('waiting-permission');
      await send('PostToolUse', { agent_id: 'a', tool_name: 'Bash' });
      expect(updates.at(-1)?.activity).toBe('working');
      await send('Stop', { last_assistant_message: 'Parent reply' });
      expect(updates.at(-1)).toMatchObject({
        activity: 'working',
        lastAssistantMessage: 'Parent reply',
      });
      await send('SubagentStop', { agent_id: 'a', last_assistant_message: 'Child reply' });
      expect(updates.at(-1)).toMatchObject({
        activity: 'working',
        providerSessionId: 'main',
        ended: false,
      });
      expect(updates.at(-1)?.lastAssistantMessage).toBeUndefined();
      await send('SubagentStop', { agent_id: 'b' });
      expect(updates.at(-1)?.activity).toBe('done');
      const count = updates.length;
      expect(await send('SubagentStop', { agent_id: 'internal-agent' })).toBe(202);
      expect(await send('SubagentStop')).toBe(202);
      expect(updates).toHaveLength(count);
      await send('SubagentStart', { agent_id: 'b' });
      expect(updates.at(-1)?.activity).toBe('working');
      await send('SubagentStop', { agent_id: 'b' });
      expect(updates.at(-1)?.activity).toBe('done');
      await send('UserPromptSubmit');
      await send('SubagentStart', { agent_id: 'background' });
      await send('UserPromptSubmit');
      await send('Stop');
      expect(updates.at(-1)?.activity).toBe('working');
      await post('claude', { hook_event_name: 'SessionStart', session_id: 'new-main' });
      expect(await send('SubagentStop', { agent_id: 'background' })).toBe(202);
      await post('claude', { hook_event_name: 'Stop', session_id: 'new-main' });
      expect(updates.at(-1)?.activity).toBe('done');
      await post('claude', { hook_event_name: 'SessionEnd', session_id: 'new-main' });
      expect(
        await post('claude', {
          hook_event_name: 'SubagentStart',
          session_id: 'new-main',
          agent_id: 'late',
        }),
      ).toBe(202);
      expect(updates.at(-1)).toMatchObject({ activity: 'unknown', ended: true });
    });
  });

  test('accepts Claude child activity after a blocked stop without a new SubagentStart', async () => {
    await withLiveHookBridge(async ({ post, updates }) => {
      const send = (event: string, extra = {}) =>
        post('claude', { hook_event_name: event, session_id: 'main', ...extra });
      await send('UserPromptSubmit');
      await send('SubagentStart', { agent_id: 'child' });
      await send('SubagentStop', { agent_id: 'child', stop_hook_active: false });
      expect(await send('PreToolUse', { agent_id: 'child', tool_name: 'Read' })).toBe(204);
      await send('Stop');
      expect(updates.at(-1)?.activity).toBe('working');
      await send('SubagentStop', { agent_id: 'child', stop_hook_active: true });
      expect(updates.at(-1)?.activity).toBe('done');
      expect(
        await send('PermissionRequest', {
          agent_id: 'child',
          tool_name: 'Bash',
          tool_input: { command: 'npm test' },
        }),
      ).toBe(204);
      expect(updates.at(-1)).toMatchObject({ activity: 'waiting-permission', toolName: 'Bash' });
      await send('PostToolUse', { agent_id: 'child', tool_name: 'Bash' });
      expect(updates.at(-1)?.activity).toBe('working');
      await send('SubagentStop', { agent_id: 'child' });
      expect(updates.at(-1)?.activity).toBe('done');
    });
  });

  test('retains the active wait context across concurrent child and parent reports', async () => {
    await withLiveHookBridge(async ({ post, updates }) => {
      const send = (event: string, extra = {}) =>
        post('claude', { hook_event_name: event, session_id: 'main', ...extra });
      await send('UserPromptSubmit');
      await send('PreToolUse', { tool_name: 'Agent', tool_input: { prompt: 'Review' } });
      await send('SubagentStart', { agent_id: 'a' });
      await send('SubagentStart', { agent_id: 'b' });
      await send('PermissionRequest', {
        agent_id: 'a',
        tool_name: 'Bash',
        tool_input: { command: 'npm test' },
        question: 'Allow tests?',
      });
      const permission = {
        activity: 'waiting-permission',
        interactionMessage: 'Allow tests?',
        toolName: 'Bash',
      };
      expect(updates.at(-1)).toMatchObject(permission);
      expect(updates.at(-1)?.toolInput).toContain('npm test');
      await send('PreToolUse', {
        agent_id: 'b',
        tool_name: 'AskUserQuestion',
        tool_input: { questions: [{ question: 'Which branch?' }] },
      });
      expect(updates.at(-1)).toMatchObject(permission);
      await send('PreToolUse', { tool_name: 'Read' });
      expect(updates.at(-1)).toMatchObject(permission);
      await send('PostToolUse', { agent_id: 'a', tool_name: 'Bash' });
      expect(updates.at(-1)).toMatchObject({
        activity: 'waiting-input',
        interactionMessage: 'Which branch?',
        toolName: 'AskUserQuestion',
      });
      await send('PermissionRequest', { tool_name: 'Write', question: 'Allow parent write?' });
      await send('SubagentStop', { agent_id: 'b', last_assistant_message: 'Child reply' });
      expect(updates.at(-1)).toMatchObject({
        activity: 'waiting-permission',
        interactionMessage: 'Allow parent write?',
        toolName: 'Write',
      });
      expect(updates.at(-1)?.lastAssistantMessage).toBeUndefined();
      await send('PostToolUse', { tool_name: 'Write' });
      expect(updates.at(-1)?.activity).toBe('working');
      expect(updates.at(-1)?.interactionMessage).toBeUndefined();
      await send('SubagentStop', { agent_id: 'a', last_assistant_message: 'Another child reply' });
      expect(updates.at(-1)?.lastAssistantMessage).toBeUndefined();
    });
  });

  test('consumes actual Pi extension completion payloads with and without model metadata', async () => {
    await withLiveHookBridge(async ({ env, updates }) => {
      const deliveries: Promise<Response>[] = [];
      const handlers = new Map<string, (event: unknown, context: unknown) => void>();
      const factory = Function(
        'fetch',
        'process',
        'AbortSignal',
        'require',
        buildPiExtensionSource().replace('export default function (pi)', 'return function (pi)'),
      )(
        (url: string, init: RequestInit) => {
          const request = fetch(url, init);
          deliveries.push(request);
          return request;
        },
        { env },
        AbortSignal,
        undefined,
      );
      factory({
        on: (name: string, handler: (event: unknown, context: unknown) => void) =>
          handlers.set(name, handler),
      });
      for (const model of [undefined, { id: 'test-model' }]) {
        const context = { sessionManager: { getSessionId: () => 'pi-main' }, model };
        handlers.get('before_agent_start')!({ prompt: 'test' }, context);
        await Promise.all(deliveries);
        await new Promise((resolve) => setTimeout(resolve, 0));
        expect(updates.at(-1)?.activity).toBe('working');
        handlers.get('agent_settled')!({}, context);
        await Promise.all(deliveries);
        await new Promise((resolve) => setTimeout(resolve, 0));
        expect(updates.at(-1)).toMatchObject({ activity: 'done' });
        expect(updates.at(-1)?.metadataOnly).toBeUndefined();
      }
    });
  });

  test('consumes OpenCode plugin parent and nested child events while ignoring bookkeeping', async () => {
    await withLiveHookBridge(async ({ env, updates }) => {
      const factory = Function(
        'fetch',
        'process',
        'AbortSignal',
        buildOpenCodePluginSource()
          .replace('export const HearthAgentSession =', 'const HearthAgentSession =')
          .replace('export default HearthAgentSession;', 'return HearthAgentSession;'),
      )(fetch, { env }, AbortSignal);
      const plugin = await factory();
      const send = (type: string, properties: Record<string, unknown>) =>
        plugin.event({ event: { type, properties } });
      await send('session.status', { sessionID: 'main', status: { type: 'busy' } });
      const count = updates.length;
      await send('message.updated', { sessionID: 'main', info: { id: 'message', role: 'user' } });
      expect(updates).toHaveLength(count);
      await send('session.created', { info: { id: 'child', parentID: 'main' } });
      await send('session.created', { info: { id: 'nested', parentID: 'child' } });
      await send('session.idle', { sessionID: 'main' });
      expect(updates.at(-1)).toMatchObject({ activity: 'working', providerSessionId: 'main' });
      await send('session.idle', { sessionID: 'child' });
      expect(updates.at(-1)?.activity).toBe('working');
      await send('permission.asked', {
        id: 'permission-1',
        sessionID: 'nested',
        permission: 'bash',
        patterns: ['npm test *'],
        metadata: { command: 'npm test -- --run', secret: 'must-not-leak' },
        always: [],
      } satisfies PermissionRequest);
      expect(updates.at(-1)).toMatchObject({
        activity: 'waiting-permission',
        interactionMessage: 'bash: npm test -- --run',
        toolName: 'bash',
        toolInput: 'npm test -- --run',
      });
      await send('permission.replied', { sessionID: 'nested' });
      expect(updates.at(-1)?.activity).toBe('working');
      await send('permission.asked', {
        id: 'permission-2',
        sessionID: 'nested',
        permission: 'external_directory',
        patterns: ['/workspace/shared/*', '/workspace/docs/*'],
        metadata: { secret: 'must-not-leak' },
        always: [],
      } satisfies PermissionRequest);
      expect(updates.at(-1)).toMatchObject({
        activity: 'waiting-permission',
        toolName: 'external_directory',
        toolInput: '/workspace/shared/*, /workspace/docs/*',
        interactionMessage: 'external_directory: /workspace/shared/*, /workspace/docs/*',
      });
      expect(JSON.stringify(updates)).not.toContain('must-not-leak');
      await send('permission.replied', {
        sessionID: 'nested',
        requestID: 'permission-2',
        reply: 'once',
      });
      for (const sessionID of ['main', 'nested']) {
        await send('question.asked', {
          id: 'question-1',
          sessionID,
          questions: [
            {
              question: 'Which branch?',
              header: 'Branch',
              options: [{ label: 'main', description: 'Main branch' }],
            },
            {
              question: 'Run tests?',
              header: 'Tests',
              options: [{ label: 'Yes', description: 'Run tests' }],
            },
          ],
        } satisfies QuestionRequest);
        expect(updates.at(-1)).toMatchObject({
          activity: 'waiting-input',
          providerSessionId: 'main',
          toolName: 'question',
          interactionMessage: 'Which branch? Run tests?',
        });
        expect(updates.at(-1)?.lastAssistantMessage).toBeUndefined();
        await send('question.replied', {
          sessionID,
          requestID: 'question-1',
          answers: [['main'], ['Yes']],
        });
        expect(updates.at(-1)?.activity).toBe('working');
      }
      await send('session.idle', { sessionID: 'main' });

      await send('session.deleted', { info: { id: 'nested' } });
      expect(updates.at(-1)).toMatchObject({
        activity: 'done',
        providerSessionId: 'main',
        ended: false,
      });
      await send('session.status', { sessionID: 'child', status: { type: 'busy' } });
      expect(updates.at(-1)?.activity).toBe('working');
      await send('session.error', { sessionID: 'child' });
      expect(updates.at(-1)?.activity).toBe('done');
    });
  });
});

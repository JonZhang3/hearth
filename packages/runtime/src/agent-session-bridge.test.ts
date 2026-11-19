import type { PermissionRequest } from '@opencode-ai/sdk/v2';
import type { TerminalAgentRecoveryRecord } from './storage.ts';
import { type AgentRuntimeProbe, type AgentHookUpdate } from './agent-session-bridge.ts';
import { describe, expect, test } from 'bun:test';

import { ProviderAccountIdSchema, ProviderInstanceIdSchema } from '@hearth/contracts';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

import type { RuntimeStorage } from './storage.ts';
import {
  AgentSessionBridge,
  buildAgentResumeArgv,
  installManagedAgentHooks,
  removeManagedAgentHooks,
} from './agent-session-bridge.ts';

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
    const nativeCommand = `/bin/sh '${join(directory, 'native', 'agent-hooks', 'hearth-agent-session-codex.sh')}' # hearth-native-agent-session`;
    const nativeTrust = `# BEGIN hearth-native-agent-session\n[hooks.state."${join(codexHome, 'hooks.json')}:stop:2:0"]\ntrusted_hash = "sha256:native-fixture"\n# END hearth-native-agent-session`;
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
      const configPath = join(codexHome, 'hooks.json');
      const shared = JSON.parse(readFileSync(configPath, 'utf8'));
      shared.hooks.Stop.push({ hooks: [{ command: nativeCommand }] });
      writeFileSync(configPath, JSON.stringify(shared));
      const trustPath = join(codexHome, 'config.toml');
      writeFileSync(trustPath, `${readFileSync(trustPath, 'utf8')}\n${nativeTrust}\n`);
      installManagedAgentHooks(scripts, probe);
      const firstCodexHooks = readFileSync(join(codexHome, 'hooks.json'), 'utf8');
      const firstClaudeSettings = readFileSync(join(claudeHome, 'settings.json'), 'utf8');
      const firstCodexTrust = readFileSync(join(codexHome, 'config.toml'), 'utf8');
      installManagedAgentHooks(scripts, probe);
      const codexHooks = readFileSync(join(codexHome, 'hooks.json'), 'utf8');
      const claudeSettings = readFileSync(join(claudeHome, 'settings.json'), 'utf8');
      expect(codexHooks).toBe(firstCodexHooks);
      expect(claudeSettings).toBe(firstClaudeSettings);
      expect(readFileSync(join(codexHome, 'config.toml'), 'utf8')).toBe(firstCodexTrust);
      expect(codexHooks).toContain('user-hook');
      expect(JSON.parse(codexHooks).hooks.Stop[2].hooks[0].command).toBe(nativeCommand);
      expect(claudeSettings).toContain('user-hook');
      expect(firstCodexTrust).toContain('[features]\nhooks = true');
      expect(firstCodexTrust).toContain('[other]\nhooks = true');
      expect(firstCodexTrust).toContain(nativeTrust);
      expect(firstCodexTrust.split(/\n\s*\[/, 1)[0]).not.toMatch(/^hooks\s*=/m);

      removeManagedAgentHooks(scripts, probe);
      expect(readFileSync(join(codexHome, 'hooks.json'), 'utf8')).toContain('user-hook');
      expect(JSON.parse(readFileSync(configPath, 'utf8')).hooks.Stop).toEqual([
        { hooks: [{ command: 'user-hook' }] },
        { hooks: [{ command: nativeCommand }] },
      ]);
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
  test('tracks concurrent Claude children without completing or replacing their parent', async () => {
    await withLiveHookBridge(async ({ post, updates }) => {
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
});

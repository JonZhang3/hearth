import { describe, expect, test } from 'bun:test';
import { ProviderInstanceIdSchema, ProviderInstanceConfigSchema, ThreadIdSchema, type ProviderInstanceConfig, type ProviderSession } from '@hearth/contracts';
import { HearthRuntimeError } from '../errors';
import { ClaudeAdapter, mapClaudeAuth, parseClaudeAuthStatus } from './claude';
import { CodexAdapter, mapCodexAuth } from './codex';
import { CodexAppServerClient } from './codex/client';
import { OpenCodeAdapter } from './opencode';
import { PiAdapter } from './pi';

const threadId = ThreadIdSchema.parse('thread-1');

function config(kind: ProviderInstanceConfig['kind']): ProviderInstanceConfig {
  return ProviderInstanceConfigSchema.parse({
    instanceId: ProviderInstanceIdSchema.parse(kind),
    kind,
    displayName: kind,
    enabled: true,
    binaryPath: kind,
  });
}

function session(provider: ProviderSession['provider']): ProviderSession {
  return {
    threadId,
    providerInstanceId: ProviderInstanceIdSchema.parse(provider),
    provider,
    status: 'ready',
    cwd: '/tmp/hearth-provider-test',
    runtimeMode: 'approval-required',
    createdAt: '2026-08-21T00:00:00.000Z',
    updatedAt: '2026-08-21T00:00:00.000Z',
  };
}

describe('provider regression coverage', () => {
  test('OpenCode keeps the native session on conservative permission rules', () => {
    const adapter = new OpenCodeAdapter(config('opencode'));
    const permissionRules = () => (adapter as any).basePermissionRules();

    expect(permissionRules()).toEqual([
      { permission: '*', pattern: '*', action: 'ask' },
      { permission: 'question', pattern: '*', action: 'allow' },
    ]);
  });

  test('OpenCode auto-approves only permissions allowed by the current runtime mode', () => {
    const adapter = new OpenCodeAdapter(config('opencode'));
    const shouldAutoApprove = (mode: ProviderSession['runtimeMode'], properties: Record<string, unknown>) =>
      (adapter as any).shouldAutoApprovePermission(mode, properties);

    expect(shouldAutoApprove('approval-required', { permission: 'edit' })).toBe(false);
    expect(shouldAutoApprove('auto-accept-edits', { permission: 'edit' })).toBe(true);
    expect(shouldAutoApprove('auto-accept-edits', { permission: 'bash' })).toBe(false);
    expect(shouldAutoApprove('full-access', { permission: 'bash' })).toBe(true);
  });

  test('Codex maps runtime modes to turn-level permission overrides', () => {
    const adapter = new CodexAdapter(config('codex'));
    const overrides = (mode: ProviderSession['runtimeMode']) => (adapter as any).turnPermissionOverrides(mode);

    expect(overrides('approval-required')).toMatchObject({ approvalPolicy: 'untrusted', sandboxPolicy: { type: 'readOnly' } });
    expect(overrides('auto-accept-edits')).toMatchObject({ approvalPolicy: 'on-request', sandboxPolicy: { type: 'workspaceWrite' } });
    expect(overrides('full-access')).toEqual({ approvalPolicy: 'never', sandboxPolicy: { type: 'dangerFullAccess' } });
  });

  test('OpenCode creates pending interactions only for asked events', () => {
    const adapter = new OpenCodeAdapter(config('opencode'));
    const context = {
      session: session('opencode'),
      sessionId: 'native-session',
      client: {},
      abortEvents: new AbortController(),
      pendingPermissions: new Set<string>(),
      pendingQuestions: new Set<string>(),
    };
    const handleEvent = (adapter as any).handleEvent.bind(adapter, context);

    handleEvent({
      type: 'permission.asked',
      properties: { id: 'approval-1', sessionID: 'native-session' },
    });
    expect(context.pendingPermissions.has('approval-1')).toBe(true);
    handleEvent({
      type: 'permission.replied',
      properties: {
        requestID: 'approval-1',
        sessionID: 'native-session',
        reply: 'once',
      },
    });
    expect(context.pendingPermissions.has('approval-1')).toBe(false);

    handleEvent({
      type: 'question.asked',
      properties: { id: 'question-1', sessionID: 'native-session' },
    });
    expect(context.pendingQuestions.has('question-1')).toBe(true);
    handleEvent({
      type: 'question.rejected',
      properties: { requestID: 'question-1', sessionID: 'native-session' },
    });
    expect(context.pendingQuestions.has('question-1')).toBe(false);
  });

  test('Codex falls back to rollback using the exact number of affected turns', async () => {
    const adapter = new CodexAdapter(config('codex'));
    const requests: Array<{ method: string; params: any }> = [];
    const context = {
      session: session('codex'),
      providerThreadId: 'native-thread',
      pending: new Map(),
      client: {
        async request(method: string, params: unknown) {
          requests.push({ method, params });
          if (method === 'thread/revert') throw new HearthRuntimeError('CODEX_RPC_METHOD_NOT_FOUND', 'Method not found.', false, 'codex');
          if (method === 'thread/read')
            return {
              thread: {
                id: 'native-thread',
                turns: [{ id: 'turn-a' }, { id: 'turn-b' }, { id: 'turn-c' }],
              },
            };
          if (method === 'thread/rollback') return { thread: { id: 'native-thread' } };
          throw new Error(`Unexpected request ${method}`);
        },
      },
    };
    (adapter as any).sessions.set(threadId, context);

    await adapter.revertThread({ threadId, beforeTurnId: 'turn-b' });

    expect(requests.map((request) => request.method)).toEqual(['thread/revert', 'thread/read', 'thread/rollback']);
    expect(requests[2]?.params).toEqual({
      threadId: 'native-thread',
      numTurns: 2,
    });
  });

  test('Codex identifies JSON-RPC method-not-found responses for compatibility fallback', async () => {
    const client = Object.create(CodexAppServerClient.prototype) as any;
    const response = new Promise((resolve, reject) => {
      client.pending = new Map([[1, { timeout: setTimeout(() => undefined, 1_000), resolve, reject }]]);
    });

    client.handleLine(
      JSON.stringify({
        id: 1,
        error: { code: -32601, message: 'Method not found' },
      }),
    );

    await expect(response).rejects.toMatchObject({
      code: 'CODEX_RPC_METHOD_NOT_FOUND',
      retryable: false,
    });
  });

  test('Codex closes a client when session initialization fails', async () => {
    const adapter = new CodexAdapter(config('codex'));
    let closed = 0;
    const client = {
      async request(method: string) {
        if (method === 'initialize') return {};
        throw new HearthRuntimeError('CODEX_RPC_ERROR', 'Unable to start thread.', false, 'codex');
      },
      notify() {},
      close() {
        closed += 1;
      },
    };
    (adapter as any).createClient = () => client;

    await expect(
      adapter.startSession({
        threadId,
        providerInstanceId: ProviderInstanceIdSchema.parse('codex'),
        cwd: '/tmp/hearth-provider-test',
        runtimeMode: 'approval-required',
      }),
    ).rejects.toThrow('Unable to start thread.');
    expect(closed).toBe(1);
  });

  test('Codex bounds model pagination and preserves model option metadata', async () => {
    const adapter = new CodexAdapter(config('codex'));
    let requests = 0;
    const client = {
      async request() {
        requests += 1;
        return {
          data: [{
            model: `gpt-page-${requests}`,
            displayName: `GPT Page ${requests}`,
            isDefault: requests === 1,
            supportedReasoningEfforts: [{ reasoningEffort: 'high' }],
            defaultReasoningEffort: 'high',
            serviceTiers: [{ id: 'fast' }],
            defaultServiceTier: 'default',
          }],
          nextCursor: `cursor-${requests}`,
        };
      },
    };

    const models = await (adapter as any).listModelsWithClient(client);

    expect(requests).toBe(32);
    expect(models).toHaveLength(32);
    expect(models[0]).toMatchObject({
      isDefault: true,
      reasoningEfforts: ['high'],
      defaultReasoningEffort: 'high',
      serviceTiers: ['fast'],
      defaultServiceTier: 'default',
    });
  });

  test('Codex accepts a null default service tier from app-server', async () => {
    const adapter = new CodexAdapter(config('codex'));
    const client = {
      async request() {
        return {
          data: [{
            model: 'gpt-current',
            displayName: 'GPT Current',
            serviceTiers: [{ id: 'priority' }],
            defaultServiceTier: null,
          }],
          nextCursor: null,
        };
      },
    };

    const models = await (adapter as any).listModelsWithClient(client);

    expect(models).toEqual([
      expect.objectContaining({
        id: 'gpt-current',
        serviceTiers: ['priority'],
        defaultServiceTier: undefined,
      }),
    ]);
  });

  test('Codex maps account plans without forwarding account payload fields', () => {
    expect(mapCodexAuth({
      account: { type: 'chatgpt', email: 'developer@example.com', planType: 'prolite', accessToken: 'secret' },
      requiresOpenaiAuth: true,
    })).toEqual({
      status: 'authenticated',
      account: 'developer@example.com',
      label: 'ChatGPT Pro 5x Subscription',
    });
    expect(mapCodexAuth({ account: null, requiresOpenaiAuth: true })).toEqual({
      status: 'unauthenticated',
      loginCommand: 'codex login',
    });
  });

  test('Claude maps subscription and external authentication metadata', () => {
    expect(mapClaudeAuth({
      email: 'developer@example.com',
      subscriptionType: 'max5',
      tokenSource: 'oauth',
    }, { status: 'authenticated', authMethod: 'claude.ai' })).toEqual({
      status: 'authenticated',
      account: 'developer@example.com',
      label: 'Claude Max 5x Subscription',
    });
    expect(mapClaudeAuth({ apiProvider: 'bedrock' }, { status: 'authenticated' })).toEqual({
      status: 'authenticated',
      label: 'Amazon Bedrock',
    });
  });

  test('Claude treats CLI status as authoritative and distinguishes credential sources', () => {
    const signedOut = parseClaudeAuthStatus({
      stdout: JSON.stringify({ loggedIn: false, authMethod: 'none', apiProvider: 'firstParty' }),
      stderr: '',
      exitCode: 1,
    });
    expect(signedOut).toEqual({ status: 'unauthenticated' });
    expect(mapClaudeAuth({ tokenSource: 'ANTHROPIC_AUTH_TOKEN' }, signedOut)).toEqual({
      status: 'unauthenticated',
      loginCommand: 'claude auth login',
    });

    const tokenAuth = parseClaudeAuthStatus({
      stdout: JSON.stringify({ loggedIn: true, authMethod: 'oauth_token', apiProvider: 'firstParty' }),
      stderr: '',
      exitCode: 0,
    });
    expect(mapClaudeAuth({ tokenSource: 'ANTHROPIC_AUTH_TOKEN' }, tokenAuth)).toEqual({
      status: 'authenticated',
      label: 'Claude Auth Token',
    });
    expect(mapClaudeAuth({ apiKeySource: 'ANTHROPIC_API_KEY' }, { status: 'authenticated', authMethod: 'api-key' })).toEqual({
      status: 'authenticated',
      label: 'Anthropic API Key',
    });
  });

  test('Claude reads account metadata from structured CLI status', () => {
    const evidence = parseClaudeAuthStatus({
      stdout: JSON.stringify({
        loggedIn: true,
        authMethod: 'claude.ai',
        apiProvider: 'firstParty',
        account: { email: 'developer@example.com', subscriptionType: 'pro' },
      }),
      stderr: '',
      exitCode: 0,
    });
    expect(mapClaudeAuth(undefined, evidence)).toEqual({
      status: 'authenticated',
      account: 'developer@example.com',
      label: 'Claude Pro Subscription',
    });
    expect(parseClaudeAuthStatus({ stdout: 'not-json', stderr: '', exitCode: 1 })).toEqual({ status: 'unknown' });
  });

  test('OpenCode uses structured connection state only to filter usable models', async () => {
    const adapter = new OpenCodeAdapter(config('opencode'));
    const models = await (adapter as any).readModels({
      provider: {
        async list() {
          return {
            data: {
              all: [
                { id: 'anthropic', models: { sonnet: { name: 'Sonnet' } } },
                { id: 'openai', models: { gpt: { name: 'GPT' } } },
              ],
              connected: ['anthropic'],
            },
          };
        },
      },
    });

    expect(models).toEqual([expect.objectContaining({ id: 'anthropic/sonnet' })]);
  });

  test('Claude applies acceptForSession suggestions only to the active session', async () => {
    const adapter = new ClaudeAdapter(config('claude'));
    const approvals = new Map<string, (value: unknown) => void>();
    (adapter as any).sessions.set(threadId, { session: session('claude') });

    const resultPromise = (adapter as any).handlePermission(
      threadId,
      'Bash',
      { command: 'bun test' },
      {
        signal: new AbortController().signal,
        toolUseID: 'tool-1',
        suggestions: [
          {
            type: 'addRules',
            rules: [{ toolName: 'Bash', ruleContent: 'bun test' }],
            behavior: 'allow',
            destination: 'projectSettings',
          },
        ],
      },
      approvals,
      new Map(),
    );
    const resolve = approvals.values().next().value;
    expect(resolve).toBeFunction();
    resolve('acceptForSession');

    expect(await resultPromise).toEqual({
      behavior: 'allow',
      updatedInput: { command: 'bun test' },
      updatedPermissions: [
        {
          type: 'addRules',
          rules: [{ toolName: 'Bash', ruleContent: 'bun test' }],
          behavior: 'allow',
          destination: 'session',
        },
      ],
    });
  });

  test('Pi maps RPC state to the configured default model and thinking effort', () => {
    const adapter = new PiAdapter(config('pi'));
    const models = (adapter as any).parseRpcModels(
      {
        data: {
          models: [{ provider: 'anthropic', id: 'claude-sonnet', name: 'Claude Sonnet', reasoning: true }],
        },
      },
      {
        data: {
          model: { provider: 'anthropic', id: 'claude-sonnet' },
          thinkingLevel: 'high',
        },
      },
    );

    expect(models).toEqual([
      expect.objectContaining({
        id: 'anthropic/claude-sonnet',
        isDefault: true,
        defaultReasoningEffort: 'high',
        reasoningEfforts: ['off', 'minimal', 'low', 'medium', 'high'],
      }),
    ]);
  });

  test('Pi remains available without account authentication', async () => {
    const adapter = new PiAdapter({ ...config('pi'), binaryPath: process.execPath });
    (adapter as any).discoverModels = async () => [];

    const snapshot = await adapter.probe(new AbortController().signal);

    expect(snapshot).toMatchObject({
      status: 'ready',
      installed: true,
      auth: { status: 'not_required' },
      message: 'Pi is available, but no models are configured.',
    });
  });
});

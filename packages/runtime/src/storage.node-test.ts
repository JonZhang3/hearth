import { strict as assert } from 'node:assert';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import test from 'node:test';
import { CHAT_SNAPSHOT_ACTIVITY_LIMIT, CHAT_SNAPSHOT_MESSAGE_LIMIT, ChatMessageSchema, ChatThreadSchema, DEFAULT_COMMIT_MESSAGE_PROMPT, ProjectIdSchema, ProviderInstanceConfigSchema, SshTargetSchema, ThreadIdSchema, WorkspaceIdSchema, WorkspaceSessionSchema, WorkspaceTabGroupIdSchema } from '@hearth/contracts';
import { RuntimeStorage } from './storage.ts';

/** Creates the smallest current Workspace snapshot required by storage tests. */
function emptyWorkspaceSession(workspaceId: ReturnType<typeof WorkspaceIdSchema.parse>) {
  const groupId = WorkspaceTabGroupIdSchema.parse(`${workspaceId}:group`);
  return WorkspaceSessionSchema.parse({
    schemaVersion: 3,
    workspaceId,
    tabs: [],
    activeTabId: null,
    tabGroups: [{ id: groupId, tabIds: [], activeTabId: null }],
    mainLayout: { kind: 'leaf', groupId },
    focusedGroupId: groupId,
    browser: { pendingReferences: [], recentEntries: [] },
    sidebar: { visible: true, width: 320, activeTool: 'file-explorer' },
    updatedAt: new Date(0).toISOString(),
  });
}

test('runtime storage migrates to product snapshots and removes experimental chat tables', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const legacy = new DatabaseSync(path);
    legacy.exec(`
      CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);
      INSERT INTO schema_migrations VALUES (1, datetime('now'));
      CREATE TABLE provider_instances(instance_id TEXT PRIMARY KEY, kind TEXT NOT NULL, display_name TEXT NOT NULL, enabled INTEGER NOT NULL, config_json TEXT NOT NULL, updated_at TEXT NOT NULL);
      INSERT INTO provider_instances VALUES ('codex', 'codex', 'Codex', 1, '{"instanceId":"codex","kind":"codex","displayName":"Codex","enabled":true,"binaryPath":"codex"}', datetime('now'));
      CREATE TABLE threads(id TEXT PRIMARY KEY);
      CREATE TABLE session_bindings(thread_id TEXT PRIMARY KEY);
      CREATE TABLE turns(id TEXT PRIMARY KEY);
      CREATE TABLE runtime_events(sequence INTEGER PRIMARY KEY);
    `);
    legacy.close();

    const storage = new RuntimeStorage(path);
    assert.equal(storage.listProviders().length, 1);
    storage.close();

    const inspected = new DatabaseSync(path);
    const names = (inspected.prepare("SELECT name FROM sqlite_master WHERE type = 'table'").all() as Array<{ name: string }>).map(({ name }) => name);
    assert.ok(names.includes('projects'));
    assert.ok(names.includes('workspaces'));
    assert.ok(names.includes('workspace_sessions'));
    assert.ok(names.includes('application_session'));
    assert.ok(names.includes('ssh_targets'));
    assert.ok(names.includes('terminal_agent_recovery'));
    assert.ok(!names.includes('threads'));
    assert.ok(!names.includes('turns'));
    assert.ok(!names.includes('runtime_events'));
    assert.deepEqual(
      (inspected.prepare('SELECT version FROM schema_migrations ORDER BY version').all() as Array<{ version: number }>).map(({ version }) => version),
      [1, 2, 3, 4, 5],
    );
    inspected.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage persists a full Provider snapshot independently from the legacy model catalog', () => {
  const storage = new RuntimeStorage(':memory:');
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: 'opencode',
    kind: 'opencode',
    displayName: 'OpenCode',
    enabled: true,
    binaryPath: 'opencode',
  });
  storage.upsertProvider(config);
  const checkedAt = '2026-01-01T00:00:00.000Z';
  storage.saveProviderSnapshotCache({
    instanceId: config.instanceId,
    kind: config.kind,
    configFingerprint: 'fingerprint',
    checkedAt,
    snapshot: {
      instanceId: config.instanceId,
      kind: config.kind,
      displayName: config.displayName,
      status: 'ready',
      installed: true,
      auth: { status: 'not_required' },
      version: '1.0.0',
      models: [],
      capabilities: {
        provider: 'opencode',
        resume: true,
        features: [],
      },
      checkedAt,
    },
  });
  assert.equal(storage.getProviderSnapshotCache(config.instanceId)?.snapshot.status, 'ready');
  assert.deepEqual(storage.getProviderSnapshotCache(config.instanceId)?.snapshot.models, []);
  assert.equal(storage.getProviderModelCatalog(config.instanceId), undefined);
  storage.close();
});

test('runtime storage rejects unsupported migration versions without rewriting the database', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const unsupported = new DatabaseSync(path);
    unsupported.exec(`
      CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);
      INSERT INTO schema_migrations VALUES (5, datetime('now'));
    `);
    unsupported.close();

    assert.throws(() => new RuntimeStorage(path), /Unsupported Hearth SQLite schema migration version/);

    const inspected = new DatabaseSync(path);
    assert.deepEqual(
      (inspected.prepare('SELECT version FROM schema_migrations').all() as Array<{ version: number }>).map(({ version }) => version),
      [5],
    );
    assert.equal(inspected.prepare("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'projects'").get(), undefined);
    inspected.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage persists non-secret SSH target configuration', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    const target = SshTargetSchema.parse({
      id: 'ssh-1',
      label: 'Build host',
      source: 'manual',
      host: 'build.example',
      port: 22,
      username: 'deploy',
      identityFile: '/keys/deploy',
      identitiesOnly: true,
      createdAt: '2026-01-01T00:00:00.000Z',
      updatedAt: '2026-01-01T00:00:00.000Z',
    });
    storage.saveSshTarget(target);
    assert.deepEqual(storage.getSshTarget(target.id), target);
    assert.equal(storage.listSshTargets().length, 1);
    assert.equal(storage.deleteSshTarget(target.id), true);
    assert.equal(storage.getSshTarget(target.id), undefined);
    storage.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage inserts Provider defaults without replacing user settings', () => {
  const storage = new RuntimeStorage(':memory:');
  const initial = ProviderInstanceConfigSchema.parse({
    instanceId: 'codex',
    kind: 'codex',
    displayName: 'Codex',
    enabled: false,
    binaryPath: '/custom/codex',
  });
  storage.upsertProvider(initial);
  storage.insertProviderIfMissing(
    ProviderInstanceConfigSchema.parse({
      instanceId: 'codex',
      kind: 'codex',
      displayName: 'Codex',
      enabled: true,
      binaryPath: 'codex',
    }),
  );
  assert.deepEqual(storage.listProviders(), [initial]);
  storage.close();
});

test('runtime storage locks Provider and model with the first durable Message', () => {
  const storage = new RuntimeStorage(':memory:');
  const projectId = ProjectIdSchema.parse('project-chat');
  const workspaceId = WorkspaceIdSchema.parse('workspace-chat');
  storage.saveProject({ id: projectId, name: 'Chat', rootPath: '/tmp/hearth-chat', vcs: 'git', createdAt: new Date(0).toISOString(), updatedAt: new Date(0).toISOString() });
  storage.syncWorkspaces(projectId, [{ id: workspaceId, projectId, path: '/tmp/hearth-chat', branch: 'main', head: 'abc', isMainWorktree: true, availability: 'available' }]);
  const threadId = ThreadIdSchema.parse('thread-chat');
  const thread = storage.createChatThread(ChatThreadSchema.parse({
    id: threadId, workspaceId, title: 'New Chat', providerInstanceId: null, modelId: null,
    runtimeMode: 'approval-required', interactionMode: 'default', messageCount: 0,
    configurationLocked: false, status: 'idle', activeTurnId: null, revision: 0, draft: '',
    createdAt: new Date(0).toISOString(), updatedAt: new Date(0).toISOString(),
  }));
  const configured = storage.updateChatThreadConfiguration(threadId, thread.revision, {
    providerInstanceId: 'codex' as never, modelId: 'gpt-5', modelOptions: {}, runtimeMode: 'approval-required', interactionMode: 'default',
  });
  const drafted = storage.updateChatDraft(threadId, 'draft');
  assert.equal(drafted.configurationLocked, false);
  const message = ChatMessageSchema.parse({
    id: 'message-1', threadId, role: 'user', content: 'hello', status: 'completed',
    createdAt: new Date(1).toISOString(), updatedAt: new Date(1).toISOString(),
  });
  const locked = storage.appendUserChatMessage(threadId, drafted.revision, message);
  assert.equal(locked.configurationLocked, true);
  assert.equal(locked.messageCount, 1);
  const modesUpdated = storage.updateChatThreadConfiguration(threadId, locked.revision, {
    providerInstanceId: configured.providerInstanceId,
    modelId: configured.modelId,
    modelOptions: configured.modelOptions,
    runtimeMode: 'full-access',
    interactionMode: 'plan',
  });
  assert.equal(modesUpdated.runtimeMode, 'full-access');
  assert.equal(modesUpdated.interactionMode, 'plan');
  assert.throws(
    () => storage.updateChatThreadConfiguration(threadId, modesUpdated.revision, {
      providerInstanceId: configured.providerInstanceId, modelId: 'gpt-5.1', modelOptions: {}, runtimeMode: 'approval-required', interactionMode: 'default',
    }),
    /cannot change after the first message/,
  );
  storage.close();
});

test('runtime storage creates Chat Threads and Tab bindings atomically', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-chat-tab-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    const projectId = ProjectIdSchema.parse('project-chat-tab');
    const workspaceId = WorkspaceIdSchema.parse('workspace-chat-tab');
    const createdAt = new Date(0).toISOString();
    storage.saveProject({ id: projectId, name: 'Chat', rootPath: '/tmp/chat-tab', vcs: 'git', createdAt, updatedAt: createdAt });
    storage.syncWorkspaces(projectId, [{ id: workspaceId, projectId, path: '/tmp/chat-tab', branch: 'main', head: 'abc', isMainWorktree: true, availability: 'available' }]);
    const thread = ChatThreadSchema.parse({
      id: ThreadIdSchema.parse('thread-atomic'), workspaceId, title: 'New Chat', providerInstanceId: null, modelId: null,
      runtimeMode: 'approval-required', interactionMode: 'default', messageCount: 0, configurationLocked: false,
      status: 'idle', activeTurnId: null, revision: 0, draft: '', createdAt, updatedAt: createdAt,
    });
    const baseSession = emptyWorkspaceSession(workspaceId);
    const session = WorkspaceSessionSchema.parse({
      ...baseSession,
      tabs: [{ id: 'chat-tab', kind: 'chat' as const, title: 'New Chat', status: 'ready' as const, workspaceId, threadId: thread.id, createdAt }],
      activeTabId: 'chat-tab',
      tabGroups: [{ ...baseSession.tabGroups[0]!, tabIds: ['chat-tab'], activeTabId: 'chat-tab' }],
      updatedAt: createdAt,
    });
    storage.createChatThreadWithWorkspaceSession(thread, session);
    assert.equal(storage.getChatThread(thread.id)?.id, thread.id);
    assert.equal(storage.getWorkspaceSession(workspaceId)?.tabs[0]?.id, 'chat-tab');

    const database = new DatabaseSync(path);
    database.exec("CREATE TRIGGER reject_workspace_update BEFORE UPDATE ON workspace_sessions BEGIN SELECT RAISE(ABORT, 'workspace write failed'); END");
    database.close();
    const rejectedThread = ChatThreadSchema.parse({ ...thread, id: ThreadIdSchema.parse('thread-rejected') });
    const rejectedSession = WorkspaceSessionSchema.parse({
      ...session,
      tabs: [...session.tabs, {
        id: 'chat-tab-rejected', kind: 'chat', title: 'New Chat', status: 'ready',
        workspaceId, threadId: rejectedThread.id, createdAt,
      }],
      tabGroups: session.tabGroups.map((group) => ({ ...group, tabIds: [...group.tabIds, 'chat-tab-rejected'] })),
    });
    assert.throws(() => storage.createChatThreadWithWorkspaceSession(rejectedThread, rejectedSession), /workspace write failed/);
    assert.equal(storage.getChatThread(rejectedThread.id), undefined);
    assert.equal(storage.getWorkspaceSession(workspaceId)?.tabs.length, 1);
    storage.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage returns deterministic bounded Chat timeline windows', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-chat-window-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    const projectId = ProjectIdSchema.parse('project-window');
    const workspaceId = WorkspaceIdSchema.parse('workspace-window');
    const threadId = ThreadIdSchema.parse('thread-window');
    const createdAt = '2026-01-01T00:00:00.000Z';
    storage.saveProject({ id: projectId, name: 'Window', rootPath: '/tmp/window', vcs: 'git', createdAt, updatedAt: createdAt });
    storage.syncWorkspaces(projectId, [{ id: workspaceId, projectId, path: '/tmp/window', branch: 'main', head: 'abc', isMainWorktree: true, availability: 'available' }]);
    storage.createChatThread(ChatThreadSchema.parse({
      id: threadId, workspaceId, title: 'Window', providerInstanceId: null, modelId: null,
      runtimeMode: 'approval-required', interactionMode: 'default', messageCount: CHAT_SNAPSHOT_MESSAGE_LIMIT + 1,
      configurationLocked: true, status: 'idle', activeTurnId: null, revision: 0, draft: '', createdAt, updatedAt: createdAt,
    }));
    storage.close();

    const database = new DatabaseSync(path);
    const insertMessage = database.prepare('INSERT INTO chat_messages(message_id, thread_id, snapshot_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)');
    const insertActivity = database.prepare('INSERT INTO chat_activities(activity_id, thread_id, snapshot_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)');
    database.exec('BEGIN');
    for (let index = 0; index <= CHAT_SNAPSHOT_MESSAGE_LIMIT; index += 1) {
      const id = `message-${String(index).padStart(5, '0')}`;
      insertMessage.run(id, threadId, JSON.stringify({ id, threadId, role: 'assistant', stream: 'assistant', content: id, status: 'completed', createdAt, updatedAt: createdAt }), createdAt, createdAt);
    }
    for (let index = 0; index <= CHAT_SNAPSHOT_ACTIVITY_LIMIT; index += 1) {
      const id = `activity-${String(index).padStart(5, '0')}`;
      insertActivity.run(id, threadId, JSON.stringify({ id, threadId, kind: 'status', eventType: 'item.updated', status: 'completed', title: id, payload: {}, createdAt, updatedAt: createdAt }), createdAt, createdAt);
    }
    database.exec('COMMIT');
    database.close();

    const reopened = new RuntimeStorage(path);
    const snapshot = reopened.getChatSnapshot(threadId);
    assert.ok(snapshot);
    assert.equal(snapshot.messages.length, CHAT_SNAPSHOT_MESSAGE_LIMIT);
    assert.equal(snapshot.messages[0]?.id, 'message-00001');
    assert.equal(snapshot.messages.at(-1)?.id, `message-${String(CHAT_SNAPSHOT_MESSAGE_LIMIT).padStart(5, '0')}`);
    assert.equal(snapshot.activities.length, CHAT_SNAPSHOT_ACTIVITY_LIMIT);
    assert.equal(snapshot.activities[0]?.id, 'activity-00001');
    assert.equal(snapshot.activities.at(-1)?.id, `activity-${String(CHAT_SNAPSHOT_ACTIVITY_LIMIT).padStart(5, '0')}`);
    reopened.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage pages Chat history by complete user turns', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-chat-pages-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    const projectId = ProjectIdSchema.parse('project-pages');
    const workspaceId = WorkspaceIdSchema.parse('workspace-pages');
    const threadId = ThreadIdSchema.parse('thread-pages');
    const createdAt = '2026-01-01T00:00:00.000Z';
    storage.saveProject({ id: projectId, name: 'Pages', rootPath: '/tmp/pages', vcs: 'git', createdAt, updatedAt: createdAt });
    storage.syncWorkspaces(projectId, [{ id: workspaceId, projectId, path: '/tmp/pages', branch: 'main', head: 'abc', isMainWorktree: true, availability: 'available' }]);
    storage.createChatThread(ChatThreadSchema.parse({
      id: threadId, workspaceId, title: 'Pages', providerInstanceId: null, modelId: null,
      runtimeMode: 'approval-required', interactionMode: 'default', messageCount: 8,
      configurationLocked: true, status: 'idle', activeTurnId: null, revision: 0, draft: '', createdAt, updatedAt: createdAt,
    }));
    storage.close();

    const database = new DatabaseSync(path);
    const insert = database.prepare('INSERT INTO chat_messages(message_id, thread_id, snapshot_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)');
    for (let ordinal = 0; ordinal < 8; ordinal += 1) {
      const id = `page-message-${ordinal}`;
      const role = ordinal % 2 === 0 ? 'user' : 'assistant';
      const timestamp = new Date(Date.parse(createdAt) + ordinal).toISOString();
      insert.run(id, threadId, JSON.stringify({ id, threadId, ordinal, role, stream: 'assistant', content: id, status: 'completed', createdAt: timestamp, updatedAt: timestamp }), timestamp, timestamp);
    }
    database.close();

    const reopened = new RuntimeStorage(path);
    const newest = reopened.getChatSnapshot(threadId, { turnLimit: 2 });
    assert.deepEqual(newest?.messages.map(({ ordinal }) => ordinal), [4, 5, 6, 7]);
    assert.deepEqual(newest?.page, { beforeCursor: '4', hasMore: true });
    const older = reopened.getChatSnapshot(threadId, { turnLimit: 2, beforeCursor: newest?.page?.beforeCursor ?? undefined });
    assert.deepEqual(older?.messages.map(({ ordinal }) => ordinal), [0, 1, 2, 3]);
    assert.deepEqual(older?.page, { beforeCursor: null, hasMore: false });
    reopened.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage persists validated Provider model catalogs and cascades deletion', () => {
  const storage = new RuntimeStorage(':memory:');
  const config = ProviderInstanceConfigSchema.parse({
    instanceId: 'codex',
    kind: 'codex',
    displayName: 'Codex',
    enabled: true,
    binaryPath: 'codex',
  });
  storage.upsertProvider(config);
  const catalog = storage.saveProviderModelCatalog({
    instanceId: config.instanceId,
    kind: config.kind,
    configFingerprint: 'fingerprint',
    models: [{ id: 'gpt-5', name: 'GPT-5', isDefault: true, reasoningEfforts: [], serviceTiers: [], availability: 'available' }],
    discoveredAt: '2026-08-31T00:00:00.000Z',
  });
  assert.deepEqual(storage.getProviderModelCatalog(config.instanceId), catalog);
  storage.deleteProvider(config.instanceId);
  assert.equal(storage.getProviderModelCatalog(config.instanceId), undefined);
  storage.close();
});

test('runtime storage persists application-wide Provider settings', () => {
  const storage = new RuntimeStorage(':memory:');
  const initial = storage.getProviderApplicationSettings();
  assert.deepEqual(initial, {
    checkForUpdates: true,
    defaultChatModel: null,
    commitMessageModel: null,
    commitMessagePrompt: DEFAULT_COMMIT_MESSAGE_PROMPT,
  });
  const saved = storage.saveProviderApplicationSettings({
    checkForUpdates: false,
    defaultChatModel: null,
    commitMessageModel: {
      instanceId: ProviderInstanceConfigSchema.parse({
        instanceId: 'codex',
        kind: 'codex',
        displayName: 'Codex',
        enabled: true,
        binaryPath: 'codex',
      }).instanceId,
      model: 'gpt-5',
    },
    commitMessagePrompt: 'Use a concise conventional commit subject.',
  });
  assert.deepEqual(storage.getProviderApplicationSettings(), saved);
  storage.close();
});

test('runtime storage drops the removed text-generation preference without a SQL migration', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-provider-settings-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const storage = new RuntimeStorage(path);
    storage.close();
    const database = new DatabaseSync(path);
    database.prepare('INSERT INTO provider_application_settings(singleton_id, settings_json, updated_at) VALUES (1, ?, ?)').run(
      JSON.stringify({
        checkForUpdates: false,
        textGenerationModel: { instanceId: 'codex', model: 'gpt-5' },
        commitMessagePrompt: [
          'Return one JSON object with exactly two string fields: "subject" and "body".',
          'The subject must be imperative, specific, at most 72 characters, and have no trailing period.',
          'The body may be empty. When present, explain why the change was made instead of repeating the patch. Do not include Git trailers. Do not wrap the JSON in Markdown.',
        ].join('\n'),
      }),
      new Date(0).toISOString(),
    );
    database.close();

    const reopened = new RuntimeStorage(path);
    assert.deepEqual(reopened.getProviderApplicationSettings(), {
      checkForUpdates: false,
      defaultChatModel: null,
      commitMessageModel: null,
      commitMessagePrompt: DEFAULT_COMMIT_MESSAGE_PROMPT,
    });
    reopened.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

test('runtime storage persists Project, Workspace, and recovery snapshots', () => {
  const directory = mkdtempSync(join(tmpdir(), 'hearth-storage-'));
  try {
    const path = join(directory, 'runtime.sqlite3');
    const projectId = ProjectIdSchema.parse('project-1');
    const workspaceId = WorkspaceIdSchema.parse('workspace-1');
    const now = '2026-01-01T00:00:00.000Z';
    const storage = new RuntimeStorage(path);
    storage.saveProject({
      id: projectId,
      name: 'Hearth',
      rootPath: '/repo',
      vcs: 'git',
      createdAt: now,
      updatedAt: now,
    });
    storage.syncWorkspaces(projectId, [
      {
        id: workspaceId,
        projectId,
        path: '/repo',
        branch: 'main',
        head: 'abc123',
        isMainWorktree: true,
        availability: 'available',
      },
    ]);
    storage.saveWorkspaceSessions([
      {
        ...emptyWorkspaceSession(workspaceId),
        tabs: [
          {
            id: 'tab-1',
            kind: 'future-resource',
            title: 'Future',
            status: 'placeholder',
            createdAt: now,
          },
        ],
        activeTabId: 'tab-1',
        tabGroups: [{ ...emptyWorkspaceSession(workspaceId).tabGroups[0]!, tabIds: ['tab-1'], activeTabId: 'tab-1' }],
        sidebar: {
          visible: true,
          width: 360,
          activeTool: 'source-control',
          tabIds: [],
          activeTabId: null,
          sourceControl: {
            viewMode: 'tree',
            historyViewMode: 'list',
            collapsedSections: ['commits', 'branches', 'remotes'],
            collapsedChangeAreas: [],
            sectionHeights: { commits: 280, branches: null, remotes: null },
            targetBranch: null,
            historyFollowComparison: true,
            historyRefFilter: { mode: 'auto' },
            collapsedBranchPaths: [],
          },
        },
        updatedAt: now,
      },
    ]);
    storage.saveApplicationSession({
      schemaVersion: 1,
      currentProjectId: projectId,
      currentWorkspaceId: workspaceId,
      currentView: 'workspace',
      standaloneChatStatus: 'placeholder',
      updatedAt: now,
    });
    storage.saveTerminalAgentRecovery({
      workspaceId,
      tabId: 'terminal-1',
      paneId: 'pane-1',
      agentKind: 'codex',
      providerSessionId: 'session-1',
      cwd: '/repo',
      config: { CODEX_HOME: '/tmp/codex-home' },
      status: 'quit',
      capturedAt: now,
      updatedAt: now,
    });
    storage.close();

    const reopened = new RuntimeStorage(path);
    const reopenedSession = reopened.getWorkspaceSession(workspaceId);
    assert.ok(reopenedSession);
    assert.equal(reopened.listProjects()[0]?.workspaces[0]?.branch, 'main');
    assert.equal(reopenedSession.tabs[0]?.kind, 'future-resource');
    assert.equal(reopenedSession.sidebar.sourceControl?.sectionHeights?.commits, 280);
    assert.equal(reopened.listWorkspaceSessions().length, 1);
    assert.equal(reopened.getApplicationSession()?.currentWorkspaceId, workspaceId);
    assert.equal(reopened.getTerminalAgentRecovery(workspaceId, 'terminal-1', 'pane-1')?.providerSessionId, 'session-1');
    reopened.deleteTerminalAgentRecovery(workspaceId, 'terminal-1');
    assert.equal(reopened.getTerminalAgentRecovery(workspaceId, 'terminal-1', 'pane-1'), undefined);
    reopened.close();
  } finally {
    rmSync(directory, { recursive: true, force: true });
  }
});

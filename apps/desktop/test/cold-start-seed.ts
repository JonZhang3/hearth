// Synthetic histories only; never reads the user's Hearth database or Provider accounts.
import { mkdirSync, writeFileSync, utimesSync } from 'node:fs';
import { createHash, randomUUID } from 'node:crypto';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { RuntimeStorage } from '../../../packages/runtime/src/storage.ts';
import { createApplicationSession, createWorkspaceSession } from '@hearth/core';
import {
  ProviderInstanceConfigSchema,
  ProviderApplicationSettingsSchema,
  ChatThreadSchema,
  ProjectIdSchema,
  WorkspaceIdSchema,
} from '@hearth/contracts';

const root = process.argv[2]!;
const databasePath = join(root, 'runtime', 'hearth.sqlite3');
const storage = new RuntimeStorage(databasePath);
if (process.env.HEARTH_TEST_STARTUP_MAINTENANCE === '1') {
  for (const kind of ['codex', 'claude', 'opencode', 'pi'])
    storage.insertProviderIfMissing(
      ProviderInstanceConfigSchema.parse({
        instanceId: kind,
        kind,
        displayName: kind,
        enabled: false,
        binaryPath: kind,
      }),
    );
  storage.saveProviderApplicationSettings(
    ProviderApplicationSettingsSchema.parse({
      checkForUpdates: false,
      agentStatusHooksEnabled: false,
    }),
  );
}
const now = new Date().toISOString();
const projectId = ProjectIdSchema.parse('startup-project');
const workspaceId = WorkspaceIdSchema.parse('startup-workspace');
const workspacePath = join(root, 'workspace');
mkdirSync(workspacePath, { recursive: true });
storage.saveProject({
  id: projectId,
  name: 'Startup fixture',
  rootPath: workspacePath,
  vcs: 'none',
  createdAt: now,
  updatedAt: now,
});
storage.syncWorkspaces(projectId, [
  {
    id: workspaceId,
    projectId,
    path: workspacePath,
    branch: null,
    head: null,
    isMainWorktree: true,
    availability: 'available',
  },
]);
for (let index = 0; index <= 200; index++) {
  storage.createChatThread(
    ChatThreadSchema.parse({
      id: `startup-thread-${index}`,
      workspaceId,
      title: `History ${index}`,
      providerInstanceId: null,
      modelId: null,
      runtimeMode: 'provider-default',
      interactionMode: 'default',
      status: 'idle',
      activeTurnId: null,
      messageCount: index === 0 ? 1 : 100,
      draft: '',
      configurationLocked: false,
      createdAt: now,
      updatedAt: now,
    }),
  );
}
const session = createWorkspaceSession(workspaceId);
const tab = {
  id: 'startup-tab',
  kind: 'chat' as const,
  status: 'ready' as const,
  threadId: 'startup-thread-0',
  title: 'Restored Chat',
  workspaceId,
  createdAt: now,
};
storage.saveWorkspaceSessions([
  {
    ...session,
    tabs: [tab] as never,
    activeTabId: tab.id,
    tabGroups: session.tabGroups.map((group) => ({
      ...group,
      tabIds: [tab.id],
      activeTabId: tab.id,
    })),
  },
]);
storage.saveApplicationSession({
  ...createApplicationSession(),
  currentProjectId: projectId,
  currentWorkspaceId: workspaceId,
});
storage.close();
const database = new DatabaseSync(databasePath);
const insert = database.prepare('INSERT INTO chat_messages VALUES (?, ?, ?, ?, ?)');
database.exec('BEGIN');
for (let thread = 0; thread <= 200; thread++) {
  const count = thread === 0 ? 1 : 100;
  for (let ordinal = 0; ordinal < count; ordinal++) {
    const id = `message-${thread}-${ordinal}`;
    const threadId = `startup-thread-${thread}`;
    insert.run(
      id,
      threadId,
      JSON.stringify({
        id,
        threadId,
        ordinal,
        role: 'assistant',
        stream: 'assistant',
        content: thread === 0 ? 'Restored history is ready.' : 'Synthetic history. '.repeat(220),
        status: 'done',
        createdAt: now,
        updatedAt: now,
      }),
      now,
      now,
    );
  }
}
database.exec('COMMIT');
database.close();
const orphanDirectory = join(
  root,
  'runtime',
  'chat-attachments',
  createHash('sha256').update('removed-thread').digest('hex'),
);
mkdirSync(orphanDirectory, { recursive: true });
const old = new Date(Date.now() - 2 * 86_400_000);
for (let index = 0; index < 1_000; index++) {
  const file = join(orphanDirectory, randomUUID());
  writeFileSync(file, 'expired attachment');
  utimesSync(file, old, old);
}

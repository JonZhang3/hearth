import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { flushSync } from 'react-dom';
import { TooltipProvider } from '@hearth/ui/components/tooltip';
import { Toaster, toast } from '@hearth/ui/components/sonner';
import { initializeI18n } from '../src/renderer/i18n';
import {
  SshSettings,
  SshAuthenticationDialog,
} from '../src/renderer/features/settings/ssh-settings';
import type { SshConnectionEvent, SshTarget } from '@hearth/contracts';
import { ArchivedChatSchema, ProjectWithWorkspacesSchema } from '@hearth/contracts';
import { createApplicationSession } from '@hearth/core';
import { useAppStore } from '../src/renderer/store/app-store';
import { useSshWorkspaceState } from '../src/renderer/store/ssh-workspace-state';
import { ProjectSshDialog } from '../src/renderer/features/projects/project-ssh-dialog';
import { SidebarProvider } from '@hearth/ui/components/sidebar';
import { WorkspaceSidebar } from '../src/renderer/features/shell/workspace-sidebar';
import { ArchivedChatsSettings } from '../src/renderer/features/settings/archived-chats-settings';

const listeners = new Set<(event: SshConnectionEvent) => void>();
const profile = {
  id: 'host',
  label: 'Build host',
  source: 'manual',
  host: 'build.example.test',
  username: 'developer',
  port: 22,
  createdAt: new Date().toISOString(),
  updatedAt: new Date().toISOString(),
} as SshTarget;
const answers: unknown[] = [];
const pendingAnswers = new Map<string, (accepted: boolean) => void>();
function authenticateHost(connectionProfileId: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const prompt = {
      id: crypto.randomUUID(),
      generation: crypto.randomUUID(),
      connectionProfileId,
      kind: 'host-key' as const,
      message: 'Explicit host fingerprint',
      fingerprint: 'SHA256:explicit-host',
    };
    pendingAnswers.set(prompt.id, (accepted) => {
      if (accepted) resolve();
      else reject(new Error('Authentication cancelled'));
    });
    for (const listener of listeners) listener({ type: 'ssh.prompt', prompt });
  });
}
Object.defineProperty(window, 'hearth', {
  configurable: true,
  value: {
    getPlatform: () => 'darwin',
    getSidebarState: async () => ({ projectOrder: [], workspaceOrders: {}, pins: [] }),
    onSidebarChanged: () => () => {},
    onAgentNavigation: () => () => {},
    lifecycle: { onRuntimeRestart: () => () => {} },
    sshTargets: {
      passwordlessAuthorizations: async () => [],
      list: async () => [profile],
      connections: async () => [],
      prompts: async () => [],
      onConnectionEvent: (listener: (event: SshConnectionEvent) => void) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      },
      connect: async (id: string) => {
        await authenticateHost(id);
        return { connectionProfileId: id, generation: crypto.randomUUID(), status: 'connected' };
      },
      answer: async (input: { id: string; accepted: boolean }) => {
        answers.push(input);
        for (const listener of listeners) listener({ type: 'ssh.prompt.closed', id: input.id });
        pendingAnswers.get(input.id)?.(input.accepted);
        pendingAnswers.delete(input.id);
      },
    },
  },
});
const wait = (ms = 40) => new Promise((resolve) => setTimeout(resolve, ms));
const assert = (condition: unknown, message: string) => {
  if (!condition) throw new Error(message);
};
const click = (label: string) => {
  const button = [...document.querySelectorAll('button')].find(
    (button) => button.textContent?.trim() === label,
  );
  assert(button, `Missing button: ${label}`);
  button!.click();
};
async function run() {
  await initializeI18n(['zh-CN']);
  document.documentElement.style.setProperty('--ui-font-size', '14px');
  document.documentElement.style.setProperty('--code-font-size', '14px');
  const project = ProjectWithWorkspacesSchema.parse({
    project: {
      id: 'ssh-ui-project',
      name: 'SSH UI',
      rootPath: '/workspace',
      vcs: 'git',
      createdAt: profile.createdAt,
      updatedAt: profile.updatedAt,
    },
    workspaces: [
      {
        id: 'local-ui',
        projectId: 'ssh-ui-project',
        path: '/local',
        branch: 'main',
        head: null,
        isMainWorktree: true,
        availability: 'available',
      },
      {
        id: 'remote-ui',
        projectId: 'ssh-ui-project',
        bindingId: 'remote-ui-binding',
        path: '/remote',
        branch: 'main',
        head: null,
        isMainWorktree: true,
        availability: 'available',
      },
    ],
    hostBindings: [
      {
        id: 'local:ssh-ui-project',
        projectId: 'ssh-ui-project',
        host: { kind: 'local' },
        rootPath: '/workspace',
        workRootPath: null,
        vcs: 'git',
        state: 'ready',
        pathFlavor: 'posix',
        createdAt: profile.createdAt,
        updatedAt: profile.updatedAt,
      },
      {
        id: 'remote-ui-binding',
        projectId: 'ssh-ui-project',
        host: { kind: 'ssh', connectionProfileId: profile.id },
        rootPath: '/remote',
        workRootPath: null,
        vcs: 'git',
        state: 'ready',
        pathFlavor: 'posix',
        createdAt: profile.createdAt,
        updatedAt: profile.updatedAt,
      },
    ],
  });
  const localWorkspace = project.workspaces[0]!;
  const remoteWorkspace = project.workspaces[1]!;
  const application = {
    ...createApplicationSession(),
    currentProjectId: project.project.id,
    currentWorkspaceId: localWorkspace.id,
    currentView: 'workspace' as const,
  };
  useAppStore.setState({ projects: [project], application, selectingWorkspaceId: undefined });
  const root = createRoot(document.getElementById('root')!);
  flushSync(() =>
    root.render(
      <TooltipProvider>
        <SshSettings />
        <SshAuthenticationDialog />
        <Toaster />
      </TooltipProvider>,
    ),
  );
  await wait();
  assert(document.body.textContent?.includes('Build host'), 'SSH host list did not load.');
  for (const label of ['连接', '端口转发', '主机智能体与账号', '编辑主机', '移除']) {
    const action = document.querySelector(`button[aria-label="${label}"]`);
    assert(
      action?.querySelector('svg') && !action.textContent?.trim(),
      `Missing icon action: ${label}`,
    );
  }
  click('添加主机');
  await wait();
  assert(
    document.querySelector('input#ssh-host') && document.querySelector('input#ssh-username'),
    'SSH profile fields are missing.',
  );
  click('取消');
  await wait();
  const prompt = {
    id: crypto.randomUUID(),
    generation: crypto.randomUUID(),
    connectionProfileId: profile.id,
    kind: 'host-key' as const,
    message: 'Build host fingerprint',
    fingerprint: 'SHA256:verified-test-fingerprint',
    algorithm: 'ssh-ed25519',
  };
  for (const listener of listeners) {
    listener({
      type: 'ssh.prompt',
      prompt: { ...prompt, id: 'other-host-prompt', connectionProfileId: 'other-host' },
    });
    listener({ type: 'ssh.prompt', prompt });
  }
  await wait();
  assert(!document.querySelector('[role="dialog"]'), 'Local Workspace showed an SSH prompt.');
  useAppStore.setState({ selectingWorkspaceId: remoteWorkspace.id });
  await wait();
  assert(
    document.body.textContent?.includes(prompt.fingerprint),
    'Selected host was blocked by another queued host.',
  );
  useAppStore.setState({ selectingWorkspaceId: localWorkspace.id });
  await wait();
  assert(
    !document.querySelector('[role="dialog"]'),
    'Selecting a local Workspace kept the SSH prompt open.',
  );
  useAppStore.setState({
    selectingWorkspaceId: undefined,
    application: { ...application, currentWorkspaceId: remoteWorkspace.id },
  });
  await wait();
  assert(
    document.body.textContent?.includes(prompt.fingerprint),
    'Pending prompt was lost during Workspace switches.',
  );
  useAppStore.setState({ application: { ...application, currentView: 'standalone-chat' } });
  await wait();
  assert(!document.querySelector('[role="dialog"]'), 'Standalone Chat showed an SSH prompt.');
  useAppStore.setState({ application: { ...application, currentWorkspaceId: remoteWorkspace.id } });
  await wait();
  assert(
    document.body.textContent?.includes(prompt.fingerprint),
    'SSH host fingerprint is missing.',
  );
  assert(!document.querySelector('input#ssh-secret'), 'Host trust must not request a password.');
  console.log('SSH_SETTINGS_UI: READY');
  Object.assign(window, {
    setSshHostConnected: async (connected: boolean) => {
      for (const listener of listeners)
        listener({
          type: 'ssh.connection',
          state: {
            connectionProfileId: profile.id,
            generation: crypto.randomUUID(),
            status: connected ? 'connected' : 'disconnected',
          },
        });
      await wait();
    },
    verifySshSettings: async () => {
      click('取消');
      await wait();
      assert(
        answers.length === 1 && !(answers[0] as { accepted: boolean }).accepted,
        'Trust cancellation did not reach its generation owner.',
      );
      useAppStore.setState({ application });
      const passwordPrompt = {
        id: crypto.randomUUID(),
        generation: crypto.randomUUID(),
        connectionProfileId: profile.id,
        kind: 'password' as const,
        message: 'SSH password for developer@build.example.test',
      };
      for (const listener of listeners) listener({ type: 'ssh.prompt', prompt: passwordPrompt });
      await wait();
      assert(
        !document.querySelector('input#ssh-secret'),
        'Background password prompt interrupted the local Workspace.',
      );
      useAppStore.setState({
        application: { ...application, currentWorkspaceId: remoteWorkspace.id },
      });
      await wait();
      assert(
        document.querySelector('input#ssh-secret'),
        'Selected remote Workspace did not show its password prompt.',
      );
      useAppStore.setState({ application });
      await wait();
      assert(
        !document.querySelector('[role="dialog"]') && answers.length === 1,
        'Hiding the password prompt answered or cancelled the host request.',
      );
      useAppStore.setState({
        application: { ...application, currentWorkspaceId: remoteWorkspace.id },
      });
      await wait();
      click('取消');
      await wait();
      useAppStore.setState({ application });
      document.querySelector<HTMLButtonElement>('button[aria-label="连接"]')!.click();
      await wait();
      assert(
        document.body.textContent?.includes('SHA256:explicit-host'),
        'Explicit connection did not show authentication from a local Workspace.',
      );
      click('取消');
      await wait();
      assert(
        Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
        'Cancelled connection kept its authentication permission.',
      );

      // Host B has no Workspace yet; Host A remains selected throughout the binding operation.
      const hostAProject = {
        ...project,
        hostBindings: project.hostBindings!.map((binding) => ({
          ...binding,
          host: { kind: 'ssh' as const, connectionProfileId: 'other-host' as typeof profile.id },
        })),
      };
      useAppStore.setState({
        projects: [hostAProject],
        application: { ...application, currentWorkspaceId: remoteWorkspace.id },
      });
      for (const listener of listeners)
        listener({ type: 'ssh.prompt.closed', id: 'other-host-prompt' });
      Object.assign(window.hearth, {
        bindProjectHost: async (input: { connectionProfileId: string }) => {
          await authenticateHost(input.connectionProfileId);
          return project;
        },
      });
      const bindingContainer = document.createElement('div');
      document.body.append(bindingContainer);
      const bindingRoot = createRoot(bindingContainer);
      let bound = false;
      flushSync(() =>
        bindingRoot.render(
          <TooltipProvider>
            <ProjectSshDialog
              project={hostAProject}
              onClose={() => bindingRoot.unmount()}
              onSaved={() => {
                bound = true;
              }}
            />
          </TooltipProvider>,
        ),
      );
      await wait();
      const path = document.querySelector<HTMLInputElement>('#ssh-repo-path')!;
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!.call(
        path,
        '/remote',
      );
      path.dispatchEvent(new Event('input', { bubbles: true }));
      await wait();
      path.closest('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
      await wait();
      assert(
        document.body.textContent?.includes('SHA256:explicit-host'),
        'New host binding could not present host trust while another remote host was selected.',
      );
      click('信任主机');
      await wait();
      assert(
        bound && useAppStore.getState().application?.currentWorkspaceId === remoteWorkspace.id,
        'Binding did not complete while preserving the selected Workspace.',
      );
      assert(
        Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
        'Completed binding kept its authentication permission.',
      );
      bindingContainer.remove();
      // Archive aggregation may authenticate multiple hosts while the selected Workspace is local.
      const archiveProject = {
        ...project,
        hostBindings: [
          ...project.hostBindings,
          ...hostAProject.hostBindings.map((binding) => ({ ...binding, id: 'other-binding' })),
        ],
      };
      useAppStore.setState({ projects: [archiveProject], application });
      const archive = (workspaceId: string) =>
        ArchivedChatSchema.parse({
          projectId: project.project.id,
          projectName: project.project.name,
          workspaceName: workspaceId,
          providerName: 'Test agent',
          providerKind: null,
          thread: {
            id: `archived-${workspaceId}`,
            workspaceId,
            title: `Archive ${workspaceId}`,
            archivedAt: profile.createdAt,
            providerInstanceId: null,
            modelId: null,
            runtimeMode: 'provider-default',
            interactionMode: 'default',
            messageCount: 0,
            configurationLocked: false,
            status: 'idle',
            activeTurnId: null,
            draft: '',
            createdAt: profile.createdAt,
            updatedAt: profile.updatedAt,
          },
        });
      let archiveRows = [archive(localWorkspace.id), archive(remoteWorkspace.id)];
      let authenticateList = true;
      let rejectList = false;
      let partialList = false;
      Object.assign(window.hearth, {
        chat: {
          listArchived: async () => {
            if (authenticateList) {
              await authenticateHost(profile.id);
              await authenticateHost('other-host');
            }
            if (rejectList) throw new Error('Archive host unavailable');
            if (partialList)
              return {
                items: archiveRows.filter((row) => row.thread.workspaceId === localWorkspace.id),
                failures: [
                  {
                    connectionProfileId: profile.id,
                    code: 'SSH_CONNECTION_LOST',
                    message: 'Archive host unavailable',
                  },
                ],
              };
            return { items: archiveRows, failures: [] };
          },
          manage: async ({ threadId }: { threadId: string }) => {
            if (threadId === `archived-${localWorkspace.id}`) {
              assert(
                Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
                'Local restoration requested SSH authentication.',
              );
              archiveRows = archiveRows.filter((row) => row.thread.id !== threadId);
              return {};
            }
            assert(
              Object.keys(useSshWorkspaceState.getState().authenticationHosts).join() ===
                profile.id,
              'Restore granted authentication to unrelated hosts.',
            );
            await authenticateHost(profile.id);
            archiveRows = archiveRows.filter((row) => row.thread.id !== threadId);
            return {};
          },
          deleteArchived: async ({ threadIds }: { threadIds: string[] }) => {
            assert(
              Object.keys(useSshWorkspaceState.getState().authenticationHosts).join() ===
                profile.id,
              'Delete granted authentication to unrelated hosts.',
            );
            await authenticateHost(profile.id);
            archiveRows = archiveRows.filter((row) => !threadIds.includes(row.thread.id));
            return { failures: [], deletedThreadIds: threadIds };
          },
        },
      });
      const archiveContainer = document.createElement('div');
      document.body.append(archiveContainer);
      const archiveRoot = createRoot(archiveContainer);
      flushSync(() => archiveRoot.render(<ArchivedChatsSettings />));
      await wait();
      assert(
        document.body.textContent?.includes('SHA256:explicit-host'),
        'Archive loading could not authenticate from a local Workspace.',
      );
      click('信任主机');
      await wait();
      assert(
        document.body.textContent?.includes('SHA256:explicit-host'),
        'Archive loading could not authenticate its second host.',
      );
      click('信任主机');
      await wait();
      assert(
        archiveContainer.textContent?.includes(`Archive ${localWorkspace.id}`) &&
          archiveContainer.textContent?.includes(`Archive ${remoteWorkspace.id}`),
        'Successful authentication lost local or remote archive rows.',
      );
      authenticateList = false;
      partialList = true;
      flushSync(() => archiveRoot.unmount());
      const partialRoot = createRoot(archiveContainer);
      flushSync(() => partialRoot.render(<ArchivedChatsSettings />));
      await wait();
      assert(
        archiveContainer
          .querySelector('[role="alert"]')
          ?.textContent?.includes('Archive host unavailable'),
        'Partial archives did not identify the failed host.',
      );
      const deleteAll = () =>
        [...archiveContainer.querySelectorAll('button')].find(
          (button) => button.textContent?.trim() === '全部删除',
        )!;
      assert(deleteAll().disabled, 'Partial archives allowed deleting all.');
      const localRow = [...archiveContainer.querySelectorAll('li')].find((row) =>
        row.textContent?.includes(`Archive ${localWorkspace.id}`),
      )!;
      [...localRow.querySelectorAll('button')]
        .find((button) => button.textContent?.trim() === '取消归档')!
        .click();
      await wait();
      assert(
        !archiveContainer.textContent?.includes(`Archive ${localWorkspace.id}`),
        'An offline host blocked restoring a local archive.',
      );
      assert(
        !archiveContainer.textContent?.includes('暂无已归档聊天'),
        'Partial empty archives were presented as complete.',
      );
      partialList = false;
      archiveContainer.querySelector<HTMLButtonElement>('[role="alert"] button')!.click();
      await wait();
      assert(
        !archiveContainer.querySelector('[role="alert"]') && !deleteAll().disabled,
        'Recovery did not clear the incomplete state.',
      );
      const remoteRow = () =>
        [...archiveContainer.querySelectorAll('li')].find((row) =>
          row.textContent?.includes(`Archive ${remoteWorkspace.id}`),
        )!;
      [...remoteRow().querySelectorAll('button')]
        .find((button) => button.textContent?.trim() === '取消归档')!
        .click();
      await wait();
      click('信任主机');
      await wait();
      assert(!remoteRow(), 'Remote archive was not restored.');
      assert(
        Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
        'Restored archive retained authentication permission.',
      );
      archiveRows = [...archiveRows, archive(remoteWorkspace.id)];
      rejectList = true;
      flushSync(() => partialRoot.unmount());
      const retryRoot = createRoot(archiveContainer);
      flushSync(() => retryRoot.render(<ArchivedChatsSettings />));
      await wait();
      assert(
        archiveContainer
          .querySelector('[role="alert"]')
          ?.textContent?.includes('Archive host unavailable'),
        'Archive failure was silently converted into an incomplete result.',
      );
      assert(
        Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
        'Failed archive request retained authentication permission.',
      );
      rejectList = false;
      archiveContainer.querySelector<HTMLButtonElement>('[role="alert"] button')!.click();
      await wait();
      remoteRow().querySelector<HTMLButtonElement>('button')!.click();
      await wait();
      document
        .querySelector<HTMLButtonElement>('[role="alertdialog"] [data-slot="alert-dialog-action"]')!
        .click();
      await wait();
      click('信任主机');
      await wait();
      assert(!remoteRow(), 'Remote archive was not deleted.');
      assert(
        Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0 &&
          useAppStore.getState().application?.currentWorkspaceId === localWorkspace.id,
        'Archive actions leaked permissions or changed the selected Workspace.',
      );
      flushSync(() => retryRoot.unmount());
      archiveRows = [archive(localWorkspace.id)];
      Object.assign(window.hearth.chat, {
        deleteArchived: async ({ threadIds }: { threadIds: string[] }) => ({
          deleted: [],
          failures: threadIds.map((threadId) => ({
            threadId,
            message: 'Archive deletion rejected',
          })),
        }),
        manage: async () => {
          throw new Error('Archive restoration rejected');
        },
      });
      const actionRoot = createRoot(archiveContainer);
      flushSync(() => actionRoot.render(<ArchivedChatsSettings />));
      await wait();
      const deleteLocal = async () => {
        archiveContainer.querySelector<HTMLButtonElement>('button[aria-label="删除"]')!.click();
        await wait();
        document
          .querySelector<HTMLButtonElement>(
            '[role="alertdialog"] [data-slot="alert-dialog-action"]',
          )!
          .click();
        await wait();
      };
      const errorToast = (message: string) =>
        [...document.querySelectorAll('[data-sonner-toast][data-type="error"]')].some((element) =>
          element.textContent?.includes(message),
        );
      await deleteLocal();
      assert(
        errorToast('Archive deletion rejected') && errorToast('有 1 条聊天未能删除'),
        'Refreshing after partial deletion cleared the failure toast.',
      );
      assert(
        !archiveContainer.querySelector('[role="alert"]') &&
          archiveContainer.textContent?.includes(`Archive ${localWorkspace.id}`),
        'A failed deletion polluted loading status or removed the retained archive.',
      );
      Object.assign(window.hearth.chat, {
        deleteArchived: async () => {
          throw new Error('Archive deletion request failed');
        },
      });
      await deleteLocal();
      assert(
        errorToast('Archive deletion request failed'),
        'Rejected deletion did not show an error toast.',
      );
      [...archiveContainer.querySelectorAll('button')]
        .find((button) => button.textContent?.trim() === '取消归档')!
        .click();
      await wait();
      assert(
        errorToast('Archive restoration rejected') &&
          !archiveContainer.querySelector('[role="alert"]'),
        'Rejected restoration did not use an error toast.',
      );
      toast.dismiss();
      flushSync(() => actionRoot.unmount());
      archiveContainer.remove();
      console.log('SSH_ARCHIVE_AUTH_UI: PASS');
      const creationCalls: string[] = [];
      const checkCreationHost = async (stage: string, bindingId?: string) => {
        if (!bindingId) {
          assert(
            Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
            'Local creation granted SSH authentication.',
          );
          return;
        }
        assert(bindingId === 'remote-ui-binding', 'Wrong creation binding.');
        assert(
          Object.keys(useSshWorkspaceState.getState().authenticationHosts).join() === profile.id,
          'Remote creation could not authenticate its target host.',
        );
        creationCalls.push(stage);
        await authenticateHost(profile.id);
      };
      Object.assign(window.hearth, {
        getWorkspaceCreateOptions: async (_projectId: string, bindingId?: string) => {
          await checkCreationHost('options', bindingId);
          return { references: [], suggestedName: 'feature-test', defaultBaseRef: 'main' };
        },
        searchWorkspaceReferences: async ({
          bindingId,
          cursor,
        }: {
          bindingId?: string;
          cursor: string | null;
        }) => {
          await checkCreationHost(cursor ? 'page' : 'search', bindingId);
          return { references: [], nextCursor: bindingId && !cursor ? 'next' : null };
        },
        createWorkspace: async ({ bindingId }: { bindingId?: string }) => {
          await checkCreationHost('create', bindingId);
          throw new Error('Creation rejected for verification');
        },
        agentNavigation: {
          snapshot: async () => {
            throw new Error('Fixture has no agents');
          },
        },
      });
      const sidebarContainer = document.createElement('div');
      document.body.append(sidebarContainer);
      const sidebarRoot = createRoot(sidebarContainer);
      flushSync(() =>
        sidebarRoot.render(
          <TooltipProvider>
            <SidebarProvider>
              <WorkspaceSidebar
                isMac
                projects={[project]}
                application={application}
                onOpenSearch={() => {}}
                onAddProject={() => {}}
                onSelectWorkspace={() => {}}
                onSelectChat={() => {}}
                onShowStandaloneChat={() => {}}
                onOpenSettings={() => {}}
              />
            </SidebarProvider>
          </TooltipProvider>,
        ),
      );
      await wait();
      let detachedId: string | undefined;
      Object.assign(window.hearth, {
        inspectWorkspaceDetach: async (workspaceId: string) => ({
          workspaceId,
          path: '/remote',
          branch: 'main',
          defaultBaseRef: null,
          mergeStatus: 'unknown',
          blockers: [],
        }),
        detachWorkspace: async (workspaceId: string) => {
          detachedId = workspaceId;
          return {
            projects: [{ ...project, workspaces: [localWorkspace] }],
            deletedBranch: null,
            preservedBranch: null,
          };
        },
      });
      const detachRemoteRow = [...sidebarContainer.querySelectorAll<HTMLButtonElement>('button')]
        .filter(
          (button) => button.textContent?.includes('main') && button.textContent?.includes('主要'),
        )
        .at(-1)!;
      assert(detachRemoteRow, 'Remote main workspace missing');
      detachRemoteRow.dispatchEvent(
        new MouseEvent('contextmenu', { bubbles: true, clientX: 300, clientY: 300 }),
      );
      await wait();
      const detachItem = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find(
        (item) => item.textContent?.trim() === '解绑工作区',
      )!;
      assert(
        detachItem && !detachItem.hasAttribute('data-disabled'),
        'Remote main workspace cannot be unlinked',
      );
      detachItem.click();
      await wait();
      const detachDialog = document.querySelector('[role="alertdialog"]')!;
      assert(
        detachDialog?.textContent?.includes('服务器上的文件、分支和聊天记录都会保留'),
        'Unlink explanation missing',
      );
      assert(!detachDialog.textContent?.includes('删除本地分支'), 'Unlink offered branch deletion');
      [...detachDialog.querySelectorAll<HTMLButtonElement>('button')]
        .find((button) => button.textContent?.trim() === '解绑工作区')!
        .click();
      await wait();
      assert(detachedId === remoteWorkspace.id, 'Unlink targeted the wrong workspace');
      assert(
        useAppStore.getState().projects[0]?.workspaces.length === 1,
        'Sidebar store did not remove the remote workspace',
      );
      assert(
        document.querySelector('[data-sonner-toast]')?.textContent?.includes('已解绑'),
        'Unlink success feedback missing',
      );
      useAppStore.setState({ projects: [project], application });
      toast.dismiss();
      console.log('SSH_WORKSPACE_DETACH_UI: PASS');
      const creationButton = sidebarContainer.querySelector<HTMLButtonElement>(
        'button[aria-label="创建 Workspace"]',
      );
      assert(creationButton, 'No creation button: ' + sidebarContainer.textContent);
      creationButton.click();
      await wait(300);
      const creationDialog = document.querySelector('[role="dialog"]')!;
      const hostSelector = creationDialog.querySelector<HTMLButtonElement>(
        '[aria-haspopup="listbox"]',
      );
      assert(hostSelector, 'No creation host selector: ' + creationDialog.textContent);
      hostSelector.click();
      await wait();
      [...document.querySelectorAll<HTMLElement>('[role="option"]')]
        .find((option) => option.textContent?.includes('/remote'))!
        .click();
      await wait();
      assert(
        document.body.textContent?.includes('SHA256:explicit-host'),
        'Creation options hid authentication.',
      );
      click('信任主机');
      await wait(350);
      click('信任主机');
      await wait();
      click('加载更多');
      await wait();
      click('信任主机');
      await wait();
      const form = document.querySelector<HTMLFormElement>('[role="dialog"] form')!;
      form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
      await wait();
      click('信任主机');
      await wait();
      assert(
        creationCalls.join() === 'options,search,page,create',
        'Creation did not authenticate every stage.',
      );
      assert(
        document.body.textContent?.includes('Creation rejected for verification'),
        'Creation failure was lost.',
      );
      assert(
        Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
        'Failed creation retained authentication permission.',
      );
      assert(
        useAppStore.getState().application?.currentWorkspaceId === localWorkspace.id,
        'Creation changed the selected Workspace before completion.',
      );
      flushSync(() => sidebarRoot.unmount());
      sidebarContainer.remove();
      console.log('SSH_WORKTREE_AUTH_UI: PASS');

      // A failed configuration keeps the saved profile ID for the next attempt.
      let additions = 0;
      let keyAttempt = 0;
      const keyHost = { ...profile, id: 'key-host' as SshTarget['id'], label: 'Key host' };
      Object.assign(window.hearth.sshTargets, {
        add: async () => {
          additions++;
          return keyHost;
        },
        update: async () => keyHost,
        startPasswordless: async () => {
          const operationId = crypto.randomUUID();
          const record = {
            id: crypto.randomUUID(),
            operationId,
            connectionProfileId: keyHost.id,
            host: keyHost.host,
            port: 22,
            username: keyHost.username,
            enabled: false,
            status: 'configuring' as const,
            phase: 'authentication' as const,
            remoteMayContainKey: false,
          };
          for (const listener of listeners)
            listener({ type: 'ssh.passwordless', authorizations: [record] });
          void authenticateHost(keyHost.id).then(() => {
            keyAttempt++;
            for (const listener of listeners)
              listener({
                type: 'ssh.passwordless',
                operationId,
                authorizations: [
                  {
                    ...record,
                    enabled: keyAttempt > 1,
                    status: keyAttempt === 1 ? 'failed' : 'configured',
                    ...(keyAttempt === 1
                      ? {
                          error: {
                            code: 'SSH_PASSWORDLESS_FAILED',
                            message: 'Dedicated key rejected for verification',
                          },
                        }
                      : {}),
                  },
                ],
              });
          });
          return { operationId };
        },
      });
      click('添加主机');
      await wait();
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')!.set!;
      for (const [id, value] of [
        ['ssh-label', 'Key host'],
        ['ssh-host', 'build.example.test'],
        ['ssh-username', 'developer'],
      ]) {
        const input = document.querySelector('input#' + id)!;
        setter.call(input, value);
        input.dispatchEvent(new Event('input', { bubbles: true }));
      }
      document.getElementById('ssh-passwordless')!.click();
      await wait();
      click('保存');
      await wait();
      assert(
        document.body.textContent?.includes('SHA256:explicit-host'),
        'Key setup did not own its authentication prompt.',
      );
      click('信任主机');
      await wait();
      assert(
        document.body.textContent?.includes('Dedicated key rejected for verification'),
        'Key setup failure was lost.',
      );
      assert(
        Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
        'Key setup failure retained authentication permission.',
      );
      click('保存');
      await wait();
      click('信任主机');
      await wait();
      assert(additions === 1 && keyAttempt === 2, 'Retry duplicated the saved host.');
      assert(
        !document.querySelector('[role="dialog"]'),
        'Successful key setup left the form open.',
      );
      assert(
        Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
        'Key setup completion retained authentication permission.',
      );
      console.log('SSH_PASSWORDLESS_UI: PASS');

      let connectedUpdates = 0;
      Object.assign(window.hearth.sshTargets, {
        update: async () => {
          connectedUpdates++;
          return profile;
        },
        startPasswordless: async ({ id }: { id: string }) => {
          const operationId = crypto.randomUUID();
          setTimeout(() => {
            for (const listener of listeners)
              listener({ type: 'ssh.passwordless', operationId, authorizations: [] });
          }, 10);
          assert(id === profile.id, 'Connected key setup used the wrong host.');
          return { operationId };
        },
      });
      const connectedGeneration = crypto.randomUUID();
      for (const listener of listeners)
        listener({
          type: 'ssh.connection',
          state: {
            connectionProfileId: profile.id,
            generation: connectedGeneration,
            status: 'connected',
          },
        });
      await wait();
      const keyAction = document.querySelector<HTMLButtonElement>(
        'button[aria-label="SSH 免密登录"]',
      )!;
      assert(!keyAction.disabled, 'Connected host cannot configure its key.');
      keyAction.click();
      await wait();
      assert(!document.querySelector('input#ssh-host'), 'Key-only dialog exposed host edits.');
      document.getElementById('ssh-passwordless')!.click();
      await wait();
      click('保存');
      await wait();
      assert(connectedUpdates === 0, 'Key setup edited a connected host.');
      assert(!document.querySelector('[role="dialog"]'), 'Connected key setup did not finish.');

      const action = document.querySelector<HTMLButtonElement>(
        'button[aria-label="主机智能体与账号"]',
      )!;
      await wait(350);
      action.focus();
      assert(document.activeElement === action, 'Host action is not keyboard focusable.');
      action.blur();
      const row = document.getElementById('ssh-host')!;
      assert(
        row.getBoundingClientRect().right <= window.innerWidth,
        'Host actions overflow the viewport.',
      );
      const originalConnect = window.hearth.sshTargets.connect;
      Object.assign(window.hearth.sshTargets, {
        connect: async () => {
          throw new Error('SSH_CONNECTION_FAILED: OpenSSH connection failed.');
        },
      });
      for (const listener of listeners)
        listener({
          type: 'ssh.connection',
          state: {
            connectionProfileId: profile.id,
            generation: crypto.randomUUID(),
            status: 'disconnected',
          },
        });
      await wait();
      document.querySelector<HTMLButtonElement>('button[aria-label="连接"]')!.click();
      await wait();
      assert(
        [...document.querySelectorAll('[data-sonner-toast][data-type="error"]')].some((element) =>
          element.textContent?.includes('OpenSSH connection failed.'),
        ),
        'Connection failure did not show an error toast.',
      );
      assert(
        !document.querySelector('#root [data-slot="alert"]'),
        'Connection failure duplicated its error in the Settings page.',
      );
      assert(
        Object.keys(useSshWorkspaceState.getState().authenticationHosts).length === 0,
        'Connection failure retained authentication permission.',
      );
      Object.assign(window.hearth.sshTargets, { connect: originalConnect });
      toast.dismiss();
      return 'PASS';
    },
  });
}
void run().catch((error: Error) =>
  console.error(`SSH_SETTINGS_UI: FAIL ${error.stack ?? error.message}`),
);

import assert from 'node:assert/strict';
import test from 'node:test';
import { mkdtemp, mkdir, rm, writeFile, readFile, realpath, symlink } from 'node:fs/promises';
import { spawn, execFileSync } from 'node:child_process';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { randomUUID } from 'node:crypto';
import ssh2 from 'ssh2';
import {
  RemoteProjectAddInputSchema,
  ProjectIdSchema,
  SshTargetSchema,
  RuntimeInstanceIdSchema,
  RuntimeRequestSchema,
  ScriptDefinitionSchema,
} from '@hearth/contracts';
import { RuntimeStorage } from './storage.ts';
import { SshTargetManager } from './ssh-target-manager.ts';
import { SshConnectionManager } from './ssh-connection-manager.ts';
import { RemoteRelayInstaller } from './remote-relay-installer.ts';
import { RemoteWorkspaces } from './remote-workspaces.ts';
import { RuntimeEventBus } from './event-bus.ts';
import type { SessionSnapshotStore } from './session-store.ts';

for (const nodeMode of ['existing', 'bundled'] as const)
  test(
    `deploys the relay with ${nodeMode} Node through SSH and exercises worktree, files, Git, and surviving PTY`,
    { timeout: 900_000 },
    async () => {
      const directory = await mkdtemp(join(tmpdir(), 'hearth-ssh-e2e-'));
      const remoteHome = join(directory, 'remote-home');
      const localRoot = join(directory, 'local-checkout');
      const remoteRoot = join(remoteHome, 'checkout');
      await mkdir(remoteRoot, { recursive: true });
      await mkdir(localRoot);
      execFileSync('git', ['init', '-b', 'main', remoteRoot], { stdio: 'ignore' });
      await writeFile(join(remoteRoot, 'marker.txt'), 'remote\n');
      await writeFile(join(localRoot, 'marker.txt'), 'local\n');
      execFileSync('git', ['-C', remoteRoot, 'add', '.']);
      execFileSync(
        'git',
        [
          '-C',
          remoteRoot,
          '-c',
          'user.name=Test',
          '-c',
          'user.email=test@example.test',
          'commit',
          '-m',
          'initial',
        ],
        { stdio: 'ignore' },
      );
      const clients = new Set<import('ssh2').Connection>();
      const children = new Set<ReturnType<typeof spawn>>();
      const diagnostics: string[] = [];
      const setupCommands: string[] = [];
      const server = new ssh2.Server(
        { hostKeys: [ssh2.utils.generateKeyPairSync('ed25519').private] },
        (client) => {
          clients.add(client);
          client.on('error', () => undefined);
          client.once('close', () => clients.delete(client));
          client.on('authentication', (context) => {
            if (context.method === 'password' && context.password === 'test') context.accept();
            else context.reject(['password']);
          });
          client.on('ready', () =>
            client.on('session', (accept) =>
              accept().on('exec', (accept, _reject, info) => {
                const stream = accept();
                stream.on('error', () => undefined);
                if (
                  nodeMode === 'bundled' &&
                  (info.command.includes('command -v node 2>') ||
                    (info.command.includes('-lc') && info.command.includes('command -v node')))
                ) {
                  stream.exit(0);
                  stream.end();
                  return;
                }
                if (info.command.includes('HEARTH_INSTALL_OK')) setupCommands.push(info.command);
                // The emulated host has a private HOME and inherits no Provider credentials.
                const child = spawn('/bin/sh', ['-c', info.command], {
                  cwd: remoteHome,
                  env: {
                    HOME: remoteHome,
                    PATH:
                      nodeMode === 'existing' ? process.env.PATH : '/usr/bin:/bin:/usr/sbin:/sbin',
                    SHELL: '/bin/sh',
                    TMPDIR: directory,
                  },
                });
                children.add(child);
                stream.pipe(child.stdin!);
                child.stdout!.pipe(stream, { end: false });
                child.stderr!.pipe(stream.stderr, { end: false });
                child.stderr!.on('data', (bytes: Buffer) => {
                  diagnostics.push(bytes.toString('utf8'));
                  if (diagnostics.length > 100) diagnostics.shift();
                });
                child.stdin!.on('error', () => undefined);
                child.once('exit', (code) => {
                  children.delete(child);
                  stream.exit(code ?? 1);
                  stream.end();
                });
                stream.once('close', () => child.kill());
              }),
            ),
          );
        },
      );
      await new Promise<void>((resolve, reject) => {
        server.once('error', reject);
        server.listen(0, '127.0.0.1', resolve);
      });
      const address = server.address();
      assert.ok(address && typeof address !== 'string');
      const storage = new RuntimeStorage(join(directory, 'local.sqlite'));
      const projectId = ProjectIdSchema.parse(randomUUID());
      const now = new Date().toISOString();
      storage.saveProject({
        id: projectId,
        name: 'Test',
        rootPath: localRoot,
        vcs: 'git',
        createdAt: now,
        updatedAt: now,
      });
      const target = SshTargetSchema.parse({
        id: randomUUID(),
        label: 'Isolated SSH host',
        source: 'manual',
        host: '127.0.0.1',
        username: 'developer',
        port: address.port,
        identityAgent: 'none',
        createdAt: now,
        updatedAt: now,
      });
      storage.saveSshTarget(target);
      let connections: SshConnectionManager;
      const instanceId = RuntimeInstanceIdSchema.parse(randomUUID());
      const events = new RuntimeEventBus(instanceId);
      events.on(({ event }) => {
        if (event.type === 'ssh.prompt')
          queueMicrotask(() =>
            connections.answer({
              id: event.prompt.id,
              generation: event.prompt.generation,
              accepted: true,
              value: 'test',
            }),
          );
      });
      connections = new SshConnectionManager(
        new SshTargetManager(storage),
        events,
        join(directory, 'known_hosts'),
      );
      const sessions = {
        adoptPersistedWorkspace: () => undefined,
        listDirtyDrafts: () => [],
        forgetWorkspaces: () => undefined,
      } as unknown as SessionSnapshotStore;
      const installer = new RemoteRelayInstaller(
        resolve('apps/desktop/.remote-relay'),
        resolve('.cache/ssh-node-artifacts'),
      );
      let router = new RemoteWorkspaces(
        storage,
        events,
        sessions,
        connections,
        installer,
        instanceId,
      );
      const request = async (method: string, params: unknown, id = randomUUID()) => {
        const result = await router.route(
          RuntimeRequestSchema.parse({ kind: 'request', id, method, params }),
        );
        assert.ok(result);
        return result.result as any;
      };
      try {
        const project = await router.bind({
          projectId,
          connectionProfileId: target.id,
          operationId: randomUUID(),
          source: { kind: 'existing', path: remoteRoot },
        });
        const binding = project.hostBindings!.find((binding) => binding.host.kind === 'ssh')!;
        assert.ok(setupCommands.length > 0);
        assert.equal(setupCommands[0]!.includes('tar -xzf'), nodeMode === 'bundled');
        const createInput = {
          operationId: randomUUID(),
          projectId,
          bindingId: binding.id,
          baseRef: 'main',
          name: 'SSH test',
          branchName: 'ssh-test',
        };
        const created = await request('workspace.create', createInput);
        const replayed = await request('workspace.create', createInput);
        assert.equal(replayed.workspace.id, created.workspace.id);
        assert.equal(created.workspace.projectId, projectId);
        assert.equal(created.workspace.bindingId, binding.id);
        const workspaceId = created.workspace.id;
        const initialSession = await request('workspaceSession.get', { workspaceId });
        const definition = ScriptDefinitionSchema.parse({
          id: randomUUID(),
          projectId,
          name: 'SSH command',
          command: 'printf "command ran\\n" > command-marker.txt',
          createdAt: now,
          updatedAt: now,
        });
        storage.saveScript(definition);
        const script = await request('script.run', {
          scriptId: definition.id,
          workspaceId,
          targetGroupId: initialSession.focusedGroupId,
        });
        assert.equal(script.run.scriptId, definition.id);
        assert.equal(script.run.projectId, projectId);
        const scriptTerminal = await request('terminal.create', {
          workspaceId,
          tabId: script.run.tabId,
          paneId: script.run.paneId,
          target: { kind: 'local' },
          cwd: { kind: 'workspace' },
          cols: 80,
          rows: 24,
        });
        const commandMarker = join(created.workspace.path, 'command-marker.txt');
        const deadline = Date.now() + 15_000;
        let commandOutput = '';
        while (Date.now() < deadline) {
          try {
            commandOutput = await readFile(commandMarker, 'utf8');
          } catch {
            /* The shell has not submitted the command yet. */
          }
          if (commandOutput === 'command ran\n') break;
          await new Promise((resolve) => setTimeout(resolve, 100));
        }
        assert.equal(commandOutput, 'command ran\n');
        assert.equal(storage.getScript(definition.id)?.projectId, projectId);
        await request('terminal.close', {
          sessionId: scriptTerminal.session.id,
          confirmedRunningProcess: true,
          deleteHistory: false,
        });
        await rm(commandMarker);
        const chat = await request('chat.tab.create', {
          workspaceId,
          tabId: 'ssh-upload-chat',
          targetGroupId: initialSession.tabGroups[0].id,
        });
        const freshStorage = new RuntimeStorage(':memory:');
        freshStorage.saveProject(storage.getProject(projectId)!);
        freshStorage.saveSshTarget(target);
        const freshInstanceId = RuntimeInstanceIdSchema.parse(randomUUID());
        const freshEvents = new RuntimeEventBus(freshInstanceId);
        const freshRouter = new RemoteWorkspaces(
          freshStorage,
          freshEvents,
          sessions,
          connections,
          installer,
          freshInstanceId,
        );
        try {
          await freshRouter.bind({
            projectId,
            connectionProfileId: target.id,
            operationId: randomUUID(),
            source: { kind: 'existing', path: remoteRoot },
          });
          const restored = await freshRouter.route(
            RuntimeRequestSchema.parse({
              kind: 'request',
              id: randomUUID(),
              method: 'workspaceSession.get',
              params: { workspaceId },
            }),
          );
          assert.ok(restored);
          const history = await freshRouter.route(
            RuntimeRequestSchema.parse({
              kind: 'request',
              id: randomUUID(),
              method: 'workspaceSession.agentHistory',
              params: { workspaceId },
            }),
          );
          assert.ok(history);
          assert.equal(
            (history.result as any).runtimeInstanceId,
            freshEvents.watermark().runtimeInstanceId,
          );
          assert.ok((history.result as any).sequence <= freshEvents.watermark().sequence);
          const fetched = await freshRouter.route(
            RuntimeRequestSchema.parse({
              kind: 'request',
              id: randomUUID(),
              method: 'chat.thread.get',
              params: { threadId: chat.snapshot.thread.id },
            }),
          );
          assert.ok(fetched);
          assert.equal((fetched.result as any).thread.id, chat.snapshot.thread.id);
        } finally {
          freshRouter.close();
          freshEvents.close();
          freshStorage.close();
        }
        const selectedPath = join(localRoot, 'selected.bin');
        await writeFile(selectedPath, Buffer.alloc(600_000, 0x71));
        const imported = await request('chat.attachments.import', {
          threadId: chat.snapshot.thread.id,
          paths: [selectedPath],
          imageCapacity: 0,
        });
        assert.equal(imported.files[0].name, 'selected.bin');
        assert.equal(imported.files[0].sizeBytes, 600_000);
        assert.equal(imported.images.length, 0);
        // Seed a non-empty persisted conversation; this fixture has no authenticated Provider.
        const hostStorage = new RuntimeStorage(
          join(remoteHome, '.hearth', 'remote', 'runtime.sqlite'),
        );
        try {
          hostStorage.saveChatThread({
            ...hostStorage.getChatThread(chat.snapshot.thread.id)!,
            messageCount: 1,
          });
        } finally {
          hostStorage.close();
        }
        await request('chat.manage', { action: 'archive', threadId: chat.snapshot.thread.id });
        const archiveStorage = new RuntimeStorage(':memory:');
        archiveStorage.saveProject(storage.getProject(projectId)!);
        archiveStorage.saveSshTarget(target);
        archiveStorage.saveProjectHostBinding(binding);
        archiveStorage.syncWorkspaces(
          projectId,
          storage
            .listWorkspaces(projectId)
            .filter((workspace) => workspace.bindingId === binding.id),
          binding.id,
        );
        const archiveInstanceId = RuntimeInstanceIdSchema.parse(randomUUID());
        const archiveEvents = new RuntimeEventBus(archiveInstanceId);
        const archiveRouter = new RemoteWorkspaces(
          archiveStorage,
          archiveEvents,
          sessions,
          connections,
          installer,
          archiveInstanceId,
        );
        try {
          assert.deepEqual(archiveStorage.listArchivedChatThreads(), []);
          const { items: archives, failures } = await archiveRouter.listArchived(() => []);
          assert.deepEqual(failures, []);
          const archived = archives.find((row) => row.thread.id === chat.snapshot.thread.id);
          assert.ok(archived);
          assert.equal(archived.projectId, projectId);
          assert.equal(archived.projectName, storage.getProject(projectId)!.name);
          assert.ok(archiveStorage.getChatThread(chat.snapshot.thread.id));
        } finally {
          archiveRouter.close();
          archiveEvents.close();
          archiveStorage.close();
        }
        const deleted = await router.deleteArchived(
          { threadIds: [chat.snapshot.thread.id] },
          randomUUID(),
          async () => {
            throw new Error('A remote archive must not use local deletion.');
          },
        );
        assert.deepEqual(deleted, { deleted: [chat.snapshot.thread.id], failures: [] });
        assert.equal(storage.getChatThread(chat.snapshot.thread.id), undefined);
        const verification = await installer.attach(connections.requireTransport(target.id));
        try {
          assert.deepEqual(
            await verification.request('chat.thread.states', {
              threadIds: [chat.snapshot.thread.id],
            }),
            [],
          );
        } finally {
          verification.close();
        }
        const before = await request('files.read', { workspaceId, relativePath: 'marker.txt' });
        assert.equal(before.content, 'remote\n');
        const preview = await request('files.preview.open', {
          workspaceId,
          relativePath: 'marker.txt',
          ownerId: 'ssh-test',
          download: true,
        });
        const bytes = await request('files.preview.read', {
          resourceId: preview.resourceId,
          ownerId: 'ssh-test',
          version: preview.version,
          offset: 0,
          length: preview.size,
        });
        assert.ok(bytes instanceof Uint8Array);
        assert.equal(Buffer.from(bytes).toString(), 'remote\n');
        await request('files.preview.close', {
          resourceId: preview.resourceId,
          ownerId: 'ssh-test',
        });
        await request('files.writeText', {
          workspaceId,
          relativePath: 'marker.txt',
          content: 'changed remotely\n',
        });
        assert.equal(await readFile(join(localRoot, 'marker.txt'), 'utf8'), 'local\n');
        assert.equal(
          await readFile(join(created.workspace.path, 'marker.txt'), 'utf8'),
          'changed remotely\n',
        );
        const status = await request('git.status', { workspaceId });
        assert.ok(status);
        const terminal = {
          workspaceId,
          tabId: randomUUID(),
          paneId: randomUUID(),
          target: { kind: 'local' },
          cwd: { kind: 'workspace' },
          cols: 80,
          rows: 24,
        };
        const opened = await request('terminal.create', terminal);
        assert.equal(opened.disposition, 'created');
        assert.equal(opened.session.target.kind, 'ssh');
        connections.disconnect(target.id);
        await new Promise((resolve) => setTimeout(resolve, 100));
        const resumed = await request('terminal.create', terminal);
        assert.equal(resumed.disposition, 'existing');
        assert.equal(resumed.session.id, opened.session.id);
        router.close();
        router = new RemoteWorkspaces(
          storage,
          events,
          sessions,
          connections,
          installer,
          instanceId,
        );
        const afterRestart = await request('terminal.create', terminal);
        assert.equal(afterRestart.disposition, 'existing');
        assert.equal(afterRestart.session.id, opened.session.id);
        assert.equal(afterRestart.session.remoteIncarnation, opened.session.remoteIncarnation);
        await request('files.writeText', {
          workspaceId,
          relativePath: 'marker.txt',
          content: 'remote\n',
        });
        await request('terminal.close', {
          sessionId: resumed.session.id,
          confirmedRunningProcess: true,
          deleteHistory: false,
        });
        await request('workspace.remove', {
          workspaceId,
          deleteBranch: true,
          deleteWorktree: true,
        });
        assert.equal(storage.getWorkspace(workspaceId), undefined);
        await router.unbind(binding);
        assert.ok(
          !storage.listProjectHostBindings(projectId).some((item) => item.id === binding.id),
        );
        assert.equal(await readFile(join(remoteRoot, 'marker.txt'), 'utf8'), 'remote\n');
        // Direct imports have no desktop-local checkout or binding.
        const listing = await router.browse({ connectionProfileId: target.id, path: '~' });
        assert.equal(listing.path, await realpath(remoteHome));
        assert.ok(listing.entries.some((entry) => entry.name === 'checkout'));
        const folderPath = join(remoteHome, 'plain folder 中文');
        await mkdir(folderPath);
        const makeInput = (kind: string, input: unknown, operationId = randomUUID()) =>
          RemoteProjectAddInputSchema.parse({
            connectionProfileId: target.id,
            operationId,
            source: { kind, input },
          });
        assert.equal(
          (await router.add(makeInput('existing', { path: folderPath, mode: 'detect' }))).status,
          'confirmation-required',
        );
        const folder = await router.add(
          makeInput('existing', { path: folderPath, mode: 'folder' }),
        );
        assert.equal(folder.status, 'added');
        if (folder.status !== 'added') throw new Error('Folder import failed');
        assert.equal(storage.getLocalProjectBinding(folder.project.project.id), undefined);
        assert.equal(folder.project.project.vcs, 'none');
        const folderSession = await request('workspaceSession.get', {
          workspaceId: folder.project.workspaces[0]!.id,
        });
        assert.equal(folderSession.workspaceId, folder.project.workspaces[0]!.id);
        await writeFile(join(folderPath, 'kept.txt'), 'keep me');
        await request('workspace.detach', { workspaceId: folder.project.workspaces[0]!.id });
        assert.equal(await readFile(join(folderPath, 'kept.txt'), 'utf8'), 'keep me');
        await request('project.sync', { projectId: folder.project.project.id });
        assert.equal(storage.listWorkspaces(folder.project.project.id).length, 0);
        const restoredFolder = await router.add(
          makeInput('existing', { path: folderPath, mode: 'folder' }),
        );
        assert.equal(
          restoredFolder.status === 'added' && restoredFolder.project.workspaces.length,
          1,
        );
        await router.unbind(folder.project.hostBindings![0]!);
        const cloneId = randomUUID();
        const cloneInput = makeInput(
          'clone',
          {
            remoteUrl: new URL(`file://${remoteRoot}`).href,
            parentPath: join(remoteHome, 'clones'),
            operationId: cloneId,
          },
          cloneId,
        );
        const cloned = await router.add(cloneInput);
        const retried = await router.add(cloneInput);
        assert.equal(cloned.status, 'added');
        assert.equal(retried.status, 'added');
        if (cloned.status !== 'added' || retried.status !== 'added')
          throw new Error('Clone failed');
        assert.equal(cloned.project.project.id, retried.project.project.id);
        assert.equal(storage.getLocalProjectBinding(cloned.project.project.id), undefined);
        const cloneBinding = cloned.project.hostBindings![0]!;
        const cloneOptions = await request('workspace.createOptions', {
          projectId: cloned.project.project.id,
        });
        assert.match(cloneOptions.defaultBaseRef, /main$/);
        const cloneWorktree = await request('workspace.create', {
          projectId: cloned.project.project.id,
          bindingId: cloneBinding.id,
          name: 'Remote-only worktree',
          baseRef: 'main',
          branchName: 'remote-only-test',
        });
        assert.equal(cloneWorktree.workspace.projectId, cloned.project.project.id);
        assert.equal(cloneWorktree.workspace.bindingId, cloneBinding.id);
        const mainWorkspace = cloned.project.workspaces.find(
          (workspace) => workspace.isMainWorktree,
        )!;
        await request('workspace.detach', { workspaceId: mainWorkspace.id });
        await request('project.sync', { projectId: cloned.project.project.id });
        assert.equal(storage.getWorkspace(mainWorkspace.id), undefined);
        assert.ok(storage.getWorkspace(cloneWorktree.workspace.id));
        await request('workspace.detach', { workspaceId: cloneWorktree.workspace.id });
        await request('project.sync', { projectId: cloned.project.project.id });
        assert.equal(storage.listWorkspaces(cloned.project.project.id).length, 0);
        const restoredWorktree = await router.add(
          makeInput('existing', { path: `${cloneWorktree.workspace.path}/`, mode: 'detect' }),
        );
        assert.equal(restoredWorktree.status, 'added');
        assert.equal(
          restoredWorktree.status === 'added' && restoredWorktree.workspaceId,
          cloneWorktree.workspace.id,
        );
        assert.ok(storage.getWorkspace(cloneWorktree.workspace.id));
        assert.equal(storage.getWorkspace(mainWorkspace.id), undefined);
        assert.equal(
          execFileSync('git', ['-C', cloneWorktree.workspace.path, 'branch', '--show-current'], {
            encoding: 'utf8',
          }).trim(),
          'remote-only-test',
        );

        await writeFile(
          join(remoteHome, '.gitconfig'),
          '[user]\n name = Test\n email = test@example.test\n',
        );
        const createdProject = await router.add(
          makeInput('create', { name: 'new-project', parentPath: remoteHome }),
        );
        assert.equal(createdProject.status, 'added');
        if (createdProject.status !== 'added') throw new Error('Create failed');
        assert.equal(storage.getLocalProjectBinding(createdProject.project.project.id), undefined);
        assert.equal(createdProject.project.workspaces[0]!.head?.length, 40);
      } catch (error) {
        process.stderr.write(`SSH integration failure: ${(error as Error).message}\n`);
        process.stderr.write(diagnostics.join('').slice(-8192));
        try {
          process.stderr.write(
            await readFile(join(remoteHome, '.hearth/remote/relay.log'), 'utf8'),
          );
        } catch {
          /* Startup may have failed before creating a service log. */
        }
        throw error;
      } finally {
        try {
          await router.route(
            RuntimeRequestSchema.parse({
              kind: 'request',
              id: randomUUID(),
              method: 'sshRelay.stop',
              params: {},
              host: { kind: 'ssh', connectionProfileId: target.id },
            }),
          );
        } catch {
          /* A startup failure may have left no daemon. */
        }
        router.close();
        connections.close();
        events.close();
        for (const client of clients) client.end();
        for (const child of children) child.kill();
        await new Promise<void>((resolve) => server.close(() => resolve()));
        storage.close();
        await rm(directory, { recursive: true, force: true, maxRetries: 30, retryDelay: 200 });
      }
    },
  );

test(
  'concurrent bridges recover a dead startup owner and share one daemon',
  { timeout: 90_000 },
  async () => {
    const directory = await mkdtemp(join(tmpdir(), 'hr-start-'));
    const root = join(directory, '.hearth', 'remote');
    const clients: import('./remote-rpc-client.ts').RemoteRpcClient[] = [];
    const children: ReturnType<typeof spawn>[] = [];
    const { Duplex } = await import('node:stream');
    const { RemoteRpcClient } = await import('./remote-rpc-client.ts');
    try {
      await mkdir(root, { recursive: true });
      await writeFile(
        join(root, 'startup.lock'),
        JSON.stringify({ id: randomUUID(), pid: 2147483647 }),
      );
      await writeFile(
        join(directory, 'relay.mjs'),
        await readFile(resolve('apps/desktop/.remote-relay/relay.mjs')),
      );
      await symlink(resolve('packages/runtime/node_modules'), join(directory, 'node_modules'));
      const attach = async () => {
        const child = spawn(process.execPath, [join(directory, 'relay.mjs'), '--bridge', root], {
          env: { HOME: directory, TMPDIR: directory, PATH: '/usr/bin:/bin', SHELL: '/bin/sh' },
        });
        children.push(child);
        const stream = new Duplex({
          read() {
            child.stdout!.resume();
          },
          write(bytes, encoding, done) {
            child.stdin!.write(bytes, encoding, done);
          },
          destroy(error, done) {
            child.stdin!.end();
            done(error);
          },
        });
        child.stdout!.on('data', (bytes) => {
          if (!stream.push(bytes)) child.stdout!.pause();
        });
        child.stdout!.on('end', () => stream.push(null));
        child.stdin!.on('error', () => stream.destroy());
        child.on('error', (error) => stream.destroy(error));
        const client = new RemoteRpcClient(stream, 70_000);
        clients.push(client);
        const hello = await client.ready;
        await client.checkHealth();
        return hello.incarnation;
      };
      const attached = await Promise.all(Array.from({ length: 3 }, attach));
      assert.equal(new Set(attached).size, 1);
      await assert.rejects(readFile(join(root, 'startup.lock')), { code: 'ENOENT' });
      const retirement = await clients[0]!.request('sshRelay.stopIfIdle', {});
      assert.equal(retirement.stopped, true);
      await new Promise<void>((resolve) => {
        if (clients[0]!.isClosed) resolve();
        else clients[0]!.onClose(resolve);
      });
      assert.notEqual(await attach(), attached[0]);
    } catch (error) {
      console.error(await readFile(join(root, 'relay.log'), 'utf8').catch(() => 'No daemon log'));
      throw error;
    } finally {
      // Stop only the daemon created with this test's private root.
      if (clients.some((client) => !client.isClosed))
        await clients
          .find((client) => !client.isClosed)!
          .request('sshRelay.stop', {})
          .catch(() => undefined);
      for (const client of clients) client.close();
      for (const child of children) child.kill();
      await rm(directory, { recursive: true, force: true });
    }
  },
);

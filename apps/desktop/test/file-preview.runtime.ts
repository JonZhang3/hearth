import { RuntimeInstanceIdSchema } from '@hearth/contracts';
import { RuntimeEventBus } from '../../../packages/runtime/src/event-bus';
import { FileManager } from '../../../packages/runtime/src/file-manager';
import { RuntimeRpcServer } from '../../../packages/runtime/src/rpc-server';
import type { RuntimeStorage } from '../../../packages/runtime/src/storage';
import type { RuntimeHost } from '../../../packages/runtime/src/host';

const events = new RuntimeEventBus(RuntimeInstanceIdSchema.parse('preview-fixture'));
const files = new FileManager(
  {
    getLocalProjectBinding: () => ({ projectId: 'project-files', host: { kind: 'local' } }),
    getWorkspace: (id: string) =>
      id === 'preview-workspace'
        ? {
            path: process.env.HEARTH_PREVIEW_TEST_DIR!,
            projectId: 'project-files',
            availability: 'available',
          }
        : undefined,
  } as RuntimeStorage,
  events,
);
process.parentPort!.on('message', async (event) => {
  if (event.data?.type === 'runtime.connect')
    new RuntimeRpcServer(
      {
        events,
        handle: async (request) => {
          const p = request.params;
          switch (request.method) {
            case 'files.resolveReferences':
              return files.resolveReferences(p.workspaceId, p.relativePaths);
            case 'files.external.open':
              return files.openExternal(p.workspaceId, p.absolutePath, p.ownerId);
            case 'files.external.close':
              await files.closeExternal(p.ownerId, p.accessId);
              return null;
            case 'files.external.preview':
              return files.openExternalPreview(p.ownerId, p.accessId);
            case 'files.preview.open':
              return files.openPreview(p.workspaceId, p.relativePath, p.ownerId);
            case 'files.preview.read':
              return files.readPreview(p.ownerId, p.resourceId, p.version, p.offset, p.length);
            case 'files.preview.close':
              await files.closePreview(p.ownerId, p.resourceId);
              return null;
            case 'files.preview.closeOwner':
              await files.closePreviewOwner(p.ownerId);
              return null;
            default:
              throw new Error('Unexpected fixture RPC');
          }
        },
      } as RuntimeHost,
      event.ports[0]!,
    ).start();
  if (event.data?.type === 'shutdown') {
    await files.close();
    events.close();
    process.exit(0);
  }
});
process.parentPort!.postMessage({ ready: true });

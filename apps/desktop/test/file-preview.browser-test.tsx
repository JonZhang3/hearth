import '../src/renderer/index.css';
import { createRoot } from 'react-dom/client';
import { WorkspaceIdSchema } from '@hearth/contracts';
import { toastStore } from '@hearth/ui/lib/toast-store';
import { PdfViewer } from '../src/renderer/features/files/pdf-viewer';
import { ImageViewer } from '../src/renderer/features/files/image-viewer';
import { writePdfViewerSessionState } from '../src/renderer/features/files/file-viewer-session-state';
const workspaceId = WorkspaceIdSchema.parse('preview-workspace');
const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
async function run() {
  const resource = await window.hearth.files.preview.open(workspaceId, 'fixture.pdf');
  const bytes = await window.hearth.files.preview.read({ ...resource, offset: 0, length: 8 });
  if (!(bytes instanceof Uint8Array) || new TextDecoder().decode(bytes) !== '%PDF-1.4')
    throw new Error('Binary IPC failed');
  await window.hearth.files.preview.close(resource.resourceId);
  let denied = false;
  try {
    await window.hearth.files.preview.read({ ...resource, offset: 0, length: 1 });
  } catch {
    denied = true;
  }
  if (!denied) throw new Error('Closed resource was reused');
  const root = createRoot(document.getElementById('root')!);
  root.render(
    <div style={{ height: '100vh' }}>
      <PdfViewer
        workspaceId={workspaceId}
        relativePath="invalid.pdf"
        version="1"
        stateKey="invalid-preview-pdf"
      />
    </div>,
  );
  const failureDeadline = performance.now() + 10_000;
  while (
    !toastStore
      .getSnapshot()
      .some((entry) => entry.id === 'pdf-preview:invalid-preview-pdf' && entry.type === 'error')
  ) {
    if (performance.now() > failureDeadline) throw new Error('Invalid PDF did not report failure');
    await wait(100);
  }
  // The failed viewer is still mounted: its resource must be released before navigation.
  await wait(100);
  console.log('FILE_PREVIEW:CHECK_PARSE_CLEANUP');
  writePdfViewerSessionState('preview-pdf', { page: 10, top: 7200, query: '', scale: 1 });
  root.render(
    <div style={{ display: 'flex', height: '100vh' }}>
      <div style={{ position: 'relative', flex: 1 }}>
        <PdfViewer
          workspaceId={workspaceId}
          relativePath="fixture.pdf"
          version="1"
          stateKey="preview-pdf"
        />
      </div>
      <div style={{ width: 300 }}>
        <ImageViewer
          workspaceId={workspaceId}
          filePath="image.png"
          version="1"
          stateKey="preview-image"
        />
      </div>
    </div>,
  );
  const deadline = performance.now() + 30_000;
  while (performance.now() < deadline) {
    const page = document.querySelector<HTMLElement>('.page[data-page-number="10"]');
    page?.scrollIntoView();
    const image = document.querySelector<HTMLImageElement>('img');
    if (
      page?.querySelector('canvas') &&
      page.textContent?.includes('Page 10') &&
      image?.complete &&
      image.naturalWidth > 0
    ) {
      root.unmount();
      await wait(100);
      console.log(
        'FILE_PREVIEW:PASS range PDF page 10, Blob image, typed IPC, closed resource and parse failure cleanup',
      );
      return;
    }
    await wait(200);
  }
  throw new Error(`Preview timed out: ${document.body.textContent?.slice(-500)}`);
}
void run().catch((error) => console.error(`FILE_PREVIEW:FAIL ${String(error)}`));

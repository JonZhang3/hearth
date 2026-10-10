import { FILE_PREVIEW_CHUNK_BYTES, type WorkspaceId } from '@hearth/contracts';
import { useEffect, useState } from 'react';

/** Mounted previews reopen their resources after the owning Runtime generation exits. */
export function usePreviewRuntimeRevision(): number {
  const [revision, setRevision] = useState(0);
  useEffect(
    () => window.hearth.lifecycle?.onRuntimeRestart(() => setRevision((value) => value + 1)),
    [],
  );
  return revision;
}

let activeReads = 0;
const waiters: Array<() => void> = [];
async function readSlot<T>(operation: () => Promise<T>): Promise<T> {
  if (activeReads >= 4) await new Promise<void>((resolve) => waiters.push(resolve));
  else activeReads++;
  try {
    return await operation();
  } finally {
    const next = waiters.shift();
    if (next) next();
    else activeReads--;
  }
}

/** Owns one authorized file version. Closing also prevents queued reads from starting. */
export async function openFilePreview(workspaceId: WorkspaceId, relativePath: string) {
  const resource = await window.hearth.files.preview.open(workspaceId, relativePath);
  return previewResource(resource);
}

export async function openExternalFilePreview(accessId: string) {
  return previewResource(await window.hearth.files.external.preview(accessId));
}

function previewResource(resource: import('@hearth/contracts').FilePreviewResource) {
  let closed = false;
  const close = async () => {
    if (closed) return;
    closed = true;
    await window.hearth.files.preview.close(resource.resourceId).catch(() => undefined);
  };
  const read = (offset: number, length: number): Promise<Uint8Array> =>
    readSlot(async () => {
      if (closed) throw new Error('Preview closed.');
      const bytes = await window.hearth.files.preview.read({
        resourceId: resource.resourceId,
        version: resource.version,
        offset,
        length,
      });
      if (closed) throw new Error('Preview closed.');
      return bytes;
    });
  return { resource, read, close };
}

export type OpenFilePreview = Awaited<ReturnType<typeof openFilePreview>>;

/** Blob construction uses bounded binary chunks; no Base64 or decoded string copy is retained. */
export async function readPreviewBlob(
  preview: OpenFilePreview,
  signal?: AbortSignal,
): Promise<Blob> {
  const chunks: BlobPart[] = [];
  try {
    for (let offset = 0; offset < preview.resource.size; offset += FILE_PREVIEW_CHUNK_BYTES) {
      signal?.throwIfAborted();
      const bytes = await preview.read(
        offset,
        Math.min(FILE_PREVIEW_CHUNK_BYTES, preview.resource.size - offset),
      );
      chunks.push(bytes as Uint8Array<ArrayBuffer>);
    }
    signal?.throwIfAborted();
    return new Blob(chunks, { type: preview.resource.mimeType });
  } finally {
    await preview.close();
  }
}

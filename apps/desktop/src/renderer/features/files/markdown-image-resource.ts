import { openFilePreview, readPreviewBlob } from './file-preview-resource';
import type { WorkspaceId } from '@hearth/contracts';

const MAX_CACHED_IMAGES = 100;
const REVOKE_DELAY_MS = 30_000;

interface ImageResource {
  url?: string;
  bytes?: number;
  abort?: AbortController;
  stale?: boolean;
  version: number;
  loading?: Promise<string | undefined>;
  listeners: Set<() => void>;
}

const resources = new Map<string, ImageResource>();
const pendingRevocations = new Map<string, number>();
let revocationTimer: number | undefined;

function resourceKey(workspaceId: WorkspaceId, relativePath: string): string {
  return `${workspaceId}\0${relativePath}`;
}

function workspacePrefix(workspaceId: WorkspaceId): string {
  return `${workspaceId}\0`;
}

/** Defers Blob URL release so mounted images keep rendering while replacement data loads. */
function scheduleRevocation(url: string, bytes = 0): void {
  pendingRevocations.set(url, bytes);
  if (revocationTimer !== undefined) return;
  revocationTimer = window.setTimeout(() => {
    revocationTimer = undefined;
    for (const staleUrl of pendingRevocations.keys()) URL.revokeObjectURL(staleUrl);
    pendingRevocations.clear();
  }, REVOKE_DELAY_MS);
}

/** Keeps inactive image resources bounded without evicting mounted consumers. */
function evictUnusedResources(): void {
  const unused = [...resources].filter(
    ([, resource]) => resource.listeners.size === 0 && !resource.loading,
  );
  let count = unused.length;
  let bytes =
    unused.reduce((sum, [, resource]) => sum + (resource.bytes ?? 0), 0) +
    [...pendingRevocations.values()].reduce((sum, value) => sum + value, 0);
  for (const [key, resource] of unused) {
    if (
      count <= MAX_CACHED_IMAGES &&
      bytes <= 64 * 1024 * 1024 &&
      (resource.bytes ?? 0) <= 8 * 1024 * 1024
    )
      continue;
    count--;
    bytes -= resource.bytes ?? 0;
    resources.delete(key);
    if (resource.url) URL.revokeObjectURL(resource.url);
  }
}

function notify(resource: ImageResource): void {
  for (const listener of resource.listeners) listener();
}

/** Returns the current Blob URL snapshot consumed by useSyncExternalStore. */
export function getMarkdownImageSnapshot(
  workspaceId: WorkspaceId,
  relativePath: string,
): string | undefined {
  return resources.get(resourceKey(workspaceId, relativePath))?.url;
}

/** Subscribes one mounted Markdown image to path-scoped cache replacements. */
export function subscribeMarkdownImage(
  workspaceId: WorkspaceId,
  relativePath: string,
  listener: () => void,
): () => void {
  const key = resourceKey(workspaceId, relativePath);
  let resource = resources.get(key);
  if (!resource) {
    resource = { version: 0, listeners: new Set() };
    resources.set(key, resource);
  }
  resource.listeners.add(listener);
  resources.delete(key);
  resources.set(key, resource);
  return () => {
    resource?.listeners.delete(listener);
    if (resource?.listeners.size === 0 && resource.loading) {
      const abort = resource.abort;
      if (resource.url) resource.stale = true;
      resource.version += 1;
      resource.loading = undefined;
      resource.abort = undefined;
      abort?.abort();
    }
    evictUnusedResources();
  };
}

/** Loads one authorized local image and rejects stale in-flight results after invalidation. */
export function loadMarkdownImage(
  workspaceId: WorkspaceId,
  relativePath: string,
  force = false,
): Promise<string | undefined> {
  const key = resourceKey(workspaceId, relativePath);
  let resource = resources.get(key);
  if (!resource) {
    resource = { version: 0, listeners: new Set() };
    resources.set(key, resource);
  }
  if (resource.url && !resource.stale && !force) return Promise.resolve(resource.url);
  if (resource.loading) return resource.loading;
  if (force && resource.url) resource.stale = true;
  const version = resource.version;
  const abort = new AbortController();
  resource.abort = abort;
  const loading = openFilePreview(workspaceId, relativePath)
    .then(async (preview) => {
      if (!preview.resource.mimeType.startsWith('image/')) {
        await preview.close();
        throw new Error('Preview is not an image.');
      }
      return readPreviewBlob(preview, abort.signal);
    })
    .then((blob) => {
      const url = URL.createObjectURL(blob);
      const latest = resources.get(key);
      if (latest !== resource || latest.version !== version) {
        URL.revokeObjectURL(url);
        return undefined;
      }
      const previousUrl = latest.url;
      const previousBytes = latest.bytes;
      latest.url = url;
      latest.bytes = blob.size;
      latest.stale = false;
      resources.delete(key);
      resources.set(key, latest);
      notify(latest);
      if (previousUrl && previousUrl !== url) scheduleRevocation(previousUrl, previousBytes);
      evictUnusedResources();
      return url;
    })
    .catch(() => {
      const latest = resources.get(key);
      if (latest === resource && latest.version === version) {
        const previousUrl = latest.url;
        const previousBytes = latest.bytes;
        latest.url = undefined;
        latest.bytes = 0;
        latest.stale = false;
        notify(latest);
        if (previousUrl) scheduleRevocation(previousUrl, previousBytes);
      }
      return undefined;
    })
    .finally(() => {
      const latest = resources.get(key);
      if (latest?.loading === loading) {
        latest.loading = undefined;
        latest.abort = undefined;
      }
      evictUnusedResources();
    });
  resource.loading = loading;
  return loading;
}

/** Invalidates one changed/deleted image and reloads it only while a preview is mounted. */
export function invalidateMarkdownImage(
  workspaceId: WorkspaceId,
  relativePath: string,
  deleted = false,
): void {
  const key = resourceKey(workspaceId, relativePath);
  const resource = resources.get(key);
  if (!resource) return;
  resource.version += 1;
  resource.abort?.abort();
  resource.loading = undefined;
  if (deleted) {
    const previousUrl = resource.url;
    const previousBytes = resource.bytes;
    resource.url = undefined;
    resource.bytes = 0;
    resource.stale = false;
    notify(resource);
    if (previousUrl) scheduleRevocation(previousUrl, previousBytes);
    return;
  }
  resource.stale = true;
  if (resource.listeners.size > 0) void reloadMarkdownImage(workspaceId, relativePath);
  else {
    resources.delete(key);
    if (resource.url) URL.revokeObjectURL(resource.url);
  }
}

/** Invalidates every cached image for watcher overflow or window-focus recovery. */
export function invalidateWorkspaceMarkdownImages(workspaceId: WorkspaceId): void {
  const prefix = workspacePrefix(workspaceId);
  for (const [key, resource] of resources) {
    if (!key.startsWith(prefix)) continue;
    resource.version += 1;
    resource.abort?.abort();
    resource.loading = undefined;
    resource.stale = true;
    if (resource.listeners.size > 0) {
      const relativePath = key.slice(prefix.length);
      void reloadMarkdownImage(workspaceId, relativePath);
    } else {
      resources.delete(key);
      if (resource.url) URL.revokeObjectURL(resource.url);
    }
  }
}

/** Replaces one stale URL while retaining it until the fresh read has rendered. */
async function reloadMarkdownImage(workspaceId: WorkspaceId, relativePath: string): Promise<void> {
  await loadMarkdownImage(workspaceId, relativePath, true);
}

/** Releases all module resources between deterministic unit tests. */
export function resetMarkdownImageResourcesForTests(): void {
  if (revocationTimer !== undefined) window.clearTimeout(revocationTimer);
  revocationTimer = undefined;
  for (const resource of resources.values()) {
    resource.abort?.abort();
    if (resource.url) URL.revokeObjectURL(resource.url);
  }
  for (const url of pendingRevocations.keys()) URL.revokeObjectURL(url);
  resources.clear();
  pendingRevocations.clear();
}

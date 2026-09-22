import type { WorkspaceId } from '@hearth/contracts';

const MAX_CACHED_IMAGES = 100;
const REVOKE_DELAY_MS = 30_000;

interface ImageResource {
  url?: string;
  version: number;
  loading?: Promise<string | undefined>;
  listeners: Set<() => void>;
}

const resources = new Map<string, ImageResource>();
const pendingRevocations = new Set<string>();
let revocationTimer: number | undefined;

function resourceKey(workspaceId: WorkspaceId, relativePath: string): string {
  return `${workspaceId}\0${relativePath}`;
}

function workspacePrefix(workspaceId: WorkspaceId): string {
  return `${workspaceId}\0`;
}

/** Defers Blob URL release so mounted images keep rendering while replacement data loads. */
function scheduleRevocation(url: string): void {
  pendingRevocations.add(url);
  if (revocationTimer !== undefined) return;
  revocationTimer = window.setTimeout(() => {
    revocationTimer = undefined;
    for (const staleUrl of pendingRevocations) URL.revokeObjectURL(staleUrl);
    pendingRevocations.clear();
  }, REVOKE_DELAY_MS);
}

/** Keeps inactive image resources bounded without evicting mounted consumers. */
function evictUnusedResources(): void {
  if (resources.size <= MAX_CACHED_IMAGES) return;
  for (const [key, resource] of resources) {
    if (resources.size <= MAX_CACHED_IMAGES) break;
    if (resource.listeners.size > 0 || resource.loading) continue;
    resources.delete(key);
    if (resource.url) scheduleRevocation(resource.url);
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
  return () => {
    resource?.listeners.delete(listener);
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
  if (resource.url && !force) return Promise.resolve(resource.url);
  if (resource.loading) return resource.loading;
  const version = resource.version;
  const loading = window.hearth.files
    .read(workspaceId, relativePath)
    .then((result) => {
      if (result.kind !== 'binary-preview' || !result.mimeType.startsWith('image/')) {
        const latest = resources.get(key);
        if (latest?.version === version) {
          const previousUrl = latest.url;
          latest.url = undefined;
          notify(latest);
          if (previousUrl) scheduleRevocation(previousUrl);
        }
        return undefined;
      }
      const binary = atob(result.contentBase64.replace(/\s/g, ''));
      const bytes = Uint8Array.from(binary, (character) => character.charCodeAt(0));
      const url = URL.createObjectURL(new Blob([bytes], { type: result.mimeType }));
      const latest = resources.get(key);
      if (!latest || latest.version !== version) {
        URL.revokeObjectURL(url);
        return undefined;
      }
      const previousUrl = latest.url;
      latest.url = url;
      resources.delete(key);
      resources.set(key, latest);
      notify(latest);
      if (previousUrl && previousUrl !== url) scheduleRevocation(previousUrl);
      evictUnusedResources();
      return url;
    })
    .catch(() => {
      const latest = resources.get(key);
      if (latest?.version === version) {
        const previousUrl = latest.url;
        latest.url = undefined;
        notify(latest);
        if (previousUrl) scheduleRevocation(previousUrl);
      }
      return undefined;
    })
    .finally(() => {
      const latest = resources.get(key);
      if (latest?.loading === loading) latest.loading = undefined;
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
  resource.loading = undefined;
  if (deleted) {
    const previousUrl = resource.url;
    resource.url = undefined;
    notify(resource);
    if (previousUrl) scheduleRevocation(previousUrl);
    return;
  }
  if (resource.listeners.size > 0) void reloadMarkdownImage(workspaceId, relativePath);
}

/** Invalidates every cached image for watcher overflow or window-focus recovery. */
export function invalidateWorkspaceMarkdownImages(workspaceId: WorkspaceId): void {
  const prefix = workspacePrefix(workspaceId);
  for (const [key, resource] of resources) {
    if (!key.startsWith(prefix)) continue;
    resource.version += 1;
    resource.loading = undefined;
    if (resource.listeners.size > 0) {
      const relativePath = key.slice(prefix.length);
      void reloadMarkdownImage(workspaceId, relativePath);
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
  for (const resource of resources.values()) if (resource.url) URL.revokeObjectURL(resource.url);
  for (const url of pendingRevocations) URL.revokeObjectURL(url);
  resources.clear();
  pendingRevocations.clear();
}

import type { WebsiteTitleResult } from '@hearth/contracts';

export interface WebsiteTitleSnapshot {
  title?: string;
  loading: boolean;
}
const idle: WebsiteTitleSnapshot = { loading: false };
interface Resource {
  snapshot: WebsiteTitleSnapshot;
  expires: number;
  loading?: Promise<void>;
  listeners: Set<() => void>;
}

/** Normalize page identity without discarding parameters that select a particular document. */
export function websiteTitleUrl(href: string | undefined): string | undefined {
  try {
    const url = new URL(href ?? '');
    if (
      !['http:', 'https:'].includes(url.protocol) ||
      url.username ||
      url.password ||
      url.href.length > 4096
    )
      return undefined;
    url.hash = '';
    return url.href;
  } catch {
    return undefined;
  }
}

/** Only visible URL text is replaceable; descriptive Markdown labels stay authored. */
export function bareWebsiteTitleUrl(
  href: string | undefined,
  label: string | undefined,
): string | undefined {
  const url = websiteTitleUrl(href);
  if (!url || !label) return undefined;
  if (label === href || websiteTitleUrl(label) === url) return url;
  // GFM turns www.example.com into an HTTP(S) link while leaving its label scheme-less.
  if (label.startsWith('www.') && websiteTitleUrl(`${new URL(url).protocol}//${label}`) === url)
    return url;
  return undefined;
}

/** Shares immutable metadata snapshots across streaming updates and virtualized remounts. */
export class WebsiteTitleResources {
  private readonly resources = new Map<string, Resource>();
  constructor(
    private readonly read: (url: string) => Promise<WebsiteTitleResult>,
    private readonly wait: () => Promise<void> = () =>
      new Promise((resolve) => setTimeout(resolve, 250)),
  ) {}

  snapshot(url?: string): WebsiteTitleSnapshot {
    return url ? (this.resources.get(url)?.snapshot ?? idle) : idle;
  }

  subscribe(url: string | undefined, listener: () => void): () => void {
    if (!url) return () => {};
    const resource = this.resource(url);
    resource.listeners.add(listener);
    return () => {
      resource.listeners.delete(listener);
      this.evict();
    };
  }

  load(url: string): Promise<void> {
    const resource = this.resource(url);
    if (resource.loading) return resource.loading;
    if (resource.expires > Date.now()) return Promise.resolve();
    resource.snapshot = { ...resource.snapshot, loading: true };
    resource.loading = Promise.resolve()
      .then(async () => {
        // Pending is queued work, not a failure; Runtime bounds each active request.
        while (true) {
          const result = await this.read(url);
          if (!result || 'title' in result) return result?.title;
          await this.wait();
        }
      })
      .then((title) => {
        resource.snapshot = { title, loading: false };
        resource.expires = Date.now() + (title ? 3_600_000 : 300_000);
      })
      .catch(() => {
        resource.snapshot = idle;
        resource.expires = Date.now() + 300_000;
      })
      .finally(() => {
        resource.loading = undefined;
        for (const listener of resource.listeners) listener();
        this.evict();
      });
    for (const listener of resource.listeners) listener();
    return resource.loading;
  }

  private resource(url: string): Resource {
    const resource = this.resources.get(url) ?? {
      snapshot: idle,
      expires: 0,
      listeners: new Set(),
    };
    this.resources.delete(url);
    this.resources.set(url, resource);
    return resource;
  }

  private evict(): void {
    for (const [url, resource] of this.resources) {
      if (this.resources.size <= 256) break;
      if (!resource.loading && !resource.listeners.size) this.resources.delete(url);
    }
  }
}

export const websiteTitleResources = new WebsiteTitleResources((url) =>
  window.hearth.readWebsiteTitle(url),
);

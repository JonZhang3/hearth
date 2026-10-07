import type { WebsiteFaviconResult } from '@hearth/contracts';

const MAX_RESOURCES = 256;

interface FaviconResource {
  src?: string;
  expires: number;
  loading?: Promise<void>;
  listeners: Set<() => void>;
}

/** Shares decoded favicons across message updates, virtualized remounts and Markdown surfaces. */
export class WebsiteFaviconResources {
  private readonly resources = new Map<string, FaviconResource>();

  constructor(
    private readonly read: (
      origin: string,
      rejectedUrls?: string[],
    ) => Promise<WebsiteFaviconResult>,
    private readonly decode: (src: string) => Promise<void>,
    private readonly wait: () => Promise<void> = () =>
      new Promise((resolve) => setTimeout(resolve, 250)),
  ) {}

  snapshot(origin?: string): string | undefined {
    return origin ? this.resources.get(origin)?.src : undefined;
  }

  subscribe(origin: string | undefined, listener: () => void): () => void {
    if (!origin) return () => {};
    const resource = this.resource(origin);
    resource.listeners.add(listener);
    return () => {
      resource.listeners.delete(listener);
      this.evict();
    };
  }

  load(origin: string): Promise<void> {
    const resource = this.resource(origin);
    if (resource.loading) return resource.loading;
    if (resource.expires > Date.now()) return Promise.resolve();
    resource.loading = Promise.resolve()
      .then(() => this.resolve(origin))
      .then((src) => {
        resource.src = src ?? undefined;
        resource.expires = Date.now() + (src ? 3_600_000 : 300_000);
      })
      .catch(() => {
        resource.src = undefined;
        resource.expires = Date.now() + 300_000;
      })
      .finally(() => {
        resource.loading = undefined;
        for (const listener of resource.listeners) listener();
        this.evict();
      });
    return resource.loading;
  }

  private async resolve(origin: string): Promise<string | undefined> {
    const rejectedUrls: string[] = [];
    while (rejectedUrls.length < 5) {
      const result = await this.read(origin, rejectedUrls);
      if (!result) return undefined;
      if ('status' in result) {
        await this.wait();
        continue;
      }
      if (rejectedUrls.includes(result.url)) return undefined;
      try {
        await this.decode(result.dataUrl);
        return result.dataUrl;
      } catch {
        // Let Runtime continue discovery after a MIME-valid but undecodable icon.
        rejectedUrls.push(result.url);
      }
    }
    return undefined;
  }

  /** A failed image stays on its fallback across remounts instead of retrying on every render. */
  fail(origin: string, src: string): void {
    const resource = this.resources.get(origin);
    if (!resource || resource.src !== src) return;
    resource.src = undefined;
    resource.expires = Date.now() + 300_000;
    for (const listener of resource.listeners) listener();
  }

  private resource(origin: string): FaviconResource {
    const resource = this.resources.get(origin) ?? { expires: 0, listeners: new Set() };
    this.resources.delete(origin);
    this.resources.set(origin, resource);
    return resource;
  }

  private evict(): void {
    for (const [origin, resource] of this.resources) {
      if (this.resources.size <= MAX_RESOURCES) break;
      if (!resource.loading && resource.listeners.size === 0) this.resources.delete(origin);
    }
  }
}

export const websiteFaviconResources = new WebsiteFaviconResources(
  (origin, rejectedUrls) => window.hearth.readWebsiteFavicon(origin, rejectedUrls),
  async (src) => {
    const image = new Image();
    image.src = src;
    // Publish only decoded images, so mounting another link never exposes a loading fallback.
    await image.decode();
  },
);

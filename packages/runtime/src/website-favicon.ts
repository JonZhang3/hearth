import { StringDecoder } from 'node:string_decoder';
import type { WebsiteFaviconImage, WebsiteFaviconResult } from '@hearth/contracts';
import { ParserStream } from 'parse5-parser-stream';

const MAX_BYTES = 256 * 1024;
const MAX_CACHE_ENTRIES = 256;
const IMAGE_TYPES = new Set([
  'image/png',
  'image/jpeg',
  'image/gif',
  'image/webp',
  'image/svg+xml',
  'image/x-icon',
  'image/vnd.microsoft.icon',
  'image/avif',
]);

function websiteUrl(value: string, base?: string): URL | undefined {
  try {
    const url = new URL(value, base);
    return ['http:', 'https:'].includes(url.protocol) &&
      url.href.length <= 4096 &&
      !url.username &&
      !url.password
      ? url
      : undefined;
  } catch {
    return undefined;
  }
}

/** Fetches bounded icon data without browser cookies or cross-origin image restrictions. */
export class WebsiteFaviconCache {
  private readonly cache = new Map<
    string,
    { value: WebsiteFaviconImage | null; expires: number }
  >();
  private readonly pending = new Map<string, Promise<WebsiteFaviconImage | null>>();
  private active = 0;
  private readonly waiting: Array<() => void> = [];

  constructor(
    private readonly fetchWebsite: typeof fetch = fetch,
    private readonly resultWaitMs = 1000,
  ) {}

  /** Coalesces origin-scoped lookups and temporarily caches successful and failed requests. */
  read(origin: string, rejectedUrls: string[] = []): Promise<WebsiteFaviconResult> {
    const url = websiteUrl(origin);
    if (!url || url.origin !== origin) return Promise.resolve(null);
    const key = JSON.stringify([origin, [...new Set(rejectedUrls)].sort()]);
    const cached = this.cache.get(key);
    if (cached && cached.expires > Date.now()) {
      this.cache.delete(key);
      this.cache.set(key, cached);
      return Promise.resolve(cached.value);
    }
    const pending = this.pending.get(key);
    if (pending) return this.waitForResult(pending);
    const loading = this.schedule(origin, new Set(rejectedUrls))
      .catch(() => null)
      .then((value) => {
        this.cache.delete(key);
        this.cache.set(key, { value, expires: Date.now() + (value ? 3_600_000 : 300_000) });
        while (this.cache.size > MAX_CACHE_ENTRIES)
          this.cache.delete(this.cache.keys().next().value!);
        this.pending.delete(key);
        return value;
      });
    this.pending.set(key, loading);
    return this.waitForResult(loading);
  }

  private waitForResult(
    loading: Promise<WebsiteFaviconImage | null>,
  ): Promise<WebsiteFaviconResult> {
    return new Promise((resolve) => {
      const timer = setTimeout(() => resolve({ status: 'pending' }), this.resultWaitMs);
      void loading.then((result) => {
        clearTimeout(timer);
        resolve(result);
      });
    });
  }

  private async schedule(
    origin: string,
    rejectedUrls: ReadonlySet<string>,
  ): Promise<WebsiteFaviconImage | null> {
    // Queue long transcripts instead of dropping icons when the network is busy.
    if (this.active >= 8) await new Promise<void>((resolve) => this.waiting.push(resolve));
    else this.active++;
    try {
      return await this.load(origin, rejectedUrls);
    } finally {
      const next = this.waiting.shift();
      if (next) next();
      else this.active--;
    }
  }

  private async request(url: URL, signal: AbortSignal): Promise<{ response: Response; url: URL }> {
    for (let redirects = 0; redirects <= 3; redirects++) {
      const response = await this.fetchWebsite(url, {
        signal,
        redirect: 'manual',
        credentials: 'omit',
        headers: { Accept: 'image/*,text/html;q=0.5' },
      });
      if (![301, 302, 303, 307, 308].includes(response.status)) return { response, url };
      const location = response.headers.get('location');
      await response.body?.cancel();
      const next = location && websiteUrl(location, url.href);
      if (!next) throw new Error('Invalid favicon redirect');
      url = next;
    }
    throw new Error('Too many favicon redirects');
  }

  private async body(response: Response): Promise<Buffer> {
    if (!response.ok || Number(response.headers.get('content-length')) > MAX_BYTES) {
      await response.body?.cancel();
      throw new Error('Unavailable or oversized favicon response');
    }
    const reader = response.body?.getReader();
    if (!reader) throw new Error('Empty favicon response');
    const chunks: Uint8Array[] = [];
    let bytes = 0;
    try {
      while (true) {
        const chunk = await reader.read();
        if (chunk.done) break;
        const remaining = MAX_BYTES - bytes;
        if (chunk.value.byteLength > remaining) throw new Error('Oversized favicon response');
        const value = chunk.value.subarray(0, remaining);
        bytes += value.byteLength;
        chunks.push(value);
      }
    } finally {
      await reader.cancel();
    }
    if (!bytes) throw new Error('Empty favicon response');
    return Buffer.concat(chunks);
  }

  private async headMetadata(response: Response) {
    if (!response.ok) {
      await response.body?.cancel();
      throw new Error('Unavailable homepage response');
    }
    const reader = response.body?.getReader();
    if (!reader) throw new Error('Empty homepage response');
    const parser = new ParserStream();
    const decoder = new StringDecoder('utf8');
    // Write callbacks propagate stream errors; keep the error event handled as well.
    parser.on('error', () => {});
    let bytes = 0;
    try {
      while (bytes < MAX_BYTES) {
        const chunk = await reader.read();
        if (chunk.done) break;
        const value = chunk.value.subarray(0, MAX_BYTES - bytes);
        bytes += value.byteLength;
        await new Promise<void>((resolve, reject) => {
          parser.write(decoder.write(value), (error) => (error ? reject(error) : resolve()));
        });
        const { headElement, openElements } = parser.parser;
        // Consult the pinned parse5 parser state: implicit heads have no source location,
        // and head can close before body exists. Inert markup never pops the real head.
        if (headElement && !openElements.contains(headElement)) break;
      }
      await new Promise<void>((resolve, reject) => {
        parser.end(decoder.end(), (error?: Error | null) => (error ? reject(error) : resolve()));
      });
      const head = parser.parser.headElement;
      if (!head) return [];
      // Template contents, comments and script text are inert, not page metadata.
      return head.childNodes.flatMap((node) =>
        'tagName' in node && (node.tagName === 'base' || node.tagName === 'link')
          ? [
              {
                tagName: node.tagName,
                attributes: new Map(node.attrs.map(({ name, value }) => [name, value])),
              },
            ]
          : [],
      );
    } finally {
      parser.destroy();
      await reader.cancel();
    }
  }

  private async icon(url: URL, signal: AbortSignal): Promise<WebsiteFaviconImage | null> {
    try {
      const { response } = await this.request(url, signal);
      const type = response.headers.get('content-type')?.split(';')[0]?.trim().toLowerCase();
      if (!type || !IMAGE_TYPES.has(type)) {
        await response.body?.cancel();
        return null;
      }
      return {
        url: url.href,
        dataUrl: `data:${type};base64,${(await this.body(response)).toString('base64')}`,
      };
    } catch {
      return null;
    }
  }

  private async load(
    origin: string,
    rejectedUrls: ReadonlySet<string>,
  ): Promise<WebsiteFaviconImage | null> {
    const signal = AbortSignal.timeout(8000);
    const conventionalUrl = new URL('/favicon.ico', origin);
    const conventional = rejectedUrls.has(conventionalUrl.href)
      ? null
      : await this.icon(conventionalUrl, signal);
    if (conventional || signal.aborted) return conventional;
    const { response, url } = await this.request(new URL(origin), signal);
    if (!response.headers.get('content-type')?.toLowerCase().includes('text/html')) {
      await response.body?.cancel();
      return null;
    }
    // Discovery needs only the bounded head prefix, not the complete homepage body.
    const metadata = await this.headMetadata(response);
    // HTML parsing resolves character references and ignores inert markup without executing scripts.
    const baseHref = metadata
      .find(({ tagName, attributes }) => tagName === 'base' && attributes.has('href'))
      ?.attributes.get('href');
    const base = baseHref ? (websiteUrl(baseHref, url.href) ?? url) : url;
    const candidates = new Set<string>();
    for (const { tagName, attributes } of metadata) {
      if (tagName !== 'link') continue;
      if (
        !attributes
          .get('rel')
          ?.toLowerCase()
          .split(/\s+/)
          .some((rel) => rel === 'icon' || rel === 'apple-touch-icon')
      )
        continue;
      const href = attributes.get('href');
      const candidate = href && websiteUrl(href, base.href);
      if (candidate) candidates.add(candidate.href);
      if (candidates.size >= 4) break;
    }
    for (const candidate of candidates) {
      if (signal.aborted) break;
      if (rejectedUrls.has(candidate)) continue;
      const result = await this.icon(new URL(candidate), signal);
      if (result) return result;
    }
    return null;
  }
}

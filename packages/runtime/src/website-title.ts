import { lookup } from 'node:dns/promises';
import { request as httpRequest } from 'node:http';
import { request as httpsRequest } from 'node:https';
import { BlockList, isIP } from 'node:net';
import sniffHtmlEncoding from 'html-encoding-sniffer';
import { ParserStream } from 'parse5-parser-stream';
import { WebsiteTitleInputSchema, type WebsiteTitleResult } from '@hearth/contracts';

const MAX_BYTES = 256 * 1024;
const blocked = new BlockList();
for (const [address, prefix] of [
  ['0.0.0.0', 8],
  ['10.0.0.0', 8],
  ['100.64.0.0', 10],
  ['127.0.0.0', 8],
  ['169.254.0.0', 16],
  ['172.16.0.0', 12],
  ['192.0.0.0', 24],
  ['192.0.2.0', 24],
  ['192.168.0.0', 16],
  ['198.18.0.0', 15],
  ['198.51.100.0', 24],
  ['203.0.113.0', 24],
  ['224.0.0.0', 3],
] as const)
  blocked.addSubnet(address, prefix, 'ipv4');
blocked.addSubnet('2001:db8::', 32, 'ipv6');
blocked.addSubnet('2002::', 16, 'ipv6');
blocked.addSubnet('2001::', 32, 'ipv6');
const fakeIpPool = new BlockList();
fakeIpPool.addSubnet('198.18.0.0', 15, 'ipv4');
const globalIPv6 = new BlockList();
globalIPv6.addSubnet('2000::', 3, 'ipv6');

/** Metadata lookups never contact loopback, private, link-local or mapped private addresses. */
export function isPublicWebsiteAddress(address: string): boolean {
  if (isIP(address) === 4) return !blocked.check(address, 'ipv4');
  return (
    isIP(address) === 6 && globalIPv6.check(address, 'ipv6') && !blocked.check(address, 'ipv6')
  );
}

function titleUrl(value: string): URL | undefined {
  if (!WebsiteTitleInputSchema.safeParse({ url: value }).success) return undefined;
  const url = new URL(value);
  const hostname = url.hostname.replace(/^\[|\]$/g, '').replace(/\.$/, '');
  if (hostname === 'localhost' || hostname.endsWith('.localhost') || hostname.endsWith('.local'))
    return undefined;
  if (isIP(hostname) && !isPublicWebsiteAddress(hostname)) return undefined;
  return url;
}

/** TUN proxies translate public domain names through this reserved Fake-IP pool. Direct IP URLs
 * remain blocked; Host and TLS servername retain the original domain for proxy routing. */
export function isAllowedWebsiteResolution(hostname: string, address: string): boolean {
  return (
    isPublicWebsiteAddress(address) ||
    (!isIP(hostname) &&
      hostname.includes('.') &&
      isIP(address) === 4 &&
      fakeIpPool.check(address, 'ipv4'))
  );
}

type RequestPage = (url: URL, signal: AbortSignal) => Promise<Response>;

/** Pin the checked DNS address to the connection so a second lookup cannot bypass validation. */
async function requestPublicPage(url: URL, signal: AbortSignal): Promise<Response> {
  const hostname = url.hostname.replace(/^\[|\]$/g, '').replace(/\.$/, '');
  const addresses = await lookup(hostname, { all: true, verbatim: true });
  signal.throwIfAborted();
  if (
    !addresses.length ||
    addresses.some(({ address }) => !isAllowedWebsiteResolution(hostname, address))
  )
    throw new Error('Non-public website address');
  const address = addresses[0]!;
  return new Promise((resolve, reject) => {
    const request = (url.protocol === 'https:' ? httpsRequest : httpRequest)(
      {
        protocol: url.protocol,
        hostname: address.address,
        family: address.family,
        port: url.port || undefined,
        servername: isIP(hostname) ? undefined : hostname,
        path: url.pathname + url.search,
        method: 'GET',
        signal,
        agent: false,
        headers: { Host: url.host, Accept: 'text/html', 'Accept-Encoding': 'identity' },
      },
      (response) => {
        try {
          const status = response.statusCode;
          if (status === undefined || status < 200 || status > 599)
            throw new Error('Unsupported website response status');
          const headers = new Headers();
          for (let index = 0; index < response.rawHeaders.length; index += 2)
            headers.append(response.rawHeaders[index]!, response.rawHeaders[index + 1]!);
          if ([204, 205, 304].includes(status)) {
            response.destroy();
            resolve(new Response(null, { status, headers }));
            return;
          }
          let closed = false;
          const body = new ReadableStream<Uint8Array>({
            start(controller) {
              response.on('data', (chunk: Buffer) => {
                if (closed) return;
                controller.enqueue(chunk);
                if ((controller.desiredSize ?? 0) <= 0) response.pause();
              });
              response.once('end', () => {
                if (closed) return;
                closed = true;
                controller.close();
              });
              const fail = (error: Error) => {
                if (closed) return;
                closed = true;
                controller.error(error);
              };
              response.once('error', fail);
              response.once('aborted', () => fail(new Error('Website response aborted')));
            },
            pull() {
              response.resume();
            },
            cancel() {
              closed = true;
              response.destroy();
            },
          });
          resolve(new Response(body, { status, headers }));
        } catch (error) {
          // Response conversion runs in an asynchronous callback, outside the Promise executor.
          response.destroy();
          reject(error);
        }
      },
    );
    request.on('error', reject);
    request.end();
  });
}

function cleanTitle(value: string): string | null {
  const title = value
    .replace(/[\u0000-\u001f\u007f\u200e\u200f\u202a-\u202e\u2066-\u2069]/g, ' ')
    .replace(/\s+/g, ' ')
    .trim();
  if (!title || title.length > 300) return null;
  // Authentication and anti-bot interstitials do not describe the linked document.
  if (
    /^(?:sign in|log in|login|登录|登入|access denied|forbidden|not found|404(?: not found)?|just a moment\.*|attention required!?|checking your browser)(?:\s*[|–—-].*)?$/i.test(
      title,
    )
  )
    return null;
  return title;
}

async function pageTitle(response: Response): Promise<string | null> {
  if (
    !response.ok ||
    !response.headers.get('content-type')?.toLowerCase().includes('text/html') ||
    !['identity', null].includes(response.headers.get('content-encoding'))
  ) {
    await response.body?.cancel();
    return null;
  }
  const reader = response.body?.getReader();
  if (!reader) return null;
  let parser = new ParserStream();
  parser.on('error', () => {});
  const chunks: Buffer[] = [];
  const charset = response.headers
    .get('content-type')
    ?.match(/;\s*charset\s*=\s*(?:"([^"]*)"|'([^']*)'|([^;\s]*))/i);
  const encodingOptions = {
    transportLayerEncodingLabel: charset?.[1] ?? charset?.[2] ?? charset?.[3],
    defaultEncoding: 'UTF-8',
  };
  let probeDecoder: TextDecoder | undefined;
  let bytes = 0;
  let headComplete = false;
  try {
    while (bytes < MAX_BYTES) {
      const chunk = await reader.read();
      if (chunk.done) break;
      const value = chunk.value.subarray(0, MAX_BYTES - bytes);
      bytes += value.byteLength;
      chunks.push(Buffer.from(value));
      // Wait for a possibly split BOM, then probe head boundaries without waiting for the body.
      if (!probeDecoder && bytes < 3) continue;
      const probeBytes = probeDecoder ? value : Buffer.concat(chunks);
      probeDecoder ??= new TextDecoder(sniffHtmlEncoding(probeBytes, encodingOptions));
      const probeText = probeDecoder.decode(probeBytes, { stream: true });
      await new Promise<void>((resolve, reject) => {
        parser.write(probeText, (error) => (error ? reject(error) : resolve()));
      });
      const { headElement, openElements } = parser.parser;
      if (headElement && !openElements.contains(headElement)) {
        headComplete = true;
        break;
      }
    }
    parser.destroy();
    const content = Buffer.concat(chunks);
    const encoding = sniffHtmlEncoding(content, encodingOptions);
    // Invalid bytes must retain the URL rather than caching a replacement-character title.
    // A stopped read can end mid-character in the body. Keep that trailing sequence buffered;
    // malformed bytes before the boundary still fail strict decoding.
    const decoded = new TextDecoder(encoding, { fatal: true }).decode(content, {
      stream: headComplete,
    });
    parser = new ParserStream();
    parser.on('error', () => {});
    await new Promise<void>((resolve, reject) => {
      parser.end(decoded, (error?: Error | null) => (error ? reject(error) : resolve()));
    });
    const nodes = parser.parser.headElement?.childNodes ?? [];
    let title: string | null = null;
    for (const node of nodes) {
      if (!('tagName' in node)) continue;
      if (node.tagName === 'meta') {
        const attributes = new Map(node.attrs.map(({ name, value }) => [name, value]));
        if (attributes.get('property')?.toLowerCase() === 'og:title') {
          const openGraph = cleanTitle(attributes.get('content') ?? '');
          if (openGraph) return openGraph;
        }
      }
      if (node.tagName === 'title')
        title = cleanTitle(
          node.childNodes.map((child) => ('value' in child ? child.value : '')).join(''),
        );
    }
    return title;
  } finally {
    parser.destroy();
    await reader.cancel();
  }
}

/** Page-scoped metadata cache; fragments share a request, meaningful query parameters do not. */
export class WebsiteTitleCache {
  private readonly cache = new Map<string, { value: { title: string } | null; expires: number }>();
  private readonly pending = new Map<string, Promise<{ title: string } | null>>();
  private active = 0;
  private readonly waiting: Array<() => void> = [];

  constructor(
    private readonly requestPage: RequestPage = requestPublicPage,
    private readonly waitMs = 1000,
    private readonly timeoutMs = 8000,
  ) {}

  async read(value: string): Promise<WebsiteTitleResult> {
    const url = titleUrl(value);
    if (!url) return null;
    url.hash = '';
    const key = url.href;
    const cached = this.cache.get(key);
    if (cached && cached.expires > Date.now()) {
      this.cache.delete(key);
      this.cache.set(key, cached);
      return cached.value;
    }
    let loading = this.pending.get(key);
    if (!loading) {
      loading = this.schedule(url)
        .catch(() => null)
        .then((result) => {
          this.cache.delete(key);
          this.cache.set(key, {
            value: result,
            expires: Date.now() + (result ? 3_600_000 : 300_000),
          });
          while (this.cache.size > 256) this.cache.delete(this.cache.keys().next().value!);
          this.pending.delete(key);
          return result;
        });
      this.pending.set(key, loading);
    }
    return new Promise((resolve) => {
      const timer = setTimeout(() => resolve({ status: 'pending' }), this.waitMs);
      void loading.then((result) => {
        clearTimeout(timer);
        resolve(result);
      });
    });
  }

  private async schedule(url: URL): Promise<{ title: string } | null> {
    if (this.active >= 4) await new Promise<void>((resolve) => this.waiting.push(resolve));
    else this.active++;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const timeout = new Promise<null>((resolve) => {
      timer = setTimeout(() => {
        controller.abort();
        resolve(null);
      }, this.timeoutMs);
    });
    try {
      return await Promise.race([this.load(url, controller.signal), timeout]);
    } finally {
      clearTimeout(timer!);
      controller.abort();
      const next = this.waiting.shift();
      if (next) next();
      else this.active--;
    }
  }

  private async load(url: URL, signal: AbortSignal): Promise<{ title: string } | null> {
    for (let redirects = 0; redirects <= 3; redirects++) {
      const response = await this.requestPage(url, signal);
      if ([301, 302, 303, 307, 308].includes(response.status)) {
        const location = response.headers.get('location');
        await response.body?.cancel();
        if (!location) return null;
        const next = titleUrl(new URL(location, url).href);
        if (!next) return null;
        url = next;
        continue;
      }
      const title = await pageTitle(response);
      return title ? { title } : null;
    }
    return null;
  }
}

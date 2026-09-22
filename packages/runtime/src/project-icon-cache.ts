import { createHash, randomUUID } from 'node:crypto';
import { execFile } from 'node:child_process';
import { mkdir, readFile, readdir, rename, rm, stat, writeFile } from 'node:fs/promises';
import { extname, join } from 'node:path';
import { promisify } from 'node:util';
import type { Project, ProjectAutomaticIcon, ProjectIconImage, ProjectId } from '@hearth/contracts';

const execFileAsync = promisify(execFile);
const LOCAL_ICON_MAX_BYTES = 32 * 1024;
const REMOTE_ICON_MAX_BYTES = 512 * 1024;
const GITHUB_DISCOVERY_TIMEOUT_MS = 3_000;
const GITHUB_REMOTE_LIMIT = 3;
const ICON_PATTERNS = [
  'favicon.svg',
  'favicon.png',
  'favicon-*.svg',
  'favicon-*.png',
  'favico.svg',
  'favico.png',
  'icon.svg',
  'icon.png',
  'app-icon.svg',
  'app-icon.png',
  'apple-touch-icon.png',
  'apple-touch-icon-*.png',
  'icon-*.png',
  'android-chrome-*.png',
  'safari-pinned-tab.svg',
  'mstile-*.png',
  'logo.svg',
  'logo.png',
  'favicon.ico',
  'favico.ico',
] as const;
const PRIORITY_DIRS = ['public', 'static', 'priv/static', 'assets', 'images', 'img'] as const;
const MONOREPO_DIRS = ['packages', 'apps'] as const;
const IGNORED_DIRS = new Set([
  '.git',
  'node_modules',
  'dist',
  'build',
  '.next',
  '.nuxt',
  '.output',
  'coverage',
  '.cache',
  'vendor',
  'src',
  'lib',
  'test',
  'tests',
  '__tests__',
]);
const PNG_SIGNATURE = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);

interface CandidateIcon {
  bytes: Buffer;
  mimeType: ProjectAutomaticIcon['mimeType'];
}

function matchesPattern(filename: string, pattern: string): boolean {
  const expression = pattern.replace(/\./g, '\\.').replace(/\*/g, '.*');
  return new RegExp(`^${expression}$`, 'i').test(filename);
}

async function isDirectory(path: string): Promise<boolean> {
  try {
    return (await stat(path)).isDirectory();
  } catch {
    return false;
  }
}

async function iconCandidates(directory: string): Promise<string[]> {
  let entries: string[];
  try {
    entries = (await readdir(directory)).toSorted();
  } catch {
    return [];
  }
  return ICON_PATTERNS.flatMap((pattern) =>
    entries
      .filter((entry) => matchesPattern(entry, pattern))
      .map((entry) => join(directory, entry)),
  );
}

async function searchDirectory(directory: string, maxDepth: number, depth = 0): Promise<string[]> {
  if (depth > maxDepth) return [];
  const direct = await iconCandidates(directory);
  if (depth === maxDepth) return direct;
  let entries: string[];
  try {
    entries = (await readdir(directory)).filter((entry) => !IGNORED_DIRS.has(entry)).toSorted();
  } catch {
    return direct;
  }
  const children = await Promise.all(
    entries.map(async (entry) => {
      const path = join(directory, entry);
      return (await isDirectory(path)) ? searchDirectory(path, maxDepth, depth + 1) : [];
    }),
  );
  return [...direct, ...children.flat()];
}

async function findCandidatePaths(rootPath: string): Promise<string[]> {
  const priority = (
    await Promise.all(
      PRIORITY_DIRS.map(async (directory) => {
        const path = join(rootPath, directory);
        return (await isDirectory(path)) ? searchDirectory(path, 2) : [];
      }),
    )
  ).flat();
  const monorepo = (
    await Promise.all(
      MONOREPO_DIRS.map(async (directory) => {
        const path = join(rootPath, directory);
        let packages: string[];
        try {
          packages = (await readdir(path)).toSorted();
        } catch {
          return [];
        }
        return (
          await Promise.all(
            packages.map(async (name) => {
              const packagePath = join(path, name);
              if (!(await isDirectory(packagePath))) return [];
              const nested = (
                await Promise.all(
                  PRIORITY_DIRS.map(async (priorityDirectory) => {
                    const priorityPath = join(packagePath, priorityDirectory);
                    return (await isDirectory(priorityPath))
                      ? searchDirectory(priorityPath, 2)
                      : [];
                  }),
                )
              ).flat();
              return [...nested, ...(await iconCandidates(packagePath))];
            }),
          )
        ).flat();
      }),
    )
  ).flat();
  return [...priority, ...monorepo, ...(await iconCandidates(rootPath))];
}

function sniffMimeType(bytes: Buffer, filename = ''): CandidateIcon['mimeType'] | null {
  if (bytes.length >= 8 && bytes.subarray(0, 8).equals(PNG_SIGNATURE)) return 'image/png';
  if (bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff)
    return 'image/jpeg';
  if (bytes.length >= 6 && bytes.toString('ascii', 0, 3) === 'GIF') return 'image/gif';
  if (
    bytes.length >= 12 &&
    bytes.toString('ascii', 0, 4) === 'RIFF' &&
    bytes.toString('ascii', 8, 12) === 'WEBP'
  )
    return 'image/webp';
  if (
    bytes.length >= 6 &&
    bytes.readUInt16LE(0) === 0 &&
    bytes.readUInt16LE(2) === 1 &&
    bytes.readUInt16LE(4) > 0
  )
    return 'image/x-icon';
  if (
    extname(filename).toLowerCase() === '.svg' &&
    bytes.subarray(0, 1_024).toString('utf8').toLowerCase().includes('<svg')
  )
    return 'image/svg+xml';
  return null;
}

function imageDimensions(
  bytes: Buffer,
  mimeType: CandidateIcon['mimeType'],
): { width: number; height: number } | null {
  if (mimeType === 'image/svg+xml' || mimeType === 'image/x-icon') return { width: 1, height: 1 };
  if (mimeType === 'image/png' && bytes.length >= 24)
    return { width: bytes.readUInt32BE(16), height: bytes.readUInt32BE(20) };
  if (mimeType === 'image/gif' && bytes.length >= 10)
    return { width: bytes.readUInt16LE(6), height: bytes.readUInt16LE(8) };
  if (mimeType === 'image/webp' && bytes.length >= 30) {
    const kind = bytes.toString('ascii', 12, 16);
    if (kind === 'VP8 ')
      return { width: bytes.readUInt16LE(26) & 0x3fff, height: bytes.readUInt16LE(28) & 0x3fff };
    if (kind === 'VP8L') {
      const bits = bytes.readUInt32LE(21);
      return { width: (bits & 0x3fff) + 1, height: ((bits >> 14) & 0x3fff) + 1 };
    }
  }
  if (mimeType === 'image/jpeg') {
    let offset = 2;
    while (offset < bytes.length - 8) {
      if (bytes[offset] !== 0xff) {
        offset += 1;
        continue;
      }
      const marker = bytes[offset + 1] ?? 0;
      if (marker >= 0xc0 && marker <= 0xc2)
        return { width: bytes.readUInt16BE(offset + 7), height: bytes.readUInt16BE(offset + 5) };
      const length = bytes.readUInt16BE(offset + 2);
      if (length < 2) return null;
      offset += 2 + length;
    }
  }
  return null;
}

function extractIcoPng(bytes: Buffer): Buffer | null {
  if (bytes.length < 6 || bytes.readUInt16LE(0) !== 0 || bytes.readUInt16LE(2) !== 1) return null;
  let best: Buffer | null = null;
  let bestWidth = -1;
  for (let index = 0; index < bytes.readUInt16LE(4); index += 1) {
    const offset = 6 + index * 16;
    if (offset + 16 > bytes.length) break;
    const width = bytes[offset] === 0 ? 256 : (bytes[offset] ?? 0);
    const size = bytes.readUInt32LE(offset + 8);
    const dataOffset = bytes.readUInt32LE(offset + 12);
    const frame = bytes.subarray(dataOffset, dataOffset + size);
    if (
      dataOffset + size <= bytes.length &&
      frame.subarray(0, 8).equals(PNG_SIGNATURE) &&
      width > bestWidth
    ) {
      best = frame;
      bestWidth = width;
    }
  }
  return best;
}

function validateImage(input: Buffer, filename: string, maxBytes: number): CandidateIcon | null {
  if (input.length === 0 || input.length > maxBytes) return null;
  let bytes = input;
  let mimeType = sniffMimeType(bytes, filename);
  if (!mimeType) return null;
  if (mimeType === 'image/x-icon') {
    const png = extractIcoPng(bytes);
    if (png) {
      bytes = png;
      mimeType = 'image/png';
    }
  }
  const dimensions = imageDimensions(bytes, mimeType);
  return dimensions && dimensions.width > 0 && dimensions.width === dimensions.height
    ? { bytes, mimeType }
    : null;
}

async function discoverLocalIcon(rootPath: string): Promise<CandidateIcon | null> {
  for (const path of await findCandidatePaths(rootPath)) {
    try {
      const icon = validateImage(await readFile(path), path, LOCAL_ICON_MAX_BYTES);
      if (icon) return icon;
    } catch {
      /* Keep trying lower-priority candidates. */
    }
  }
  return null;
}

function parseGitHubOwner(remote: string): string | null {
  const urlMatch =
    /^(?:https?|ssh|git):\/\/github\.com\/(?:(?:[^@/]+)@)?([^/\s]+)\/[^/\s?#]+(?:\.git)?(?:[?#].*)?$/i.exec(
      remote,
    );
  const scpMatch = /^(?:[^@\s/:]+@)?github\.com:([^/\s]+)\/[^/\s?#]+(?:\.git)?(?:[?#].*)?$/i.exec(
    remote,
  );
  const owner = urlMatch?.[1] ?? scpMatch?.[1];
  return owner && /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$/.test(owner) ? owner : null;
}

async function discoverGitHubIcon(rootPath: string): Promise<CandidateIcon | null> {
  const controller = new AbortController();
  let timeout: ReturnType<typeof setTimeout> | undefined;
  const deadline = new Promise<null>((resolve) => {
    timeout = setTimeout(() => {
      controller.abort();
      resolve(null);
    }, GITHUB_DISCOVERY_TIMEOUT_MS);
  });
  try {
    return await Promise.race([
      discoverGitHubIconBeforeDeadline(rootPath, controller.signal),
      deadline,
    ]);
  } finally {
    if (timeout) clearTimeout(timeout);
    controller.abort();
  }
}

async function discoverGitHubIconBeforeDeadline(
  rootPath: string,
  signal: AbortSignal,
): Promise<CandidateIcon | null> {
  let stdout: string;
  try {
    ({ stdout } = await execFileAsync('git', ['-C', rootPath, 'remote', '-v'], {
      signal,
      timeout: GITHUB_DISCOVERY_TIMEOUT_MS,
      maxBuffer: 64 * 1024,
    }));
  } catch {
    return null;
  }
  const remotes = stdout
    .split(/\r?\n/)
    .map((line) => line.trim().split(/\s+/))
    .filter((parts) => parts.length >= 3 && parts.at(-1) === '(fetch)');
  remotes.sort((left, right) => Number(right[0] === 'origin') - Number(left[0] === 'origin'));
  const owners: string[] = [];
  for (const remote of remotes) {
    const owner = parseGitHubOwner(remote[1] ?? '');
    if (owner && !owners.includes(owner)) owners.push(owner);
    if (owners.length === GITHUB_REMOTE_LIMIT) break;
  }
  const requests = owners.map((owner) => downloadGitHubIcon(owner, signal));
  for (const request of requests) {
    const icon = await request;
    if (icon) return icon;
  }
  return null;
}

async function downloadGitHubIcon(
  owner: string,
  signal: AbortSignal,
): Promise<CandidateIcon | null> {
  try {
    const response = await fetch(`https://github.com/${owner}.png?size=64`, {
      signal,
      redirect: 'follow',
    });
    if (
      !response.ok ||
      !['github.com', 'avatars.githubusercontent.com'].includes(
        new URL(response.url).hostname.toLowerCase(),
      )
    )
      return null;
    const contentLength = Number(response.headers.get('content-length') ?? 0);
    if (contentLength > REMOTE_ICON_MAX_BYTES) return null;
    const bytes = await readBoundedResponse(response, REMOTE_ICON_MAX_BYTES);
    return bytes ? validateImage(bytes, response.url, REMOTE_ICON_MAX_BYTES) : null;
  } catch {
    return null;
  }
}

async function readBoundedResponse(response: Response, limit: number): Promise<Buffer | null> {
  if (!response.body) return null;
  const reader = response.body.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > limit) {
        await reader.cancel();
        return null;
      }
      chunks.push(value);
    }
    return Buffer.concat(chunks, size);
  } finally {
    reader.releaseLock();
  }
}

/** Owns immutable automatic icon snapshots captured only when a Project is first added. */
export class ProjectIconCache {
  private readonly directory: string;

  constructor(directory: string) {
    this.directory = directory;
  }

  async discoverAndWrite(
    project: Pick<Project, 'id' | 'rootPath' | 'vcs'>,
  ): Promise<ProjectAutomaticIcon | null> {
    const local = await discoverLocalIcon(project.rootPath);
    const discovered =
      local ?? (project.vcs === 'git' ? await discoverGitHubIcon(project.rootPath) : null);
    if (!discovered) return null;
    await mkdir(this.directory, { recursive: true });
    const target = this.path(project.id);
    const temporary = `${target}.${randomUUID()}.tmp`;
    await writeFile(temporary, discovered.bytes, { mode: 0o600 });
    await rename(temporary, target);
    return {
      source: local ? 'local' : 'github',
      mimeType: discovered.mimeType,
      revision: createHash('sha256')
        .update(discovered.mimeType)
        .update('\0')
        .update(discovered.bytes)
        .digest('hex'),
    };
  }

  async read(project: Pick<Project, 'id' | 'automaticIcon'>): Promise<ProjectIconImage | null> {
    if (!project.automaticIcon) return null;
    try {
      const bytes = await readFile(this.path(project.id));
      const revision = createHash('sha256')
        .update(project.automaticIcon.mimeType)
        .update('\0')
        .update(bytes)
        .digest('hex');
      if (revision !== project.automaticIcon.revision) return null;
      return { data: bytes.toString('base64'), mimeType: project.automaticIcon.mimeType };
    } catch {
      return null;
    }
  }

  async remove(projectId: ProjectId): Promise<void> {
    await rm(this.path(projectId), { force: true });
  }

  private path(projectId: ProjectId): string {
    return join(this.directory, `${createHash('sha256').update(projectId).digest('hex')}.bin`);
  }
}

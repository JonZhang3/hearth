import type { GitRemote } from '@hearth/contracts';

interface GitHubRepository {
  owner: string;
  repository: string;
}

const GITHUB_HOST = 'github.com';
const GITHUB_PATH_SEGMENT = /^[A-Za-z0-9_.-]+$/;
const GITHUB_COMMIT = /^[0-9a-f]{4,128}$/i;
const GITHUB_USERNAME = /^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$/;

/** Validates the two GitHub path segments used to construct trusted HTTPS links. */
function createGitHubRepository(owner: string, repository: string): GitHubRepository | undefined {
  const normalizedRepository = repository.replace(/\.git$/i, '');
  if (
    !GITHUB_PATH_SEGMENT.test(owner) ||
    !GITHUB_PATH_SEGMENT.test(normalizedRepository) ||
    owner === '.' ||
    owner === '..' ||
    normalizedRepository === '.' ||
    normalizedRepository === '..'
  )
    return undefined;
  return { owner, repository: normalizedRepository };
}

/** Parses supported GitHub transport URLs without preserving credentials or query data. */
export function parseGitHubRemoteUrl(value: string): GitHubRepository | undefined {
  const protocol = /^[A-Za-z][A-Za-z0-9+.-]*:\/\//.test(value);
  if (protocol) {
    try {
      const url = new URL(value);
      if (url.hostname.toLowerCase() !== GITHUB_HOST) return undefined;
      const segments = url.pathname.replace(/\/+$/, '').split('/').filter(Boolean);
      if (segments.length !== 2) return undefined;
      return createGitHubRepository(segments[0] ?? '', segments[1] ?? '');
    } catch {
      return undefined;
    }
  }

  const match = /^(?:[^@\s/:]+@)?github\.com:([^/\s]+)\/([^/\s?#]+)(?:[?#].*)?$/i.exec(value);
  return match ? createGitHubRepository(match[1] ?? '', match[2] ?? '') : undefined;
}

/** Returns a trusted HTTPS repository URL, preferring the origin remote. */
export function getGitHubRepositoryUrl(remotes: readonly GitRemote[]): string | undefined {
  const candidates = remotes.toSorted(
    (left, right) => Number(right.name === 'origin') - Number(left.name === 'origin'),
  );
  for (const remote of candidates) {
    for (const remoteUrl of [remote.fetchUrl, remote.pushUrl]) {
      const repository = parseGitHubRemoteUrl(remoteUrl);
      if (repository) return `https://${GITHUB_HOST}/${repository.owner}/${repository.repository}`;
    }
  }
  return undefined;
}

/** Returns a commit URL from the preferred GitHub remote when the hash and repository are valid. */
export function getGitHubCommitUrl(
  remotes: readonly GitRemote[],
  commit: string,
): string | undefined {
  if (!GITHUB_COMMIT.test(commit)) return undefined;
  const repository = getGitHubRepositoryUrl(remotes);
  return repository ? `${repository}/commit/${commit}` : undefined;
}

/** Derives an avatar URL only when a GitHub noreply address contains a valid username. */
export function getGitHubAvatarUrl(authorEmail: string): string | undefined {
  const match = /^(.+)@users\.noreply\.github\.com$/i.exec(authorEmail.trim());
  const username = match?.[1]?.replace(/^\d+\+/, '');
  if (!username || !GITHUB_USERNAME.test(username)) return undefined;
  return `https://${GITHUB_HOST}/${username}.png?size=64`;
}

/** Produces a compact Unicode-safe fallback from the first and last author-name words. */
export function getAuthorInitials(author: string): string {
  const words = author.trim().split(/\s+/).filter(Boolean);
  const first = Array.from(words[0] ?? '')[0] ?? '?';
  const last = words.length > 1 ? (Array.from(words.at(-1) ?? '')[0] ?? '') : '';
  return `${first}${last}`.toLocaleUpperCase();
}

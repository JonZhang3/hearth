import type { ScriptDiscoveryCandidate } from '@hearth/contracts';

const normalizePath = (value: string) =>
  value.toLocaleLowerCase().replaceAll('\\', '/').replace(/\/+/gu, '/').replace(/^\.\//u, '');

function subsequence(query: string, value: string) {
  let index = 0;
  for (const character of value) {
    if (character === query[index]) index++;
    if (index === query.length) return true;
  }
  return false;
}

/** Path segments stay in order and adjacent: a/ios matches apps/ios, not apps/mobile/ios. */
export function createDiscoverySearch(query: string) {
  const terms = query.trim().toLocaleLowerCase().split(/\s+/u).filter(Boolean);
  return (candidate: ScriptDiscoveryCandidate): boolean => {
    const text =
      `${candidate.name} ${candidate.command} ${candidate.ecosystem}`.toLocaleLowerCase();
    const paths = [candidate.workingDirectory, ...candidate.sources].map(normalizePath);
    return terms.every((term) => {
      if (text.includes(term)) return true;
      const normalized = normalizePath(term);
      const segments = normalized.split('/').filter(Boolean);
      if (!segments.length) return paths.some((path) => path.includes(normalized));
      return paths.some((path) => {
        if (path.includes(normalized)) return true;
        const parts = path.split('/').filter(Boolean);
        return parts.some(
          (_, start) =>
            start + segments.length <= parts.length &&
            segments.every((segment, offset) => subsequence(segment, parts[start + offset]!)),
        );
      });
    });
  };
}

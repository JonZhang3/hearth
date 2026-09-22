const DIRECTORY_LIST_IGNORES = new Set(['.git', '.cache', '__pycache__']);
const SYSTEM_METADATA_FILES = new Set(['.DS_Store', 'Thumbs.db', 'desktop.ini']);
const FILE_WATCHER_IGNORES = [
  ...DIRECTORY_LIST_IGNORES,
  'node_modules',
  'dist',
  'build',
  '.next',
  'target',
  '.venv',
  '.wrangler',
];
const FILE_WATCHER_IGNORE_SET = new Set<string>(FILE_WATCHER_IGNORES);
const INTERNAL_WRITE_PREFIX = '.hearth-write-';

/** Glob patterns that prevent high-churn directory trees from reaching the native watcher. */
export const FILE_WATCHER_IGNORE_PATTERNS = FILE_WATCHER_IGNORES.map(
  (name) => `**/${name}/**`,
).concat('**/.hearth-write-*.tmp');

/** Filters internal directories and platform metadata without hiding generated project folders. */
export function shouldExcludeFromDirectoryListing(name: string): boolean {
  return (
    DIRECTORY_LIST_IGNORES.has(name) ||
    SYSTEM_METADATA_FILES.has(name) ||
    name.startsWith('._') ||
    name.startsWith(INTERNAL_WRITE_PREFIX)
  );
}

/** Defensively filters watcher events from excluded directories and platform metadata. */
export function shouldExcludeFromFileWatch(name: string): boolean {
  return (
    FILE_WATCHER_IGNORE_SET.has(name) ||
    SYSTEM_METADATA_FILES.has(name) ||
    name.startsWith('._') ||
    name.startsWith(INTERNAL_WRITE_PREFIX)
  );
}

/** Prevents bounded reference searches from descending into high-cost generated trees. */
export function shouldExcludeFromFileSearch(name: string): boolean {
  return shouldExcludeFromFileWatch(name);
}

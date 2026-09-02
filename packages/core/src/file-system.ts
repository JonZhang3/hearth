/** Directory names whose recursive traversal commonly causes excessive filesystem work. */
export const HIGH_COST_DIRECTORY_NAMES = [
  'node_modules',
  'vendor',
  'Pods',
  '.venv',
  'venv',
  '.gradle',
  '.dart_tool',
  'target',
  '.next',
  '.nuxt',
  '.svelte-kit',
  '.angular',
  '.wrangler',
  'dist',
  'build',
  'out',
  'coverage',
  'DerivedData',
] as const;

const HIGH_COST_DIRECTORY_NAME_SET = new Set<string>(HIGH_COST_DIRECTORY_NAMES);

/** Returns whether a directory should be protected from automatic recursive traversal. */
export function isHighCostDirectoryName(name: string): boolean {
  return HIGH_COST_DIRECTORY_NAME_SET.has(name);
}

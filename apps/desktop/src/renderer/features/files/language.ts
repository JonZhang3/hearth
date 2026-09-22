import type { LanguageRegistration } from '@shikijs/core';

type LanguageModule = { default: LanguageRegistration[] };

/** Explicit loaders keep every grammar in its own statically analyzable chunk. */
export const LANGUAGE_LOADERS = {
  typescript: () => import('@shikijs/langs/typescript'),
  tsx: () => import('@shikijs/langs/tsx'),
  javascript: () => import('@shikijs/langs/javascript'),
  jsx: () => import('@shikijs/langs/jsx'),
  json: () => import('@shikijs/langs/json'),
  jsonl: () => import('@shikijs/langs/jsonl'),
  markdown: () => import('@shikijs/langs/markdown'),
  css: () => import('@shikijs/langs/css'),
  scss: () => import('@shikijs/langs/scss'),
  less: () => import('@shikijs/langs/less'),
  html: () => import('@shikijs/langs/html'),
  xml: () => import('@shikijs/langs/xml'),
  python: () => import('@shikijs/langs/python'),
  rust: () => import('@shikijs/langs/rust'),
  go: () => import('@shikijs/langs/go'),
  java: () => import('@shikijs/langs/java'),
  kotlin: () => import('@shikijs/langs/kotlin'),
  c: () => import('@shikijs/langs/c'),
  cpp: () => import('@shikijs/langs/cpp'),
  csharp: () => import('@shikijs/langs/csharp'),
  ruby: () => import('@shikijs/langs/ruby'),
  php: () => import('@shikijs/langs/php'),
  swift: () => import('@shikijs/langs/swift'),
  shellscript: () => import('@shikijs/langs/shellscript'),
  bat: () => import('@shikijs/langs/bat'),
  powershell: () => import('@shikijs/langs/powershell'),
  yaml: () => import('@shikijs/langs/yaml'),
  toml: () => import('@shikijs/langs/toml'),
  ini: () => import('@shikijs/langs/ini'),
  sql: () => import('@shikijs/langs/sql'),
  graphql: () => import('@shikijs/langs/graphql'),
  proto: () => import('@shikijs/langs/proto'),
  lua: () => import('@shikijs/langs/lua'),
  r: () => import('@shikijs/langs/r'),
  scala: () => import('@shikijs/langs/scala'),
  dart: () => import('@shikijs/langs/dart'),
  elixir: () => import('@shikijs/langs/elixir'),
  erlang: () => import('@shikijs/langs/erlang'),
  haskell: () => import('@shikijs/langs/haskell'),
  clojure: () => import('@shikijs/langs/clojure'),
  vue: () => import('@shikijs/langs/vue'),
  svelte: () => import('@shikijs/langs/svelte'),
  astro: () => import('@shikijs/langs/astro'),
  'system-verilog': () => import('@shikijs/langs/system-verilog'),
  verilog: () => import('@shikijs/langs/verilog'),
  nim: () => import('@shikijs/langs/nim'),
  hcl: () => import('@shikijs/langs/hcl'),
  prisma: () => import('@shikijs/langs/prisma'),
  dockerfile: () => import('@shikijs/langs/dockerfile'),
  makefile: () => import('@shikijs/langs/makefile'),
  cmake: () => import('@shikijs/langs/cmake'),
} satisfies Record<string, () => Promise<LanguageModule>>;

export type SyntaxLanguageId = keyof typeof LANGUAGE_LOADERS | 'text';

const EXTENSIONS: Record<string, SyntaxLanguageId> = {
  ts: 'typescript',
  cts: 'typescript',
  mts: 'typescript',
  tsx: 'tsx',
  js: 'javascript',
  mjs: 'javascript',
  cjs: 'javascript',
  jsx: 'jsx',
  json: 'json',
  jsonc: 'json',
  jsonl: 'jsonl',
  md: 'markdown',
  mdx: 'markdown',
  mmd: 'markdown',
  mermaid: 'markdown',
  css: 'css',
  scss: 'scss',
  less: 'less',
  html: 'html',
  htm: 'html',
  xml: 'xml',
  svg: 'xml',
  py: 'python',
  rs: 'rust',
  go: 'go',
  java: 'java',
  kt: 'kotlin',
  kts: 'kotlin',
  c: 'c',
  h: 'c',
  cpp: 'cpp',
  cc: 'cpp',
  cxx: 'cpp',
  hpp: 'cpp',
  cs: 'csharp',
  rb: 'ruby',
  php: 'php',
  swift: 'swift',
  sh: 'shellscript',
  bash: 'shellscript',
  zsh: 'shellscript',
  fish: 'shellscript',
  bat: 'bat',
  cmd: 'bat',
  ps1: 'powershell',
  yaml: 'yaml',
  yml: 'yaml',
  toml: 'toml',
  ini: 'ini',
  cfg: 'ini',
  conf: 'ini',
  sql: 'sql',
  graphql: 'graphql',
  gql: 'graphql',
  proto: 'proto',
  lua: 'lua',
  r: 'r',
  scala: 'scala',
  dart: 'dart',
  ex: 'elixir',
  exs: 'elixir',
  erl: 'erlang',
  hrl: 'erlang',
  hs: 'haskell',
  clj: 'clojure',
  vue: 'vue',
  svelte: 'svelte',
  astro: 'astro',
  sv: 'system-verilog',
  svh: 'system-verilog',
  v: 'verilog',
  vh: 'verilog',
  nim: 'nim',
  nims: 'nim',
  nimble: 'nim',
  tf: 'hcl',
  hcl: 'hcl',
  prisma: 'prisma',
  csv: 'text',
  tsv: 'text',
  ipynb: 'json',
};

const FILENAMES: Record<string, SyntaxLanguageId> = {
  Dockerfile: 'dockerfile',
  Makefile: 'makefile',
  'CMakeLists.txt': 'cmake',
  '.gitignore': 'ini',
  '.gitattributes': 'ini',
  '.editorconfig': 'ini',
  '.env': 'ini',
};

const LANGUAGE_ALIASES: Record<string, SyntaxLanguageId> = {
  ts: 'typescript',
  js: 'javascript',
  sh: 'shellscript',
  bash: 'shellscript',
  zsh: 'shellscript',
  py: 'python',
  rb: 'ruby',
  cs: 'csharp',
  kt: 'kotlin',
  ps1: 'powershell',
  yml: 'yaml',
};

/** Normalizes a Markdown fence or Notebook metadata language without treating it as a filename. */
export function resolveLanguageId(value: string): SyntaxLanguageId {
  const normalized = value.trim().toLowerCase();
  if (normalized in LANGUAGE_LOADERS) return normalized as keyof typeof LANGUAGE_LOADERS;
  return LANGUAGE_ALIASES[normalized] ?? 'text';
}

/** Maps a Workspace path to one shared Monaco and Shiki language identifier. */
export function detectLanguage(path: string): SyntaxLanguageId {
  const filename = path.replaceAll('\\', '/').split('/').at(-1) ?? path;
  if (FILENAMES[filename]) return FILENAMES[filename]!;
  const extension = filename.includes('.') ? filename.split('.').at(-1)?.toLowerCase() : undefined;
  return extension ? (EXTENSIONS[extension] ?? 'text') : 'text';
}

export function editorKind(path: string): 'markdown' | 'mermaid' | 'csv' | 'notebook' | 'text' {
  const extension = path.split('.').at(-1)?.toLowerCase();
  if (extension === 'md' || extension === 'mdx') return 'markdown';
  if (extension === 'mmd' || extension === 'mermaid') return 'mermaid';
  if (extension === 'csv' || extension === 'tsv') return 'csv';
  if (extension === 'ipynb') return 'notebook';
  return 'text';
}

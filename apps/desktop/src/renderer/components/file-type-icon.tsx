import { File01Icon, Folder01Icon } from '@hugeicons/core-free-icons';
import { HugeiconsIcon } from '@hugeicons/react';
import { memo, useInsertionEffect } from 'react';
import astro from '@pierre/vscode-icons/svgs/astro.svg?raw';
import babel from '@pierre/vscode-icons/svgs/babel.svg?raw';
import bash from '@pierre/vscode-icons/svgs/bash-duo.svg?raw';
import biome from '@pierre/vscode-icons/svgs/biome.svg?raw';
import browserslist from '@pierre/vscode-icons/svgs/browserslist-duo.svg?raw';
import bun from '@pierre/vscode-icons/svgs/bun.svg?raw';
import c from '@pierre/vscode-icons/svgs/lang-c.svg?raw';
import claude from '@pierre/vscode-icons/svgs/claude.svg?raw';
import css from '@pierre/vscode-icons/svgs/lang-css-duo.svg?raw';
import database from '@pierre/vscode-icons/svgs/server-duo.svg?raw';
import docker from '@pierre/vscode-icons/svgs/docker.svg?raw';
import eslint from '@pierre/vscode-icons/svgs/eslint.svg?raw';
import file from '@pierre/vscode-icons/svgs/file.svg?raw';
import font from '@pierre/vscode-icons/svgs/font.svg?raw';
import git from '@pierre/vscode-icons/svgs/git.svg?raw';
import go from '@pierre/vscode-icons/svgs/lang-go.svg?raw';
import graphql from '@pierre/vscode-icons/svgs/graphql.svg?raw';
import html from '@pierre/vscode-icons/svgs/lang-html-duo.svg?raw';
import image from '@pierre/vscode-icons/svgs/image-duo.svg?raw';
import javascript from '@pierre/vscode-icons/svgs/lang-javascript-duo.svg?raw';
import json from '@pierre/vscode-icons/svgs/braces.svg?raw';
import markdown from '@pierre/vscode-icons/svgs/lang-markdown.svg?raw';
import mcp from '@pierre/vscode-icons/svgs/mcp.svg?raw';
import nextjs from '@pierre/vscode-icons/svgs/nextjs.svg?raw';
import npm from '@pierre/vscode-icons/svgs/npm.svg?raw';
import oxc from '@pierre/vscode-icons/svgs/oxc.svg?raw';
import postcss from '@pierre/vscode-icons/svgs/postcss.svg?raw';
import prettier from '@pierre/vscode-icons/svgs/prettier.svg?raw';
import python from '@pierre/vscode-icons/svgs/lang-python.svg?raw';
import react from '@pierre/vscode-icons/svgs/react.svg?raw';
import ruby from '@pierre/vscode-icons/svgs/lang-ruby.svg?raw';
import rust from '@pierre/vscode-icons/svgs/lang-rust.svg?raw';
import svelte from '@pierre/vscode-icons/svgs/svelte.svg?raw';
import svg from '@pierre/vscode-icons/svgs/svg.svg?raw';
import svgo from '@pierre/vscode-icons/svgs/svgo.svg?raw';
import swift from '@pierre/vscode-icons/svgs/lang-swift.svg?raw';
import stylelint from '@pierre/vscode-icons/svgs/stylelint.svg?raw';
import table from '@pierre/vscode-icons/svgs/file-table-duo.svg?raw';
import tailwind from '@pierre/vscode-icons/svgs/tailwind.svg?raw';
import terraform from '@pierre/vscode-icons/svgs/terraform.svg?raw';
import typescript from '@pierre/vscode-icons/svgs/lang-typescript-duo.svg?raw';
import vite from '@pierre/vscode-icons/svgs/vite.svg?raw';
import vue from '@pierre/vscode-icons/svgs/vue.svg?raw';
import wasm from '@pierre/vscode-icons/svgs/wasm-duo.svg?raw';
import webpack from '@pierre/vscode-icons/svgs/webpack.svg?raw';
import yml from '@pierre/vscode-icons/svgs/yml.svg?raw';
import zip from '@pierre/vscode-icons/svgs/file-zip-duo.svg?raw';
import zig from '@pierre/vscode-icons/svgs/zig.svg?raw';

import { useTheme } from '../theme/theme-provider';
import { cn } from '@hearth/ui/lib/utils';

const ICON_SPRITE_ID = 'hearth-file-type-icon-sprite';
const ICON_SOURCES = {
  astro,
  babel,
  bash,
  biome,
  browserslist,
  bun,
  c,
  claude,
  css,
  database,
  default: file,
  docker,
  eslint,
  font,
  git,
  go,
  graphql,
  html,
  image,
  javascript,
  json,
  markdown,
  mcp,
  nextjs,
  npm,
  oxc,
  postcss,
  prettier,
  python,
  react,
  ruby,
  rust,
  stylelint,
  svelte,
  svg,
  svgo,
  swift,
  table,
  tailwind,
  terraform,
  typescript,
  vite,
  vue,
  wasm,
  webpack,
  yml,
  zig,
  zip,
} as const;
type IconToken = keyof typeof ICON_SOURCES;

const COLORS: Record<IconToken, readonly [light: string, dark: string]> = {
  astro: ['#a631be', '#d568ea'],
  babel: ['#b89300', '#ffd452'],
  bash: ['#199f43', '#5ecc71'],
  biome: ['#693acf', '#9d6afb'],
  browserslist: ['#d47628', '#ffa359'],
  bun: ['#594c5b', '#9b899d'],
  c: ['#1a85d4', '#69b1ff'],
  claude: ['#d47628', '#ffa359'],
  css: ['#693acf', '#9d6afb'],
  database: ['#a631be', '#d568ea'],
  default: ['#71717a', '#a1a1aa'],
  docker: ['#1a85d4', '#69b1ff'],
  eslint: ['#693acf', '#9d6afb'],
  font: ['#a631be', '#d568ea'],
  git: ['#d95f32', '#ff8c5b'],
  go: ['#1ca1c7', '#68cdf2'],
  graphql: ['#d32a61', '#ff678d'],
  html: ['#d47628', '#ffa359'],
  image: ['#d32a61', '#ff678d'],
  javascript: ['#b89300', '#ffd452'],
  json: ['#d47628', '#ffa359'],
  markdown: ['#16873a', '#5ecc71'],
  mcp: ['#693acf', '#9d6afb'],
  nextjs: ['#3f3f46', '#e4e4e7'],
  npm: ['#d52c36', '#ff6762'],
  oxc: ['#16873a', '#5ecc71'],
  postcss: ['#d52c36', '#ff6762'],
  prettier: ['#178d96', '#64d1db'],
  python: ['#1a85d4', '#69b1ff'],
  react: ['#1ca1c7', '#68cdf2'],
  ruby: ['#d52c36', '#ff6762'],
  rust: ['#d47628', '#ffa359'],
  stylelint: ['#1a85d4', '#69b1ff'],
  svelte: ['#d52c36', '#ff6762'],
  svg: ['#d47628', '#ffa359'],
  svgo: ['#16873a', '#5ecc71'],
  swift: ['#d47628', '#ffa359'],
  table: ['#178d96', '#64d1db'],
  tailwind: ['#1ca1c7', '#68cdf2'],
  terraform: ['#693acf', '#9d6afb'],
  typescript: ['#1a85d4', '#69b1ff'],
  vite: ['#a631be', '#d568ea'],
  vue: ['#16873a', '#5ecc71'],
  wasm: ['#693acf', '#9d6afb'],
  webpack: ['#1a85d4', '#69b1ff'],
  yml: ['#d52c36', '#ff6762'],
  zig: ['#d47628', '#ffa359'],
  zip: ['#d47628', '#ffa359'],
};

const FILE_NAMES: Readonly<Record<string, IconToken>> = {
  'package.json': 'npm',
  'package-lock.json': 'npm',
  'tsconfig.json': 'typescript',
  'bun.lock': 'bun',
  'bun.lockb': 'bun',
  'vite.config.ts': 'vite',
  'vite.config.js': 'vite',
  'tailwind.config.ts': 'tailwind',
  'tailwind.config.js': 'tailwind',
  'next.config.ts': 'nextjs',
  'next.config.js': 'nextjs',
  'webpack.config.ts': 'webpack',
  'webpack.config.js': 'webpack',
  dockerfile: 'docker',
  '.gitignore': 'git',
  '.gitattributes': 'git',
  '.eslintrc': 'eslint',
  '.eslintrc.json': 'eslint',
  'eslint.config.js': 'eslint',
  'eslint.config.mjs': 'eslint',
  '.prettierrc': 'prettier',
  '.prettierrc.json': 'prettier',
  'biome.json': 'biome',
  'biome.jsonc': 'biome',
  '.browserslistrc': 'browserslist',
  '.babelrc': 'babel',
  'babel.config.js': 'babel',
  '.stylelintrc': 'stylelint',
  'postcss.config.js': 'postcss',
  'postcss.config.mjs': 'postcss',
  '.mcp.json': 'mcp',
  'readme.md': 'markdown',
  'agents.md': 'markdown',
  'claude.md': 'claude',
};
const EXTENSIONS: Readonly<Record<string, IconToken>> = {
  astro: 'astro',
  bash: 'bash',
  sh: 'bash',
  zsh: 'bash',
  fish: 'bash',
  css: 'css',
  scss: 'css',
  sass: 'css',
  less: 'css',
  db: 'database',
  sql: 'database',
  sqlite: 'database',
  dockerfile: 'docker',
  ttf: 'font',
  otf: 'font',
  woff: 'font',
  woff2: 'font',
  c: 'c',
  h: 'c',
  cc: 'c',
  cpp: 'c',
  cxx: 'c',
  hpp: 'c',
  go: 'go',
  graphql: 'graphql',
  gql: 'graphql',
  html: 'html',
  htm: 'html',
  png: 'image',
  jpg: 'image',
  jpeg: 'image',
  gif: 'image',
  webp: 'image',
  svg: 'svg',
  js: 'javascript',
  cjs: 'javascript',
  mjs: 'javascript',
  jsx: 'react',
  json: 'json',
  jsonc: 'json',
  jsonl: 'json',
  md: 'markdown',
  mdx: 'markdown',
  py: 'python',
  pyw: 'python',
  pyi: 'python',
  rb: 'ruby',
  rs: 'rust',
  svelte: 'svelte',
  swift: 'swift',
  csv: 'table',
  tsv: 'table',
  xls: 'table',
  xlsx: 'table',
  tf: 'terraform',
  tfvars: 'terraform',
  ts: 'typescript',
  cts: 'typescript',
  mts: 'typescript',
  tsx: 'react',
  vue: 'vue',
  wasm: 'wasm',
  wat: 'wasm',
  yaml: 'yml',
  yml: 'yml',
  zig: 'zig',
  zip: 'zip',
  tar: 'zip',
  gz: 'zip',
  tgz: 'zip',
  bz2: 'zip',
  xz: 'zip',
  rar: 'zip',
  '7z': 'zip',
};

/** Resolves exact filenames before the longest available extension. */
export function resolveFileTypeIcon(path: string): IconToken {
  const fileName = path.replaceAll('\\', '/').split('/').at(-1)?.toLowerCase() ?? '';
  const exact = FILE_NAMES[fileName];
  if (exact) return exact;
  const segments = fileName.split('.');
  for (let index = 1; index < segments.length; index += 1) {
    const token = EXTENSIONS[segments.slice(index).join('.')];
    if (token) return token;
  }
  return 'default';
}

function iconSymbol(token: IconToken): string {
  const body = ICON_SOURCES[token].replace(/^<svg[^>]*>/, '').replace(/<\/svg>\s*$/, '');
  return `<symbol id="hearth-file-type-${token}" viewBox="0 0 16 16">${body}</symbol>`;
}

/** Injects the allowlisted icon sprite once for the current document. */
export function ensureFileTypeIconSprite(): void {
  if (document.getElementById(ICON_SPRITE_ID)) return;
  const host = document.createElement('div');
  host.id = ICON_SPRITE_ID;
  host.setAttribute('aria-hidden', 'true');
  host.style.cssText = 'position:absolute;width:0;height:0;overflow:hidden;pointer-events:none';
  host.innerHTML = `<svg aria-hidden="true">${Object.keys(ICON_SOURCES)
    .map((token) => iconSymbol(token as IconToken))
    .join('')}</svg>`;
  document.body.prepend(host);
}

/** Updates a pooled file icon without replacing its virtualized row. */
export function bindFileTypeIcon(
  element: HTMLElement,
  path: string,
  theme: 'light' | 'dark',
): void {
  const token = resolveFileTypeIcon(path);
  element.style.color = COLORS[token][theme === 'dark' ? 1 : 0];
  element.innerHTML = `<svg aria-hidden="true" viewBox="0 0 16 16" class="size-4"><use href="#hearth-file-type-${token}"></use></svg>`;
}

export const FileTypeIcon = memo(function FileTypeIcon({
  path,
  directory = false,
  className,
}: {
  path: string;
  directory?: boolean;
  className?: string;
}) {
  const { resolvedTheme } = useTheme();
  useInsertionEffect(ensureFileTypeIconSprite, []);
  if (directory)
    return (
      <HugeiconsIcon
        icon={Folder01Icon}
        className={cn('size-4 text-muted-foreground', className)}
        strokeWidth={1.6}
      />
    );
  const token = resolveFileTypeIcon(path);
  return (
    <svg
      aria-hidden="true"
      viewBox="0 0 16 16"
      className={cn('size-4 shrink-0', className)}
      style={{ color: COLORS[token][resolvedTheme === 'dark' ? 1 : 0] }}
    >
      <use href={`#hearth-file-type-${token}`} />
    </svg>
  );
});

/** Converts Markdown language identifiers into filenames understood by the resolver. */
export function fileNameForLanguage(language: string): string {
  const aliases: Record<string, string> = {
    bash: 'sh',
    csharp: 'cs',
    javascript: 'js',
    markdown: 'md',
    plaintext: 'txt',
    python: 'py',
    ruby: 'rb',
    rust: 'rs',
    shell: 'sh',
    shellscript: 'sh',
    typescript: 'ts',
    yaml: 'yml',
  };
  const normalized = language.toLowerCase();
  return `file.${aliases[normalized] ?? normalized}`;
}

export function GenericFileIcon({ className }: { className?: string }) {
  return (
    <HugeiconsIcon
      icon={File01Icon}
      className={cn('size-4 text-muted-foreground', className)}
      strokeWidth={1.6}
    />
  );
}

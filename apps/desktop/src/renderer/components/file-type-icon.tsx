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
import code from '@pierre/vscode-icons/svgs/code-block-duo.svg?raw';
import config from '@pierre/vscode-icons/svgs/gear.svg?raw';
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
import rss from '@pierre/vscode-icons/svgs/rss.svg?raw';
import ruby from '@pierre/vscode-icons/svgs/lang-ruby.svg?raw';
import rust from '@pierre/vscode-icons/svgs/lang-rust.svg?raw';
import sass from '@pierre/vscode-icons/svgs/sass.svg?raw';
import svelte from '@pierre/vscode-icons/svgs/svelte.svg?raw';
import svg from '@pierre/vscode-icons/svgs/svg.svg?raw';
import svgo from '@pierre/vscode-icons/svgs/svgo.svg?raw';
import swift from '@pierre/vscode-icons/svgs/lang-swift.svg?raw';
import stylelint from '@pierre/vscode-icons/svgs/stylelint.svg?raw';
import table from '@pierre/vscode-icons/svgs/file-table-duo.svg?raw';
import tailwind from '@pierre/vscode-icons/svgs/tailwind.svg?raw';
import terraform from '@pierre/vscode-icons/svgs/terraform.svg?raw';
import text from '@pierre/vscode-icons/svgs/file-text-duo.svg?raw';
import typescript from '@pierre/vscode-icons/svgs/lang-typescript-duo.svg?raw';
import vite from '@pierre/vscode-icons/svgs/vite.svg?raw';
import vscode from '@pierre/vscode-icons/svgs/vscode.svg?raw';
import vue from '@pierre/vscode-icons/svgs/vue.svg?raw';
import wasm from '@pierre/vscode-icons/svgs/wasm-duo.svg?raw';
import webpack from '@pierre/vscode-icons/svgs/webpack.svg?raw';
import yml from '@pierre/vscode-icons/svgs/yml.svg?raw';
import zip from '@pierre/vscode-icons/svgs/file-zip-duo.svg?raw';
import zig from '@pierre/vscode-icons/svgs/zig.svg?raw';
// Icons for types the Pierre set does not cover, normalized to 16x16 currentColor.
// Language logos come from Simple Icons (CC0) and Devicon (MIT); see assets/file-icons/README.md.
import audio from '../assets/file-icons/audio.svg?raw';
import build from '../assets/file-icons/build.svg?raw';
import clojure from '../assets/file-icons/clojure.svg?raw';
import csharp from '../assets/file-icons/csharp.svg?raw';
import dart from '../assets/file-icons/dart.svg?raw';
import diff from '../assets/file-icons/diff.svg?raw';
import documentIcon from '../assets/file-icons/document.svg?raw';
import elixir from '../assets/file-icons/elixir.svg?raw';
import elm from '../assets/file-icons/elm.svg?raw';
import erlang from '../assets/file-icons/erlang.svg?raw';
import fsharp from '../assets/file-icons/fsharp.svg?raw';
import globe from '../assets/file-icons/globe.svg?raw';
import groovy from '../assets/file-icons/groovy.svg?raw';
import haskell from '../assets/file-icons/haskell.svg?raw';
import java from '../assets/file-icons/java.svg?raw';
import julia from '../assets/file-icons/julia.svg?raw';
import key from '../assets/file-icons/key.svg?raw';
import kotlin from '../assets/file-icons/kotlin.svg?raw';
import license from '../assets/file-icons/license.svg?raw';
import lock from '../assets/file-icons/lock.svg?raw';
import lua from '../assets/file-icons/lua.svg?raw';
import nim from '../assets/file-icons/nim.svg?raw';
import notebook from '../assets/file-icons/notebook.svg?raw';
import ocaml from '../assets/file-icons/ocaml.svg?raw';
import pdf from '../assets/file-icons/pdf.svg?raw';
import perl from '../assets/file-icons/perl.svg?raw';
import php from '../assets/file-icons/php.svg?raw';
import presentation from '../assets/file-icons/presentation.svg?raw';
import r from '../assets/file-icons/r.svg?raw';
import scala from '../assets/file-icons/scala.svg?raw';
import solidity from '../assets/file-icons/solidity.svg?raw';
import tex from '../assets/file-icons/tex.svg?raw';
import vb from '../assets/file-icons/vb.svg?raw';
import video from '../assets/file-icons/video.svg?raw';
import vim from '../assets/file-icons/vim.svg?raw';
import apl from '../assets/file-icons/apl.svg?raw';
import arduino from '../assets/file-icons/arduino.svg?raw';
import cmake from '../assets/file-icons/cmake.svg?raw';
import coffeescript from '../assets/file-icons/coffeescript.svg?raw';
import cpp from '../assets/file-icons/cpp.svg?raw';
import crystal from '../assets/file-icons/crystal.svg?raw';
import delphi from '../assets/file-icons/delphi.svg?raw';
import dotenv from '../assets/file-icons/dotenv.svg?raw';
import emacs from '../assets/file-icons/emacs.svg?raw';
import fortran from '../assets/file-icons/fortran.svg?raw';
import gleam from '../assets/file-icons/gleam.svg?raw';
import gradle from '../assets/file-icons/gradle.svg?raw';
import haxe from '../assets/file-icons/haxe.svg?raw';
import lisp from '../assets/file-icons/lisp.svg?raw';
import matlab from '../assets/file-icons/matlab.svg?raw';
import maven from '../assets/file-icons/maven.svg?raw';
import nix from '../assets/file-icons/nix.svg?raw';
import objectivec from '../assets/file-icons/objectivec.svg?raw';
import odin from '../assets/file-icons/odin.svg?raw';
import pnpm from '../assets/file-icons/pnpm.svg?raw';
import powershell from '../assets/file-icons/powershell.svg?raw';
import prisma from '../assets/file-icons/prisma.svg?raw';
import purescript from '../assets/file-icons/purescript.svg?raw';
import racket from '../assets/file-icons/racket.svg?raw';
import reason from '../assets/file-icons/reason.svg?raw';
import rescript from '../assets/file-icons/rescript.svg?raw';
import toml from '../assets/file-icons/toml.svg?raw';
import typst from '../assets/file-icons/typst.svg?raw';
import yarn from '../assets/file-icons/yarn.svg?raw';
import zsh from '../assets/file-icons/zsh.svg?raw';

import { useTheme } from '../theme/theme-provider';
import { cn } from '@hearth/ui/lib/utils';

const ICON_SPRITE_ID = 'hearth-file-type-icon-sprite';
const ICON_SOURCES = {
  apl,
  arduino,
  astro,
  audio,
  babel,
  bash,
  biome,
  browserslist,
  build,
  bun,
  c,
  claude,
  clojure,
  cmake,
  code,
  coffeescript,
  config,
  cpp,
  crystal,
  csharp,
  css,
  dart,
  database,
  default: file,
  delphi,
  diff,
  docker,
  document: documentIcon,
  dotenv,
  elixir,
  elm,
  emacs,
  erlang,
  eslint,
  font,
  fortran,
  fsharp,
  git,
  gleam,
  globe,
  go,
  gradle,
  graphql,
  groovy,
  haskell,
  haxe,
  html,
  image,
  java,
  javascript,
  json,
  julia,
  key,
  kotlin,
  license,
  lisp,
  lock,
  lua,
  markdown,
  matlab,
  maven,
  mcp,
  nextjs,
  nim,
  nix,
  notebook,
  npm,
  objectivec,
  ocaml,
  odin,
  oxc,
  pdf,
  perl,
  php,
  pnpm,
  postcss,
  powershell,
  presentation,
  prettier,
  prisma,
  purescript,
  python,
  r,
  racket,
  react,
  reason,
  rescript,
  rss,
  ruby,
  rust,
  sass,
  scala,
  solidity,
  stylelint,
  svelte,
  svg,
  svgo,
  swift,
  table,
  tailwind,
  terraform,
  tex,
  text,
  toml,
  typescript,
  typst,
  vb,
  video,
  vim,
  vite,
  vscode,
  vue,
  wasm,
  webpack,
  yarn,
  yml,
  zig,
  zip,
  zsh,
} as const;
type IconToken = keyof typeof ICON_SOURCES;

// [light, dark] pairs from the Pierre palette (600 / 400 steps).
const GRAY = ['#71717a', '#a1a1aa'] as const;
const RED = ['#d52c36', '#ff6762'] as const;
const VERMILION = ['#d5512f', '#ff8c5b'] as const;
const ORANGE = ['#d47628', '#ffa359'] as const;
const YELLOW = ['#b89300', '#ffd452'] as const;
const GREEN = ['#16873a', '#5ecc71'] as const;
const TEAL = ['#178d96', '#64d1db'] as const;
const CYAN = ['#1ca1c7', '#68cdf2'] as const;
const BLUE = ['#1a85d4', '#69b1ff'] as const;
const INDIGO = ['#693acf', '#9d6afb'] as const;
const PURPLE = ['#a631be', '#d568ea'] as const;
const PINK = ['#d32a61', '#ff678d'] as const;
const BROWN = ['#956b4f', '#c3987b'] as const;
const NEUTRAL = ['#3f3f46', '#e4e4e7'] as const;

const COLORS: Record<IconToken, readonly [light: string, dark: string]> = {
  apl: YELLOW,
  arduino: TEAL,
  astro: PURPLE,
  audio: PURPLE,
  babel: YELLOW,
  bash: ['#199f43', '#5ecc71'],
  biome: INDIGO,
  browserslist: ORANGE,
  build: VERMILION,
  bun: ['#594c5b', '#9b899d'],
  c: BLUE,
  claude: ORANGE,
  clojure: GREEN,
  cmake: BLUE,
  code: ORANGE,
  coffeescript: BROWN,
  config: GRAY,
  cpp: BLUE,
  crystal: NEUTRAL,
  csharp: PURPLE,
  css: INDIGO,
  dart: CYAN,
  database: PURPLE,
  default: GRAY,
  delphi: RED,
  diff: GREEN,
  docker: BLUE,
  document: BLUE,
  dotenv: YELLOW,
  elixir: PURPLE,
  elm: CYAN,
  emacs: PURPLE,
  erlang: RED,
  eslint: INDIGO,
  font: PURPLE,
  fortran: PURPLE,
  fsharp: CYAN,
  git: ['#d95f32', '#ff8c5b'],
  gleam: PINK,
  globe: CYAN,
  go: CYAN,
  gradle: TEAL,
  graphql: PINK,
  groovy: CYAN,
  haskell: INDIGO,
  haxe: ORANGE,
  html: ORANGE,
  image: PINK,
  java: VERMILION,
  javascript: YELLOW,
  json: ORANGE,
  julia: PURPLE,
  key: YELLOW,
  kotlin: INDIGO,
  license: YELLOW,
  lisp: INDIGO,
  lock: BROWN,
  lua: BLUE,
  markdown: GREEN,
  matlab: ORANGE,
  maven: VERMILION,
  mcp: INDIGO,
  nextjs: NEUTRAL,
  nim: YELLOW,
  nix: BLUE,
  notebook: ORANGE,
  npm: RED,
  objectivec: BLUE,
  ocaml: ORANGE,
  odin: BLUE,
  oxc: GREEN,
  pdf: RED,
  perl: BLUE,
  php: INDIGO,
  pnpm: ORANGE,
  postcss: RED,
  powershell: BLUE,
  presentation: ORANGE,
  prettier: TEAL,
  prisma: NEUTRAL,
  purescript: NEUTRAL,
  python: BLUE,
  r: BLUE,
  racket: RED,
  react: CYAN,
  reason: RED,
  rescript: RED,
  rss: ORANGE,
  ruby: RED,
  rust: ORANGE,
  sass: PINK,
  scala: RED,
  solidity: GRAY,
  stylelint: BLUE,
  svelte: RED,
  svg: ORANGE,
  svgo: GREEN,
  swift: ORANGE,
  table: TEAL,
  tailwind: CYAN,
  terraform: INDIGO,
  tex: TEAL,
  text: GRAY,
  toml: BROWN,
  typescript: BLUE,
  typst: CYAN,
  vb: BLUE,
  video: RED,
  vim: GREEN,
  vite: PURPLE,
  vscode: BLUE,
  vue: GREEN,
  wasm: INDIGO,
  webpack: BLUE,
  yarn: BLUE,
  yml: RED,
  zig: ORANGE,
  zip: ORANGE,
  zsh: GREEN,
};

/** Exact, lower-cased file names. */
const FILE_NAMES: Readonly<Record<string, IconToken>> = {
  'package.json': 'npm',
  'package-lock.json': 'npm',
  'npm-shrinkwrap.json': 'npm',
  '.npmrc': 'npm',
  '.npmignore': 'npm',
  'bun.lock': 'bun',
  'bun.lockb': 'bun',
  'bunfig.toml': 'bun',
  'yarn.lock': 'yarn',
  'pnpm-lock.yaml': 'pnpm',
  'cargo.lock': 'lock',
  'gemfile.lock': 'lock',
  'poetry.lock': 'lock',
  'composer.lock': 'lock',
  'pipfile.lock': 'lock',
  'flake.lock': 'nix',
  'deno.lock': 'lock',
  'uv.lock': 'lock',
  'pnpm-workspace.yaml': 'pnpm',
  dockerfile: 'docker',
  containerfile: 'docker',
  '.dockerignore': 'docker',
  'compose.yml': 'docker',
  'compose.yaml': 'docker',
  '.gitignore': 'git',
  '.gitattributes': 'git',
  '.gitmodules': 'git',
  '.gitkeep': 'git',
  '.mailmap': 'git',
  '.git-blame-ignore-revs': 'git',
  '.eslintrc': 'eslint',
  '.eslintignore': 'eslint',
  '.prettierrc': 'prettier',
  '.prettierignore': 'prettier',
  '.browserslistrc': 'browserslist',
  '.babelrc': 'babel',
  '.stylelintrc': 'stylelint',
  '.stylelintignore': 'stylelint',
  '.oxlintrc.json': 'oxc',
  '.oxfmtrc.json': 'oxc',
  '.mcp.json': 'mcp',
  'readme.md': 'markdown',
  'agents.md': 'markdown',
  'claude.md': 'claude',
  'claude.local.md': 'claude',
  'go.mod': 'go',
  'go.sum': 'go',
  'go.work': 'go',
  'cargo.toml': 'rust',
  'rust-toolchain': 'rust',
  'rust-toolchain.toml': 'rust',
  'pyproject.toml': 'python',
  pipfile: 'python',
  '.python-version': 'python',
  gemfile: 'ruby',
  rakefile: 'ruby',
  '.ruby-version': 'ruby',
  'composer.json': 'php',
  'pubspec.yaml': 'dart',
  'mix.exs': 'elixir',
  'build.gradle': 'gradle',
  'build.gradle.kts': 'gradle',
  'settings.gradle': 'gradle',
  'settings.gradle.kts': 'gradle',
  'pom.xml': 'maven',
  makefile: 'build',
  gnumakefile: 'build',
  justfile: 'build',
  'cmakelists.txt': 'cmake',
  'meson.build': 'build',
  build: 'build',
  'build.bazel': 'build',
  workspace: 'build',
  procfile: 'config',
  '.editorconfig': 'config',
  '.nvmrc': 'config',
  '.node-version': 'config',
  '.tool-versions': 'config',
  '.envrc': 'key',
  license: 'license',
  licence: 'license',
  copying: 'license',
  notice: 'license',
  unlicense: 'license',
  '.zshrc': 'zsh',
  '.zprofile': 'zsh',
  '.bashrc': 'bash',
  '.bash_profile': 'bash',
  '.profile': 'bash',
  id_rsa: 'key',
  id_ed25519: 'key',
  id_ecdsa: 'key',
  known_hosts: 'key',
  authorized_keys: 'key',
  '.yarnrc': 'yarn',
  '.yarnrc.yml': 'yarn',
  '.pnpmfile.cjs': 'pnpm',
  'flake.nix': 'nix',
  'default.nix': 'nix',
  'shell.nix': 'nix',
  gradlew: 'gradle',
  'gradlew.bat': 'gradle',
  'gradle.properties': 'gradle',
  mvnw: 'maven',
  'mvnw.cmd': 'maven',
  'cmakepresets.json': 'cmake',
  '.zshenv': 'zsh',
  '.zlogin': 'zsh',
  '.emacs': 'emacs',
  'gleam.toml': 'gleam',
  'shard.yml': 'crystal',
  'rescript.json': 'rescript',
  'bsconfig.json': 'rescript',
  'spago.dhall': 'purescript',
  'spago.yaml': 'purescript',
  'schema.prisma': 'prisma',
  'typst.toml': 'typst',
};

/** Lower-cased file-name stems that also match `<stem>.<anything>` (e.g. `vite.config.mts`). */
const FILE_NAME_PREFIXES: ReadonlyArray<readonly [prefix: string, token: IconToken]> = [
  ['tsconfig', 'typescript'],
  ['jsconfig', 'javascript'],
  ['vite.config', 'vite'],
  ['vitest.config', 'vite'],
  ['vitest.workspace', 'vite'],
  ['tailwind.config', 'tailwind'],
  ['next.config', 'nextjs'],
  ['webpack.config', 'webpack'],
  ['eslint.config', 'eslint'],
  ['.eslintrc', 'eslint'],
  ['prettier.config', 'prettier'],
  ['.prettierrc', 'prettier'],
  ['biome', 'biome'],
  ['babel.config', 'babel'],
  ['.babelrc', 'babel'],
  ['postcss.config', 'postcss'],
  ['stylelint.config', 'stylelint'],
  ['.stylelintrc', 'stylelint'],
  ['svgo.config', 'svgo'],
  ['astro.config', 'astro'],
  ['svelte.config', 'svelte'],
  ['dockerfile', 'docker'],
  ['containerfile', 'docker'],
  ['docker-compose', 'docker'],
  ['.env', 'dotenv'],
  ['license', 'license'],
  ['licence', 'license'],
  ['copying', 'license'],
  ['requirements', 'python'],
  ['makefile', 'build'],
];

const EXTENSIONS: Readonly<Record<string, IconToken>> = {
  // Web and JavaScript
  astro: 'astro',
  js: 'javascript',
  cjs: 'javascript',
  mjs: 'javascript',
  es6: 'javascript',
  jsx: 'react',
  ts: 'typescript',
  cts: 'typescript',
  mts: 'typescript',
  tsx: 'react',
  vue: 'vue',
  svelte: 'svelte',
  html: 'html',
  htm: 'html',
  xhtml: 'html',
  hbs: 'html',
  handlebars: 'html',
  mustache: 'html',
  ejs: 'html',
  pug: 'html',
  jade: 'html',
  njk: 'html',
  liquid: 'html',
  twig: 'html',
  jinja: 'html',
  jinja2: 'html',
  j2: 'html',
  erb: 'ruby',
  css: 'css',
  less: 'css',
  styl: 'css',
  stylus: 'css',
  pcss: 'postcss',
  postcss: 'postcss',
  scss: 'sass',
  sass: 'sass',
  wasm: 'wasm',
  wat: 'wasm',
  graphql: 'graphql',
  graphqls: 'graphql',
  gql: 'graphql',
  http: 'globe',
  rest: 'globe',
  url: 'globe',
  webloc: 'globe',
  // Shell
  bash: 'bash',
  sh: 'bash',
  zsh: 'zsh',
  fish: 'bash',
  ksh: 'bash',
  ps1: 'powershell',
  psm1: 'powershell',
  psd1: 'powershell',
  bat: 'bash',
  cmd: 'bash',
  command: 'bash',
  // Systems and general-purpose languages
  c: 'c',
  h: 'c',
  cc: 'cpp',
  cpp: 'cpp',
  'c++': 'cpp',
  cxx: 'cpp',
  hh: 'cpp',
  hpp: 'cpp',
  hxx: 'cpp',
  ino: 'arduino',
  m: 'objectivec',
  mm: 'objectivec',
  cs: 'csharp',
  csx: 'csharp',
  csproj: 'csharp',
  sln: 'csharp',
  fs: 'fsharp',
  fsi: 'fsharp',
  fsx: 'fsharp',
  fsproj: 'fsharp',
  vb: 'vb',
  vbs: 'vb',
  vbproj: 'vb',
  go: 'go',
  rs: 'rust',
  zig: 'zig',
  swift: 'swift',
  java: 'java',
  class: 'java',
  jsp: 'java',
  kt: 'kotlin',
  kts: 'kotlin',
  scala: 'scala',
  sc: 'scala',
  sbt: 'scala',
  groovy: 'groovy',
  gvy: 'groovy',
  gradle: 'gradle',
  py: 'python',
  pyw: 'python',
  pyi: 'python',
  pyx: 'python',
  ipynb: 'notebook',
  rb: 'ruby',
  rake: 'ruby',
  gemspec: 'ruby',
  php: 'php',
  phtml: 'php',
  pl: 'perl',
  pm: 'perl',
  pod: 'perl',
  lua: 'lua',
  luau: 'lua',
  r: 'r',
  rmd: 'r',
  dart: 'dart',
  ex: 'elixir',
  exs: 'elixir',
  heex: 'elixir',
  eex: 'elixir',
  erl: 'erlang',
  hrl: 'erlang',
  hs: 'haskell',
  lhs: 'haskell',
  cabal: 'haskell',
  ml: 'ocaml',
  mli: 'ocaml',
  clj: 'clojure',
  cljs: 'clojure',
  cljc: 'clojure',
  edn: 'clojure',
  elm: 'elm',
  nim: 'nim',
  nims: 'nim',
  nimble: 'nim',
  jl: 'julia',
  sol: 'solidity',
  vim: 'vim',
  vimrc: 'vim',
  proto: 'code',
  thrift: 'code',
  asm: 'code',
  s: 'code',
  lisp: 'lisp',
  el: 'emacs',
  scm: 'code',
  rkt: 'racket',
  cr: 'crystal',
  d: 'code',
  v: 'code',
  sv: 'code',
  vhd: 'code',
  nix: 'nix',
  // Data and configuration
  json: 'json',
  jsonc: 'json',
  jsonl: 'json',
  json5: 'json',
  ndjson: 'json',
  geojson: 'json',
  webmanifest: 'json',
  map: 'json',
  har: 'json',
  yaml: 'yml',
  yml: 'yml',
  toml: 'toml',
  ini: 'config',
  cfg: 'config',
  conf: 'config',
  config: 'config',
  properties: 'config',
  plist: 'config',
  editorconfig: 'config',
  xml: 'code',
  xsd: 'code',
  xsl: 'code',
  xslt: 'code',
  rss: 'rss',
  atom: 'rss',
  'code-workspace': 'vscode',
  vsix: 'vscode',
  tf: 'terraform',
  tfvars: 'terraform',
  tfstate: 'terraform',
  hcl: 'terraform',
  dockerfile: 'docker',
  db: 'database',
  sql: 'database',
  sqlite: 'database',
  sqlite3: 'database',
  db3: 'database',
  prisma: 'prisma',
  dump: 'database',
  parquet: 'database',
  csv: 'table',
  tsv: 'table',
  xls: 'table',
  xlsx: 'table',
  ods: 'table',
  numbers: 'table',
  lock: 'lock',
  env: 'dotenv',
  pem: 'key',
  key: 'key',
  pub: 'key',
  crt: 'key',
  cer: 'key',
  csr: 'key',
  der: 'key',
  p12: 'key',
  pfx: 'key',
  jks: 'key',
  keystore: 'key',
  gpg: 'key',
  asc: 'key',
  sig: 'key',
  mk: 'build',
  mak: 'build',
  cmake: 'cmake',
  ninja: 'build',
  bazel: 'build',
  bzl: 'build',
  // Documents
  md: 'markdown',
  mdx: 'markdown',
  markdown: 'markdown',
  mdc: 'markdown',
  txt: 'text',
  text: 'text',
  log: 'text',
  out: 'text',
  rst: 'text',
  adoc: 'text',
  asciidoc: 'text',
  org: 'text',
  nfo: 'text',
  srt: 'text',
  vtt: 'text',
  tex: 'tex',
  ltx: 'tex',
  sty: 'tex',
  cls: 'tex',
  bib: 'tex',
  pdf: 'pdf',
  doc: 'document',
  docx: 'document',
  odt: 'document',
  rtf: 'document',
  pages: 'document',
  epub: 'document',
  ppt: 'presentation',
  pptx: 'presentation',
  odp: 'presentation',
  patch: 'diff',
  diff: 'diff',
  rej: 'diff',
  orig: 'diff',
  // Media
  png: 'image',
  jpg: 'image',
  jpeg: 'image',
  jfif: 'image',
  gif: 'image',
  webp: 'image',
  avif: 'image',
  apng: 'image',
  bmp: 'image',
  tif: 'image',
  tiff: 'image',
  heic: 'image',
  heif: 'image',
  ico: 'image',
  icns: 'image',
  cur: 'image',
  psd: 'image',
  ai: 'image',
  eps: 'image',
  sketch: 'image',
  fig: 'image',
  xcf: 'image',
  raw: 'image',
  dng: 'image',
  svg: 'svg',
  mp3: 'audio',
  wav: 'audio',
  ogg: 'audio',
  oga: 'audio',
  flac: 'audio',
  aac: 'audio',
  m4a: 'audio',
  opus: 'audio',
  aif: 'audio',
  aiff: 'audio',
  wma: 'audio',
  mid: 'audio',
  midi: 'audio',
  caf: 'audio',
  mp4: 'video',
  m4v: 'video',
  mov: 'video',
  webm: 'video',
  mkv: 'video',
  avi: 'video',
  wmv: 'video',
  flv: 'video',
  mpg: 'video',
  mpeg: 'video',
  '3gp': 'video',
  ogv: 'video',
  ttf: 'font',
  otf: 'font',
  woff: 'font',
  woff2: 'font',
  eot: 'font',
  ttc: 'font',
  // Archives and binaries
  zip: 'zip',
  tar: 'zip',
  gz: 'zip',
  tgz: 'zip',
  bz2: 'zip',
  xz: 'zip',
  zst: 'zip',
  lz: 'zip',
  lzma: 'zip',
  rar: 'zip',
  '7z': 'zip',
  jar: 'zip',
  war: 'zip',
  ear: 'zip',
  aar: 'zip',
  apk: 'zip',
  ipa: 'zip',
  dmg: 'zip',
  iso: 'zip',
  pkg: 'zip',
  deb: 'zip',
  rpm: 'zip',
  asar: 'zip',
  crx: 'zip',
  xpi: 'zip',
  whl: 'zip',
  nupkg: 'zip',
  ipp: 'cpp',
  tpp: 'cpp',
  mlx: 'matlab',
  mat: 'matlab',
  apl: 'apl',
  scrbl: 'racket',
  lsp: 'lisp',
  cl: 'lisp',
  asd: 'lisp',
  elc: 'emacs',
  coffee: 'coffeescript',
  cson: 'coffeescript',
  litcoffee: 'coffeescript',
  purs: 'purescript',
  res: 'rescript',
  resi: 'rescript',
  re: 'reason',
  rei: 'reason',
  gleam: 'gleam',
  f: 'fortran',
  for: 'fortran',
  f77: 'fortran',
  f90: 'fortran',
  f95: 'fortran',
  f03: 'fortran',
  f08: 'fortran',
  hx: 'haxe',
  hxml: 'haxe',
  odin: 'odin',
  typ: 'typst',
  pas: 'delphi',
  dpr: 'delphi',
  dpk: 'delphi',
  lpr: 'delphi',
  dfm: 'delphi',
};

/** Resolves exact filenames, then filename stems, then the longest available extension. */
export function resolveFileTypeIcon(path: string): IconToken {
  const fileName = path.replaceAll('\\', '/').split('/').at(-1)?.toLowerCase() ?? '';
  const exact = FILE_NAMES[fileName];
  if (exact) return exact;
  for (const [prefix, token] of FILE_NAME_PREFIXES) {
    if (fileName === prefix || fileName.startsWith(`${prefix}.`)) return token;
  }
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

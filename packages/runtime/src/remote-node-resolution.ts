import { posix, win32 } from 'node:path';

export interface RemoteNodeToolchain {
  nodePath: string;
  npmPath: string;
  version: string;
  npmVersion: string;
  abi: string;
}
export type RemoteNodePlatform = { platform: 'darwin' | 'linux' | 'win32'; arch: 'x64' | 'arm64' };

export function quotePosix(value: string): string {
  return `'${value.replaceAll("'", "'\\''")}'`;
}
export function quotePowerShell(value: string): string {
  return `'${value.replaceAll("'", "''")}'`;
}
export function remotePowerShell(script: string): string {
  return `powershell.exe -NoLogo -NoProfile -NonInteractive -EncodedCommand ${Buffer.from(script, 'utf16le').toString('base64')}`;
}

const TOOLCHAIN_PROBE = `const {DatabaseSync}=require('node:sqlite');const db=new DatabaseSync(':memory:');db.exec('CREATE TABLE probe(value INTEGER)');db.prepare('SELECT 1').get();db.close();console.log('HEARTH_NODE_TOOLCHAIN '+JSON.stringify({nodePath:process.execPath,version:process.version,abi:process.versions.modules,platform:process.platform,arch:process.arch}));`;

/** Checks version, architecture, SQLite, and npm under the same PATH used for deployment. */
export async function resolveRemoteNode(
  host: RemoteNodePlatform,
  run: (script: string, timeoutMs: number) => Promise<string>,
): Promise<RemoteNodeToolchain | undefined> {
  const windows = host.platform === 'win32';
  // SSH exec inherits the account shell, which may not understand POSIX syntax.
  const execute = (script: string, timeoutMs: number) =>
    run(windows ? script : `/bin/sh -c ${quotePosix(script)}`, timeoutMs);
  const list = windows
    ? remotePowerShell(
        `$cmd = Get-Command node.exe -ErrorAction SilentlyContinue; if ($cmd) { Write-Output $cmd.Source }; foreach ($p in @((Join-Path $env:ProgramFiles 'nodejs/node.exe'), (Join-Path $env:LOCALAPPDATA 'Programs/nodejs/node.exe'), (Join-Path $env:USERPROFILE '.volta/bin/node.exe'))) { if (Test-Path -LiteralPath $p -PathType Leaf) { Write-Output $p } }`,
      )
    : `command -v node 2>/dev/null; for p in /usr/local/bin/node /usr/bin/node /opt/homebrew/bin/node "$HOME/.local/bin/node" "$HOME/.nvm"/versions/node/*/bin/node "\${NVM_DIR:-$HOME/.nvm}"/versions/node/*/bin/node "$HOME/.fnm/aliases/default/bin/node" "$HOME/.fnm"/node-versions/*/installation/bin/node "$HOME/.local/share/fnm"/node-versions/*/installation/bin/node "$HOME/.local/share/mise/shims/node" "$HOME/.local/share/mise"/installs/node/*/bin/node "\${MISE_DATA_DIR:-$HOME/.local/share/mise}"/installs/node/*/bin/node "$HOME/.asdf/shims/node" "$HOME/.asdf"/installs/nodejs/*/bin/node "$HOME/.volta/bin/node" /usr/local/n/versions/node/*/bin/node; do if test -x "$p"; then printf '%s\\n' "$p"; fi; done; true`;
  const candidates = new Set<string>();
  try {
    for (const path of (await execute(list, 8_000)).split(/\r?\n/))
      if (path.trim()) candidates.add(path.trim());
  } catch {
    /* Automatic deployment remains available when discovery fails. */
  }
  const probe = async (candidate: string): Promise<RemoteNodeToolchain | undefined> => {
    if (
      candidate.length > 4096 ||
      /[\r\n\0]/.test(candidate) ||
      !(windows ? win32.isAbsolute(candidate) : posix.isAbsolute(candidate))
    )
      return;
    const script = windows
      ? remotePowerShell(
          `$env:PATH = ${quotePowerShell(win32.dirname(candidate))} + ';' + $env:PATH; & ${quotePowerShell(candidate)} -e ${quotePowerShell(TOOLCHAIN_PROBE)}; if ($LASTEXITCODE -ne 0) { exit 1 }; $npm = Get-Command npm.cmd -ErrorAction SilentlyContinue; if (!$npm) { exit 1 }; Write-Output ('HEARTH_NPM_PATH ' + $npm.Source); Write-Output 'HEARTH_NPM_VERSION'; & $npm.Source --version; exit $LASTEXITCODE`,
        )
      : `export PATH=${quotePosix(posix.dirname(candidate))}:"$PATH"; ${quotePosix(candidate)} -e ${quotePosix(TOOLCHAIN_PROBE)} && npm_path=$(command -v npm) && test -n "$npm_path" && printf 'HEARTH_NPM_PATH %s\\nHEARTH_NPM_VERSION\\n' "$npm_path" && "$npm_path" --version`;
    try {
      const lines = (await execute(script, 8_000)).split(/\r?\n/);
      const nodeLine = lines.find((line) => line.startsWith('HEARTH_NODE_TOOLCHAIN '));
      const npmPath = lines.find((line) => line.startsWith('HEARTH_NPM_PATH '))?.slice(16);
      const npmVersion = lines[lines.indexOf('HEARTH_NPM_VERSION') + 1]?.trim();
      if (!nodeLine || !npmPath || !npmVersion || !/^\d+\.\d+\.\d+$/.test(npmVersion)) return;
      const node = JSON.parse(nodeLine.slice(22));
      const version =
        typeof node.version === 'string' ? /^v(\d+)\.(\d+)\.(\d+)$/.exec(node.version) : null;
      if (
        !version ||
        +version[1]! < 22 ||
        (+version[1]! === 22 && +version[2]! < 19) ||
        node.platform !== host.platform ||
        node.arch !== host.arch ||
        typeof node.abi !== 'string' ||
        !/^\d+$/.test(node.abi)
      )
        return;
      for (const path of [node.nodePath, npmPath])
        if (
          typeof path !== 'string' ||
          path.length > 4096 ||
          /[\r\n\0]/.test(path) ||
          !(windows ? win32.isAbsolute(path) : posix.isAbsolute(path))
        )
          return;
      return { nodePath: node.nodePath, version: node.version, abi: node.abi, npmPath, npmVersion };
    } catch {
      return;
    }
  };
  for (const candidate of [...candidates].slice(0, 32)) {
    const result = await probe(candidate);
    if (result) return result;
  }
  if (!windows) {
    try {
      const output = await execute(`"\${SHELL:-/bin/sh}" -lc 'command -v node'`, 8_000);
      for (const candidate of output.split(/\r?\n/).slice(-8)) {
        if (candidates.has(candidate.trim())) continue;
        const result = await probe(candidate.trim());
        if (result) return result;
      }
    } catch {
      /* Missing or interactive shell configuration cannot block automatic deployment. */
    }
  }
}

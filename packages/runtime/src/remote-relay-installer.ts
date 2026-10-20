import { REMOTE_RELAY_PROBE_SCRIPT } from './remote-relay-probe.ts';
import {
  resolveRemoteNode,
  quotePosix,
  quotePowerShell,
  remotePowerShell,
} from './remote-node-resolution.ts';
import { createHash, randomUUID } from 'node:crypto';
import { mkdir, readFile, writeFile, rename, rm } from 'node:fs/promises';
import { join, posix } from 'node:path';
import type { Duplex } from 'node:stream';
import type { SshTransport } from './ssh-transport.ts';
import { RemoteRpcClient } from './remote-rpc-client.ts';
import { REMOTE_NODE_ARTIFACTS, REMOTE_NODE_VERSION } from './remote-node-artifacts.ts';
import { HearthRuntimeError } from './errors.ts';

type RemotePlatform = { platform: 'darwin' | 'linux' | 'win32'; arch: 'x64' | 'arm64' };
const MAX_ARTIFACT_BYTES = 100 * 1024 * 1024;

/** Reads bounded command output and keeps install progress off the binary relay channel. */
async function command(
  transport: SshTransport,
  text: string,
  input?: Buffer,
  timeoutMs = 120_000,
): Promise<string> {
  const channel = await transport.exec(text);
  return new Promise((resolve, reject) => {
    let output = '';
    let settled = false;
    const finish = (error?: Error): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (error) reject(error);
      else resolve(output);
    };
    const timer = setTimeout(() => {
      finish(
        new HearthRuntimeError('REMOTE_SETUP_TIMEOUT', 'The remote setup command timed out.', true),
      );
      channel.destroy();
    }, timeoutMs);
    channel.on('data', (bytes: Buffer) => {
      output += bytes;
      if (Buffer.byteLength(output) > 64 * 1024) {
        finish(new Error('Remote setup output exceeds its limit.'));
        channel.destroy();
      }
    });
    channel.once('error', finish);
    channel.once('end', () => finish());
    channel.once('close', () => finish());
    if (input) channel.end(input);
    else channel.end();
  });
}

/** Removes credential-shaped values before returning package manager output to the desktop. */
function redactInstallDiagnostics(value: string): string {
  return value
    .replace(/(https?:\/\/)[^\s/@]+(?::[^\s/@]*)?@/gi, '$1[redacted]@')
    .replace(/((?:_authToken|_auth|password|token|secret)\s*[=:]\s*)[^\s]+/gi, '$1[redacted]')
    .replace(/(Bearer\s+)[A-Za-z0-9._~+\/-]+/gi, '$1[redacted]');
}

export class RemoteRelayInstaller {
  private readonly assetsPath: string;
  private readonly cachePath: string;
  constructor(assetsPath: string, cachePath: string) {
    this.assetsPath = assetsPath;
    this.cachePath = cachePath;
  }

  async attach(transport: SshTransport): Promise<RemoteRpcClient> {
    const manifest = JSON.parse(await readFile(join(this.assetsPath, 'manifest.json'), 'utf8')) as {
      buildId?: unknown;
    };
    if (typeof manifest.buildId !== 'string' || !/^[0-9a-f]{64}$/.test(manifest.buildId))
      throw new Error('Invalid SSH relay build manifest.');
    const buildId = manifest.buildId;
    const remote = await this.detect(transport);
    const existing = await this.probe(transport, remote);
    if (existing) {
      existing.buildCompatible = existing.hello?.buildId === buildId;
      if (existing.buildCompatible || !existing.hello?.capabilities.includes('relay-lifecycle'))
        return existing;
      try {
        const retired = await existing.request('sshRelay.stopIfIdle', {}, { timeoutMs: 30_000 });
        if (!retired.stopped) return existing;
        // The reply precedes endpoint cleanup. Do not reconnect to the retiring incarnation.
        await new Promise<void>((resolve, reject) => {
          const timer = setTimeout(
            () =>
              reject(
                new HearthRuntimeError(
                  'REMOTE_SERVICE_UNRESPONSIVE',
                  'The remote service did not finish shutting down.',
                  true,
                ),
              ),
            5_000,
          );
          existing.onClose(() => {
            clearTimeout(timer);
            resolve();
          });
          if (existing.isClosed) {
            clearTimeout(timer);
            resolve();
          }
        });
      } catch (error) {
        existing.close();
        throw error;
      }
    }
    const existingNode = await resolveRemoteNode(remote, (script, timeoutMs) =>
      command(transport, script, undefined, timeoutMs),
    );
    // SSH exec uses the account shell; all POSIX deployment stages need the same explicit shell.
    const shellCommand = (script: string): string =>
      remote.platform === 'win32' ? script : `/bin/sh -c ${quotePosix(script)}`;
    // Native dependencies are isolated when the host changes Node version, ABI, or installation.
    const releaseId = existingNode
      ? `${buildId}-${createHash('sha256').update(JSON.stringify(existingNode)).digest('hex').slice(0, 16)}`
      : buildId;
    const key = `${remote.platform}-${remote.arch}` as keyof typeof REMOTE_NODE_ARTIFACTS;
    const artifact = REMOTE_NODE_ARTIFACTS[key];
    if (!artifact)
      throw new HearthRuntimeError(
        'REMOTE_PLATFORM_UNSUPPORTED',
        'This SSH platform or architecture is not supported.',
      );
    let posixRoot = `"$HOME/.hearth/relay-releases/${releaseId}"`;
    let winRoot = `$root = Join-Path $env:USERPROFILE '.hearth/relay-releases/${releaseId}';`;
    const nodeDirectory = artifact.file.replace(/\.(tar\.gz|zip)$/, '');
    let posixNode = existingNode
      ? quotePosix(existingNode.nodePath)
      : `${posixRoot}/${nodeDirectory}/bin/node`;
    const winNode = existingNode
      ? quotePowerShell(existingNode.nodePath)
      : `Join-Path $root '${nodeDirectory}/node.exe'`;
    const probe =
      remote.platform === 'win32'
        ? remotePowerShell(
            `${winRoot} if (Test-Path (Join-Path $root 'ready')) { Write-Output 'HEARTH_RELAY_READY' }`,
          )
        : `test -f ${posixRoot}/ready && echo HEARTH_RELAY_READY`;
    let installed = '';
    try {
      installed = await command(transport, shellCommand(probe));
    } catch {
      /* A missing release is installed below. */
    }
    if (!installed.split(/\r?\n/).includes('HEARTH_RELAY_READY')) {
      const releaseRoot = posixRoot;
      const releaseWinRoot = winRoot;
      const stageId = `${releaseId}-${randomUUID()}`;
      posixRoot = `"$HOME/.hearth/relay-releases/${stageId}"`;
      winRoot = `$root = Join-Path $env:USERPROFILE '.hearth/relay-releases/${stageId}';`;
      posixNode = existingNode
        ? quotePosix(existingNode.nodePath)
        : `${posixRoot}/${nodeDirectory}/bin/node`;
      const archive = existingNode ? undefined : await this.download(artifact);
      const files = [
        ...(archive ? [artifact.file] : []),
        'relay.mjs',
        'package.json',
        'package-lock.json',
      ];
      for (const name of files) {
        const bytes =
          name === artifact.file ? archive! : await readFile(join(this.assetsPath, name));
        if (bytes.length > MAX_ARTIFACT_BYTES)
          throw new Error('Remote relay artifact exceeds its size limit.');
        const upload =
          remote.platform === 'win32'
            ? remotePowerShell(
                `${winRoot} New-Item -ItemType Directory -Force $root | Out-Null; $file = [System.IO.File]::Open((Join-Path $root '${name}'), 'Create', 'Write'); try { [Console]::OpenStandardInput().CopyTo($file) } finally { $file.Dispose() }; Write-Output 'HEARTH_UPLOAD_OK'`,
              )
            : `umask 077; mkdir -p ${posixRoot} && cat > ${posixRoot}/${name} && echo HEARTH_UPLOAD_OK`;
        if (
          !(await command(transport, shellCommand(upload), bytes))
            .split(/\r?\n/)
            .includes('HEARTH_UPLOAD_OK')
        )
          throw new HearthRuntimeError(
            'REMOTE_UPLOAD_FAILED',
            'Could not upload the SSH relay artifact.',
          );
      }
      const setup =
        remote.platform === 'win32'
          ? remotePowerShell(
              `${winRoot} $ErrorActionPreference='Stop'; ${existingNode ? '' : `if ((Get-FileHash (Join-Path $root '${artifact.file}') -Algorithm SHA256).Hash.ToLower() -ne '${artifact.sha256}') { throw 'Invalid archive checksum' }; Expand-Archive -Path (Join-Path $root '${artifact.file}') -DestinationPath $root -Force; `} $node = ${winNode}; $env:PATH = (Split-Path $node) + ';' + $env:PATH; Set-Location $root; & $node --version *> (Join-Path $root 'install.log'); if ($LASTEXITCODE -ne 0) { Write-Output 'HEARTH_NODE_START_FAILED'; exit 0 }; ${existingNode ? `& ${quotePowerShell(existingNode.npmPath)}` : `& $node (Join-Path $root '${nodeDirectory}/node_modules/npm/bin/npm-cli.js')`} ci --omit=dev --no-audit --no-fund --loglevel=error *>> (Join-Path $root 'install.log'); if ($LASTEXITCODE -ne 0) { throw 'Relay dependency installation failed' }; & $node -e "require('node-pty');require('@parcel/watcher');require('node:sqlite');" *>> (Join-Path $root 'install.log'); if ($LASTEXITCODE -ne 0) { throw 'Relay native modules unavailable' }; & $node (Join-Path $root 'relay.mjs') --check *>> (Join-Path $root 'install.log'); if ($LASTEXITCODE -ne 0) { throw 'Relay bundle could not start' }; New-Item -ItemType File -Force (Join-Path $root 'ready') | Out-Null; Write-Output 'HEARTH_INSTALL_OK'`,
            )
          : `set -e; umask 077; cd ${posixRoot}; ${existingNode ? '' : `actual=$(if command -v sha256sum >/dev/null 2>&1; then sha256sum '${artifact.file}'; else shasum -a 256 '${artifact.file}'; fi); test \"\${actual%% *}\" = '${artifact.sha256}'; tar -xzf '${artifact.file}'; `} export PATH=${existingNode ? quotePosix(posix.dirname(existingNode.nodePath)) : `${posixRoot}/${nodeDirectory}/bin`}:"$PATH"; ${posixNode} --version >install.log 2>&1 || { echo HEARTH_NODE_START_FAILED; exit 0; }; ${existingNode ? quotePosix(existingNode.npmPath) : `${posixNode} ${posixRoot}/${nodeDirectory}/lib/node_modules/npm/bin/npm-cli.js`} ci --omit=dev --no-audit --no-fund --loglevel=error >>install.log 2>&1; ${posixNode} -e "require('node-pty');require('@parcel/watcher');require('node:sqlite');" >>install.log 2>&1; ${posixNode} relay.mjs --check >>install.log 2>&1; touch ready; echo HEARTH_INSTALL_OK`;
      let setupOutput = '';
      let setupError: unknown;
      try {
        setupOutput = await command(transport, shellCommand(setup), undefined, 600_000);
      } catch (error) {
        if (error instanceof HearthRuntimeError && error.code === 'REMOTE_SETUP_TIMEOUT')
          throw error;
        setupError = error;
      }
      if (!setupOutput.split(/\r?\n/).includes('HEARTH_INSTALL_OK')) {
        const installLogPath = `~/.hearth/relay-releases/${stageId}/install.log`;
        let diagnostics = '';
        try {
          diagnostics = await command(
            transport,
            shellCommand(
              remote.platform === 'win32'
                ? remotePowerShell(
                    `${winRoot} $file = Join-Path $root 'install.log'; if (Test-Path $file) { $text = (Get-Content $file -Tail 80) -join [Environment]::NewLine; Write-Output $text.Substring([Math]::Max(0, $text.Length - 8192)) }`,
                  )
                : `if test -f ${posixRoot}/install.log; then tail -c 8192 ${posixRoot}/install.log; fi`,
            ),
          );
        } catch {
          /* Preserve the install failure if the diagnostics channel is unavailable. */
        }
        const excerpt = redactInstallDiagnostics(diagnostics).trim();
        if (setupError && !excerpt) throw setupError;
        const incompatibleSystem =
          remote.platform === 'linux' &&
          /version ['`](?:GLIBC(?:XX)?_|CXXABI_)[^\r\n]+not found/.test(excerpt);
        const nodeStartFailed = setupOutput.split(/\r?\n/).includes('HEARTH_NODE_START_FAILED');
        const code = incompatibleSystem
          ? 'REMOTE_SYSTEM_INCOMPATIBLE'
          : nodeStartFailed
            ? 'REMOTE_NODE_START_FAILED'
            : 'REMOTE_SETUP_FAILED';
        const message = incompatibleSystem
          ? `The SSH host cannot run ${existingNode ? existingNode.version : `Node ${REMOTE_NODE_VERSION}`}. Linux requires glibc >= 2.28 and libstdc++ >= 6.0.25 (GLIBCXX_3.4.25). Use a supported host operating system.`
          : nodeStartFailed
            ? 'The selected SSH Node runtime could not start.'
            : 'Could not install SSH relay dependencies.';
        throw new HearthRuntimeError(
          code,
          `${message} Log: ${installLogPath}${excerpt ? `\n${excerpt}` : ''}`,
          false,
          undefined,
          { installLogPath, ...(excerpt ? { diagnostics: excerpt } : {}) },
        );
      }
      // csh performs history expansion before starting /bin/sh; avoid literal ! in the command.
      const promote =
        remote.platform === 'win32'
          ? remotePowerShell(
              `${winRoot} $final = Join-Path $env:USERPROFILE '.hearth/relay-releases/${releaseId}'; try { [System.IO.Directory]::Move($root, $final) } catch { if (!(Test-Path (Join-Path $final 'ready'))) { throw }; Remove-Item -Recurse -Force $root }; Write-Output 'HEARTH_RELEASE_OK'`,
            )
          : `${posixNode} -e 'const fs=require("node:fs");const [stage,final]=process.argv.slice(1);try{fs.renameSync(stage,final)}catch(error){if(fs.existsSync(final+"/ready")===false)throw error;fs.rmSync(stage,{recursive:true,force:true})}' ${posixRoot} ${releaseRoot} && echo HEARTH_RELEASE_OK`;
      if (!(await command(transport, shellCommand(promote))).includes('HEARTH_RELEASE_OK'))
        throw new HearthRuntimeError(
          'REMOTE_SETUP_FAILED',
          'Could not commit the SSH relay release.',
        );
      posixRoot = releaseRoot;
      winRoot = releaseWinRoot;
      posixNode = existingNode
        ? quotePosix(existingNode.nodePath)
        : `${posixRoot}/${nodeDirectory}/bin/node`;
    }
    const launch =
      remote.platform === 'win32'
        ? remotePowerShell(
            `${winRoot} $node = ${winNode}; $env:PATH = (Split-Path $node) + ';' + $env:PATH; & $node (Join-Path $root 'relay.mjs') --bridge`,
          )
        : `export PATH=${existingNode ? quotePosix(posix.dirname(existingNode.nodePath)) : `${posixRoot}/${nodeDirectory}/bin`}:"$PATH"; exec ${posixNode} ${posixRoot}/relay.mjs --bridge`;
    const channel = await transport.exec(shellCommand(launch));
    const client = new RemoteRpcClient(channel, 70_000);
    let hello;
    try {
      hello = await client.ready;
      await client.checkHealth();
    } catch (error) {
      client.close();
      throw error;
    }
    if (hello.platform !== remote.platform || hello.arch !== remote.arch) {
      client.close();
      throw new HearthRuntimeError(
        'REMOTE_RELAY_INCOMPATIBLE',
        'The remote service platform does not match this SSH host.',
      );
    }
    client.buildCompatible = hello.buildId === buildId;
    return client;
  }

  /** Attempts a read-only attach before requiring a new toolchain or deploying dependencies. */
  private async probe(
    transport: SshTransport,
    remote: RemotePlatform,
  ): Promise<RemoteRpcClient | undefined> {
    const locate =
      remote.platform === 'win32'
        ? remotePowerShell(
            `if (-not (Test-Path (Join-Path $env:USERPROFILE '.hearth/remote/relay.token'))) { return }
function Select-Node($candidate) {
  if (-not $candidate -or -not (Test-Path -LiteralPath $candidate -PathType Leaf)) { return $false }
  try {
    & $candidate --input-type=commonjs -e 'require("node:net");require("node:crypto")' *> $null
    return $LASTEXITCODE -eq 0
  } catch { return $false }
}
$file = Join-Path $env:USERPROFILE '.hearth/remote/relay-node'
if (Test-Path $file) {
  $saved = (Get-Content -LiteralPath $file -Raw).Trim()
  if (Select-Node $saved) { Write-Output $saved; return }
}
foreach ($node in @(Get-ChildItem (Join-Path $env:USERPROFILE '.hearth/relay-releases/*/node-*/node.exe') -ErrorAction SilentlyContinue)) {
  if (Select-Node $node.FullName) { Write-Output $node.FullName; return }
}
$cmd = Get-Command node -ErrorAction SilentlyContinue
if ($cmd -and (Select-Node $cmd.Source)) { Write-Output $cmd.Source }`,
          )
        : `/bin/sh -c ${quotePosix(
            [
              'if test -f "$HOME/.hearth/remote/relay.token"; then :; else exit; fi;',
              // A saved executable may disappear after a host toolchain upgrade.
              `select_node() { test -n "$1" && test -x "$1" && "$1" --input-type=commonjs -e 'require("node:net");require("node:crypto")' >/dev/null 2>&1; };`,
              'if test -f "$HOME/.hearth/remote/relay-node"; then saved=$(cat "$HOME/.hearth/remote/relay-node"); if select_node "$saved"; then printf "%s\\n" "$saved"; exit; fi; fi;',
              'for file in "$HOME"/.hearth/relay-releases/*/node-*/bin/node; do if select_node "$file"; then printf "%s\\n" "$file"; exit; fi; done;',
              'node=$(command -v node 2>/dev/null || true); if select_node "$node"; then printf "%s\\n" "$node"; fi; true',
            ].join(' '),
          )}`;
    const node = (await command(transport, locate)).trim();
    if (!node) return undefined;
    if (node.includes('\n') || node.includes('\r'))
      throw new HearthRuntimeError(
        'REMOTE_NODE_INVALID',
        'The saved remote executable path is invalid.',
      );
    const probeScript = `eval(Buffer.from('${Buffer.from(REMOTE_RELAY_PROBE_SCRIPT).toString('base64')}', 'base64').toString())`;
    const launch =
      remote.platform === 'win32'
        ? remotePowerShell(
            `& ${quotePowerShell(node)} --input-type=commonjs -e ${quotePowerShell(probeScript)}`,
          )
        : `/bin/sh -c ${quotePosix(`exec ${quotePosix(node)} --input-type=commonjs -e ${quotePosix(probeScript)}`)}`;
    const client = new RemoteRpcClient(await transport.exec(launch), 15_000);
    try {
      const hello = await client.ready;
      if (hello.platform !== remote.platform || hello.arch !== remote.arch)
        throw new HearthRuntimeError(
          'REMOTE_RELAY_INCOMPATIBLE',
          'The remote service platform does not match this SSH host.',
        );
      await client.checkHealth();
      return client;
    } catch (error) {
      client.close();
      if (error instanceof HearthRuntimeError && error.code === 'REMOTE_SERVICE_ABSENT')
        return undefined;
      throw new HearthRuntimeError(
        'REMOTE_SERVICE_UNRESPONSIVE',
        'The remote service is not responding. Existing sessions have been preserved.',
        true,
        undefined,
        { reason: error instanceof Error ? error.message : String(error) },
      );
    }
  }

  private async detect(transport: SshTransport): Promise<RemotePlatform> {
    let output = '';
    try {
      output = await command(transport, 'uname -sm');
    } catch {
      /* Windows OpenSSH normally uses cmd.exe. */
    }
    const match = /^(Linux|Darwin) (x86_64|aarch64|arm64)\s*$/m.exec(output);
    if (match)
      return {
        platform: match[1] === 'Darwin' ? 'darwin' : 'linux',
        arch: match[2] === 'x86_64' ? 'x64' : 'arm64',
      };
    const windows = await command(
      transport,
      remotePowerShell(
        "Write-Output ('HEARTH_WINDOWS_' + [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString())",
      ),
    );
    if (windows.includes('HEARTH_WINDOWS_X64')) return { platform: 'win32', arch: 'x64' };
    throw new HearthRuntimeError(
      'REMOTE_PLATFORM_UNSUPPORTED',
      'The SSH host platform is unsupported.',
    );
  }

  private async download(artifact: { file: string; sha256: string }): Promise<Buffer> {
    await mkdir(this.cachePath, { recursive: true, mode: 0o700 });
    const path = join(this.cachePath, artifact.file);
    try {
      const bytes = await readFile(path);
      if (
        bytes.length <= MAX_ARTIFACT_BYTES &&
        createHash('sha256').update(bytes).digest('hex') === artifact.sha256
      )
        return bytes;
    } catch {
      /* Missing or invalid cache entries are downloaded again. */
    }
    const response = await fetch(
      `https://nodejs.org/dist/v${REMOTE_NODE_VERSION}/${artifact.file}`,
      { signal: AbortSignal.timeout(120_000), redirect: 'error' },
    );
    if (!response.ok || !response.body)
      throw new HearthRuntimeError(
        'REMOTE_NODE_DOWNLOAD_FAILED',
        'Could not download the pinned remote Node runtime.',
      );
    const chunks: Buffer[] = [];
    let size = 0;
    const reader = response.body.getReader();
    try {
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        size += value.length;
        if (size > MAX_ARTIFACT_BYTES) {
          await reader.cancel();
          throw new Error('Remote Node download exceeds its size limit.');
        }
        chunks.push(Buffer.from(value));
      }
    } finally {
      reader.releaseLock();
    }
    const bytes = Buffer.concat(chunks);
    if (createHash('sha256').update(bytes).digest('hex') !== artifact.sha256)
      throw new HearthRuntimeError(
        'REMOTE_NODE_CHECKSUM_INVALID',
        'The remote Node runtime checksum does not match.',
      );
    const temporary = `${path}.${randomUUID()}`;
    try {
      await writeFile(temporary, bytes, { flag: 'wx', mode: 0o600 });
      await rename(temporary, path);
    } finally {
      await rm(temporary, { force: true });
    }
    return bytes;
  }
}

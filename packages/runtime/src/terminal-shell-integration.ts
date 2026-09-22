import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { basename, dirname, join } from 'node:path';

export type LocalShellKind = 'zsh' | 'bash' | 'fish' | 'powershell' | 'cmd' | 'unknown';

export interface LocalShellLaunch {
  kind: LocalShellKind;
  args: string[];
  environment: Record<string, string>;
  commandMarkers: boolean;
  integrationRoot: string;
  continuationValue: string;
  originalZdotdirPresent: boolean;
}

/** Resolves one local shell launch while keeping shell-specific startup details behind this Module. */
export function prepareLocalShellLaunch(
  shellPath: string,
  integrationRoot: string,
  inheritedEnvironment: Record<string, string> = {},
  platform: NodeJS.Platform = process.platform,
): LocalShellLaunch {
  const name = basename(shellPath).toLowerCase();
  const kind = localShellKind(name);
  try {
    ensureIntegrationFiles(integrationRoot, kind);
  } catch {
    // Shell integration is optional; an unavailable data directory must not block the Terminal.
    return plainShellLaunch(kind, integrationRoot, platform);
  }
  if (kind === 'zsh') {
    const originalZdotdir = inheritedEnvironment.ZDOTDIR ?? process.env.ZDOTDIR;
    return {
      kind,
      args: ['-l'],
      environment: {
        ZDOTDIR: join(integrationRoot, 'zsh'),
        HEARTH_ORIGINAL_ZDOTDIR_PRESENT: originalZdotdir === undefined ? '0' : '1',
        HEARTH_ORIGINAL_ZDOTDIR: originalZdotdir ?? '',
      },
      commandMarkers: true,
      integrationRoot,
      continuationValue: originalZdotdir ?? '',
      originalZdotdirPresent: originalZdotdir !== undefined,
    };
  }
  if (kind === 'bash') {
    return {
      kind,
      args: ['--rcfile', join(integrationRoot, 'bash', 'rcfile'), '-i'],
      environment: {},
      commandMarkers: false,
      integrationRoot,
      continuationValue: '',
      originalZdotdirPresent: false,
    };
  }
  if (kind === 'fish') {
    const integrationPath = join(integrationRoot, 'fish', 'init.fish');
    return {
      kind,
      args: [
        '-l',
        '-C',
        'source "$HEARTH_FISH_INTEGRATION_PATH"; set -e HEARTH_FISH_INTEGRATION_PATH',
      ],
      environment: { HEARTH_FISH_INTEGRATION_PATH: integrationPath },
      commandMarkers: true,
      integrationRoot,
      continuationValue: integrationPath,
      originalZdotdirPresent: false,
    };
  }
  if (kind === 'powershell') {
    const encoded = encodePowerShellCommand(POWERSHELL_INTEGRATION);
    return {
      kind,
      args: ['-NoLogo', '-NoExit', '-EncodedCommand', encoded],
      environment: {},
      commandMarkers: true,
      integrationRoot,
      continuationValue: encoded,
      originalZdotdirPresent: false,
    };
  }
  if (kind === 'cmd') {
    const inheritedPrompt = inheritedEnvironment.PROMPT ?? process.env.PROMPT ?? '$P$G';
    const prompt = `$E]133;D$E\\$E]133;A$E\\$E]7;file://localhost/$P$E\\${inheritedPrompt}`;
    return {
      kind,
      args: [],
      environment: { PROMPT: prompt },
      commandMarkers: false,
      integrationRoot,
      continuationValue: prompt,
      originalZdotdirPresent: false,
    };
  }
  return plainShellLaunch(kind, integrationRoot, platform);
}

function plainShellLaunch(
  kind: LocalShellKind,
  integrationRoot: string,
  platform: NodeJS.Platform,
): LocalShellLaunch {
  return {
    kind,
    args: platform === 'win32' ? [] : ['-l'],
    environment: {},
    commandMarkers: false,
    integrationRoot,
    continuationValue: '',
    originalZdotdirPresent: false,
  };
}

function localShellKind(name: string): LocalShellKind {
  if (name === 'zsh') return 'zsh';
  if (name === 'bash') return 'bash';
  if (name === 'fish') return 'fish';
  if (name === 'powershell.exe' || name === 'pwsh.exe' || name === 'powershell' || name === 'pwsh')
    return 'powershell';
  if (name === 'cmd.exe' || name === 'cmd') return 'cmd';
  return 'unknown';
}

/** Materializes stable shell startup files without touching any user-owned configuration. */
function ensureIntegrationFiles(root: string, kind: LocalShellKind): void {
  const files =
    kind === 'zsh'
      ? [
          {
            path: join(root, 'zsh', '.hearth-shell-wrapper'),
            content: 'Hearth-managed zsh startup wrapper.\n',
          },
          { path: join(root, 'zsh', '.zshenv'), content: ZSH_INTEGRATION },
        ]
      : kind === 'bash'
        ? [{ path: join(root, 'bash', 'rcfile'), content: BASH_INTEGRATION }]
        : kind === 'fish'
          ? [{ path: join(root, 'fish', 'init.fish'), content: FISH_INTEGRATION }]
          : [];
  for (const file of files) {
    mkdirSync(dirname(file.path), { recursive: true });
    if (!existsSync(file.path) || readFileSync(file.path, 'utf8') !== file.content) {
      writeFileSync(file.path, file.content, { mode: 0o600 });
    }
  }
}

const ZSH_INTEGRATION = `if [[ "\${HEARTH_ORIGINAL_ZDOTDIR_PRESENT:-0}" == 1 && ! -f "\${HEARTH_ORIGINAL_ZDOTDIR}/.hearth-shell-wrapper" ]]; then
  builtin export ZDOTDIR="$HEARTH_ORIGINAL_ZDOTDIR"
else
  builtin unset ZDOTDIR
fi
builtin unset HEARTH_ORIGINAL_ZDOTDIR HEARTH_ORIGINAL_ZDOTDIR_PRESENT
__hearth_osc133_precmd() {
  local exit_code=$?
  if [[ -n "\${__hearth_in_command:-}" ]]; then
    builtin printf "\\033]133;D;%s\\007" "$exit_code"
    builtin unset __hearth_in_command
  fi
  builtin printf "\\033]133;A\\007"
}
__hearth_osc133_preexec() {
  builtin printf "\\033]133;C\\007"
  builtin typeset -g __hearth_in_command=1
}
__hearth_deferred_init() {
  builtin emulate -L zsh
  (( $+_hearth_deferred_init_done )) && return 0
  builtin typeset -g _hearth_deferred_init_done=1
  builtin typeset -ga precmd_functions preexec_functions
  precmd_functions=(\${precmd_functions:/__hearth_deferred_init/__hearth_osc133_precmd})
  preexec_functions=(__hearth_osc133_preexec \${preexec_functions[@]})
  __hearth_osc133_precmd
  builtin unfunction __hearth_deferred_init
}
{
  builtin typeset _hearth_user_zshenv="\${ZDOTDIR-$HOME}/.zshenv"
  [[ ! -r "$_hearth_user_zshenv" ]] || builtin source -- "$_hearth_user_zshenv"
} always {
  builtin unset _hearth_user_zshenv
  builtin typeset -ga precmd_functions
  (( \${precmd_functions[(Ie)__hearth_deferred_init]} )) || precmd_functions+=(__hearth_deferred_init)
}
`;

const BASH_INTEGRATION = `[[ -f /etc/profile ]] && source /etc/profile
if [[ -f "$HOME/.bash_profile" ]]; then
  source "$HOME/.bash_profile"
elif [[ -f "$HOME/.bash_login" ]]; then
  source "$HOME/.bash_login"
elif [[ -f "$HOME/.profile" ]]; then
  source "$HOME/.profile"
fi
__hearth_original_prompt_command=("\${PROMPT_COMMAND[@]}")
__hearth_seen_prompt=0
__hearth_osc133_prompt() {
  local exit_code=$?
  if [[ "$__hearth_seen_prompt" == 1 ]]; then
    printf "\\033]133;D;%s\\007" "$exit_code"
  fi
  __hearth_seen_prompt=1
  printf "\\033]133;A\\007"
  local command
  for command in "\${__hearth_original_prompt_command[@]}"; do
    [[ -z "$command" ]] || eval "$command"
  done
  return "$exit_code"
}
PROMPT_COMMAND=__hearth_osc133_prompt
`;

const FISH_INTEGRATION = `function __hearth_osc133_preexec --on-event fish_preexec
  builtin printf '\\033]133;C\\007'
end
function __hearth_osc133_postexec --on-event fish_postexec
  set -l exit_code $status
  builtin printf '\\033]133;D;%s\\007' $exit_code
  builtin printf '\\033]133;A\\007'
end
`;

const POWERSHELL_INTEGRATION = `$esc = [char]27
$bel = [char]7
$Global:__HearthOsc133 = @{
  OriginalPrompt = $function:prompt
  OriginalReadLine = $function:PSConsoleHostReadLine
  SeenPrompt = $false
}
function Global:prompt {
  $failed = [int](!$global:?)
  $result = ''
  if ($Global:__HearthOsc133.SeenPrompt) { $result += "$esc]133;D;$failed$bel" }
  $Global:__HearthOsc133.SeenPrompt = $true
  $result += "$esc]133;A$bel"
  if ($Global:__HearthOsc133.OriginalPrompt) { $result += & $Global:__HearthOsc133.OriginalPrompt }
  return $result
}
function Global:PSConsoleHostReadLine {
  if ($Global:__HearthOsc133.OriginalReadLine) {
    $line = & $Global:__HearthOsc133.OriginalReadLine
  } else {
    $line = [Microsoft.PowerShell.PSConsoleReadLine]::ReadLine($host.Runspace, $ExecutionContext)
  }
  [Console]::Write("$esc]133;C$bel")
  return $line
}
`;

function encodePowerShellCommand(source: string): string {
  return Buffer.from(source, 'utf16le').toString('base64');
}

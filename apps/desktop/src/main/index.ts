import { PowerPreferencesPatchSchema } from '@hearth/contracts';
import { PowerService } from './power-service';
import { PowerAgentObserver } from './power-agent-observer';
import { readPowerPreferences, writePowerPreferences } from './power-preferences';
import { GitExportPatchInputSchema, TurnChangesInputSchema } from '@hearth/contracts';
import { SkillsCliHost } from './skills-cli';
import {
  McpListInputSchema,
  McpAuthorizeInputSchema,
  McpAddInputSchema,
  McpSetEnabledInputSchema,
  McpEditReadInputSchema,
  McpEditReleaseInputSchema,
  McpEditUpdateInputSchema,
  McpEditRetryInputSchema,
  McpRemoveInputSchema,
} from '@hearth/contracts';
import {
  ChatBranchInputSchema,
  ChatVersionSelectInputSchema,
  ChatEditDraftInputSchema,
} from '@hearth/contracts';
import { SshPortForwardSchema } from '@hearth/contracts';
import { randomUUID } from 'node:crypto';
import {
  ExecutionHostSchema,
  RuntimeRequestSchema,
  REMOTE_PROVIDER_LOGIN_TIMEOUT_MS,
} from '@hearth/contracts';
import { createNativeFontCatalog } from './system-fonts';
import { WebsiteFaviconInputSchema, WebsiteTitleInputSchema } from '@hearth/contracts';
import { SshPromptAnswerSchema } from '@hearth/contracts';
import {
  RemoteProjectAddInputSchema,
  RemoteProjectDirectoryInputSchema,
  ProjectHostBindInputSchema,
  ProjectHostBindingIdSchema,
} from '@hearth/contracts';
import { restartManagedRuntime, ResourceManagementQueue } from './runtime-restart';
import { prepareRuntimeForceKill } from './runtime-process-tree';
import { BrowserShortcutPolicySchema } from '@hearth/contracts';
import {
  app,
  BrowserWindow,
  clipboard,
  dialog,
  ipcMain,
  Menu,
  MessageChannelMain,
  nativeImage,
  nativeTheme,
  powerMonitor,
  powerSaveBlocker,
  screen,
  session,
  shell,
  safeStorage,
  utilityProcess,
} from 'electron';
import { execFile, spawn } from 'node:child_process';
import { AgentHistoryReadSchema } from '@hearth/contracts';
import { ChatActionSchema } from '@hearth/contracts';
import { mkdirSync } from 'node:fs';
import { ExternalFileAccessController } from './external-file-access';
import {
  ExternalFileOpenInputSchema,
  ExternalPathInspectInputSchema,
  ExternalFileAccessInputSchema,
  ExternalApplicationIdSchema,
} from '@hearth/contracts';
import { mkdtemp, open as openFile, readFile, realpath, rm, stat, rename } from 'node:fs/promises';
import { homedir, tmpdir } from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';
import started from 'electron-squirrel-startup';
import { createApplicationResourceSampler } from './application-resource-sampler';

import {
  ApplicationSessionSchema,
  DesktopLocaleSchema,
  FileEntryNameSchema,
  isRuntimeReadyEvent,
  OpenWithApplicationInputSchema,
  ProjectAddInputSchema,
  ProjectCloneInputSchema,
  ProjectCreateInputSchema,
  ProjectIconReadInputSchema,
  ProjectIdSchema,
  ProjectUpdateInputSchema,
  ScriptCreateInputSchema,
  ScriptIdSchema,
  ScriptRunInputSchema,
  ScriptUpdateInputSchema,
  ProviderApplicationSettingsPatchSchema,
  ProviderAccountMutationInputSchema,
  ProviderAccountSelectionInputSchema,
  ProviderAccountTargetInputSchema,
  ProviderAccountUsageRefreshInputSchema,
  CodexResetCreditConsumeInputSchema,
  ProviderBackgroundActivitySchema,
  ProviderInstanceIdSchema,
  ProviderMaintenancePrepareInputSchema,
  ProviderSkillCreatePersonalInputSchema,
  ProviderSkillSetEnabledInputSchema,
  ProviderSettingsPatchSchema,
  SshConnectionProfileIdSchema,
  SshTargetCreateSchema,
  SshPasswordlessStartSchema,
  SshPasswordlessOperationSchema,
  SshTargetUpdateSchema,
  TerminalAckDataParamsSchema,
  TerminalCloseGuardParamsSchema,
  TerminalCloseParamsSchema,
  TerminalClearParamsSchema,
  TerminalCloseTabParamsSchema,
  TerminalCreateParamsSchema,
  TerminalProviderTabCreateInputSchema,
  TerminalGetSnapshotParamsSchema,
  TerminalListParamsSchema,
  TerminalClassifyLinkTargetParamsSchema,
  TerminalResolveLinkTargetParamsSchema,
  TerminalResizeParamsSchema,
  TerminalReadyParamsSchema,
  TerminalSetVisibilityParamsSchema,
  TerminalSignalParamsSchema,
  TerminalWriteParamsSchema,
  TerminalAnnotationDraftParamsSchema,
  TerminalClipboardImageParamsSchema,
  WorkspaceIdSchema,
  WorkspaceCreateInputSchema,
  WorkspaceReferenceSearchInputSchema,
  WorkspaceRemoveInputSchema,
  WorkspaceUpdateInputSchema,
  WorkspaceSessionSchema,
  FileDiskBaselineSchema,
  FileRelativePathSchema,
  FilePreviewOpenInputSchema,
  FilePreviewReadInputSchema,
  FilePreviewCloseInputSchema,
  FileSearchInputSchema,
  type DesktopLocale,
  type FileOperationFailureReason,
  type RuntimeInstanceId,
  type WorkspaceId,
  GitBranchActionInputSchema,
  GitBranchesInputSchema,
  GitBranchDivergenceInputSchema,
  GitChangeInputSchema,
  GitCommitInputSchema,
  GitCompareInputSchema,
  GitDiffSourceSchema,
  GitHistoryContextInputSchema,
  GitHistoryInputSchema,
  GitHistoryScopeSchema,
  GitRecoveryInputSchema,
  GitRefSchema,
  GitRemoteActionInputSchema,
  GitTagCreateInputSchema,
  GenerateCommitMessageInputSchema,
  ApprovalResponseInputSchema,
  ChatDraftUpdateInputSchema,
  ChatSendInputSchema,
  ChatSubmissionKeySchema,
  ChatSubmissionRestoreInputSchema,
  ChatQueueActionInputSchema,
  ChatThreadConfigurationInputSchema,
  ChatThreadReadInputSchema,
  ChatAgentActionInputSchema,
  ChatAgentDetailInputSchema,
  ChatAgentWatchInputSchema,
  TerminalAgentManageInputSchema,
  ChatManageInputSchema,
  ArchivedChatDeleteInputSchema,
  ChatTabOpenInputSchema,
  ChatTabCreateInputSchema,
  ChatEmptyTabMoveInputSchema,
  ProviderHistoryImportInputSchema,
  ProviderHistoryListInputSchema,
  ProviderHistoryPreviewInputSchema,
  ChatThreadStatesInputSchema,
  BrowserGuestCommandSchema,
  BrowserGuestRegistrationSchema,
  BrowserFrameReadyInputSchema,
  BrowserCaptureOptionsSchema,
  BrowserPickInputSchema,
  BrowserAnnotationThemeSchema,
  BrowserTabIdSchema,
  ThreadIdSchema,
  UserInputResponseSchema,
  SystemNotificationRequestSchema,
} from '@hearth/contracts';
import { RuntimeClient, RuntimeRequestError } from './runtime-client';
import { changeMainLocale, initializeMainI18n, mainI18n } from '../i18n/main';
import { NotificationService } from './notification-service';
import {
  resolveDefaultProjectParentDirectory,
  resolveHearthDataRoot,
  resolveHearthWorkRoot,
} from './data-root';
import { WorkspaceWatchRegistry } from './file-watch-registry';
import { writeNativeFileClipboard } from './native-file-clipboard';
import { installPrivilegedNavigationPolicy } from './privileged-navigation';
import {
  CLIPBOARD_TEXT_MAX_BYTES,
  createClipboardReadResult,
  measureClipboardTextBytes,
} from '../clipboard-text';
import { readMacApplicationIconDataUrl } from './external-application-icons';
import { ExternalApplicationHost } from './external-applications';
import { RendererRecoveryPolicy, type RendererExitReason } from './renderer-recovery';
import { describeTerminalApplication } from './terminal-application-identity';
import {
  TerminalLinkAccessController,
  type TerminalLinkConfirmation,
  type TerminalLinkTargetMetadata,
} from './terminal-link-access';
import { resolveTerminalLinkLocale, terminalLinkMessages } from './terminal-link-messages';
import { readWindowState, writeWindowState, type WindowSize } from './window-size';
import { matchesPendingCloseRequest, resolveWindowCloseAction } from './window-close-decision';
import { isAllowedBrowserGuestUrl, isAllowedBrowserPartition } from './browser-guest-policy';
import { BrowserGuestManager } from './browser-guest-manager';
import { createApplicationMenuTemplate } from './application-menu';
import { installNativeTextContextMenu } from './native-text-context-menu';
import { resolveRuntimeModuleSearchPath } from './runtime-module-search-path';
import { sanitizeRuntimeEnvironment } from './runtime-environment';

declare const MAIN_WINDOW_VITE_DEV_SERVER_URL: string;
declare const MAIN_WINDOW_VITE_NAME: string;

type ApplicationIconTheme = 'light' | 'dark';

const APPLICATION_ICON_BASE_NAMES: Record<ApplicationIconTheme, string> = {
  light: 'Hearth',
  dark: 'Hearth-dark',
};
let applicationIconTheme: ApplicationIconTheme = 'light';
let runtimeProcess: Electron.UtilityProcess | undefined;
let runtimeClient: RuntimeClient | undefined;
let mainWindow: BrowserWindow | undefined;
const notificationService = new NotificationService((target) => {
  if (!mainWindow || mainWindow.isDestroyed()) return;
  if (mainWindow.isMinimized()) mainWindow.restore();
  mainWindow.show();
  mainWindow.focus();
  mainWindow.webContents.send('hearth:notification:activated', target);
}, resolveApplicationIconPath);
let restartTimer: ReturnType<typeof setTimeout> | undefined;
let runtimeStabilityTimer: ReturnType<typeof setTimeout> | undefined;
let restartAttempt = 0;
let quitting = false;
const skillsCliHosts = new Set<SkillsCliHost>();
let quitCompleted = false;
let rendererCloseApproved = false;
let rendererReady = false;
let mcpRendererReady = false;
let rendererProcessGone = false;
let closeRequestSequence = 0;
let pendingCloseRequest:
  { requestId: number; isQuitting: boolean; acknowledged: boolean } | undefined;
let quitRendererAckTimer: ReturnType<typeof setTimeout> | undefined;
let activeRuntimeInstanceId: RuntimeInstanceId | undefined;
let desktopLocale: DesktopLocale = 'en';
const runtimeWaiters = new Set<(client: RuntimeClient) => void>();
const fileWatchRegistry = new WorkspaceWatchRegistry();
const gitWatchRegistry = new WorkspaceWatchRegistry();
const runtimeFileWatchedWorkspaces = new Set<WorkspaceId>();
const runtimeFileWatchStarts = new Map<WorkspaceId, Promise<void>>();
const runtimeGitWatchedWorkspaces = new Set<WorkspaceId>();
const runtimeGitWatchStarts = new Map<WorkspaceId, Promise<void>>();
const boundWatchOwners = new Set<number>();
let runtimeReadyCount = 0;
let powerService: PowerService | undefined;
const powerAgents = new PowerAgentObserver((count, failed) =>
  powerService?.setWorkingCount(count, failed),
);
let hostSuspended = false;
let hostLocked = false;
let hostLowPower = false;
let hostThermalState: 'unknown' | 'nominal' | 'fair' | 'serious' | 'critical' = 'unknown';
// Readiness is only considered stable after the runtime survives startup work.
const RUNTIME_STABLE_AFTER_MS = 30_000;

/** Sends current host constraints to the Runtime without coupling it to Electron. */
function updateProviderHostPower(): void {
  void runtimeClient
    ?.request('provider.hostPower.update', {
      suspended: hostSuspended,
      locked: hostLocked,
      lowPower: hostLowPower,
      thermalState: hostThermalState,
    })
    .catch(() => null);
}
// A second Renderer failure inside this window requires an explicit user decision.
const RENDERER_RECOVERY_WINDOW_MS = 60_000;
const QUIT_RENDERER_ACK_TIMEOUT_MS = 10_000;

/** Clears the active close handshake and its application-quit deadline. */
function clearPendingCloseRequest(): void {
  pendingCloseRequest = undefined;
  if (quitRendererAckTimer) clearTimeout(quitRendererAckTimer);
  quitRendererAckTimer = undefined;
}

/** Requests a Renderer-owned close decision and bounds only an unacknowledged application quit. */
function requestRendererClose(isQuitting: boolean): void {
  const window = mainWindow;
  if (!window || window.isDestroyed()) return;
  if (pendingCloseRequest?.isQuitting === isQuitting) return;
  clearPendingCloseRequest();
  const requestId = ++closeRequestSequence;
  pendingCloseRequest = { requestId, isQuitting, acknowledged: false };
  window.webContents.send('hearth:lifecycle:before-close', {
    requestId,
    isQuitting,
  });
  if (!isQuitting) return;
  quitRendererAckTimer = setTimeout(() => {
    const pending = pendingCloseRequest;
    if (!pending || pending.requestId !== requestId || pending.acknowledged) return;
    clearPendingCloseRequest();
    rendererCloseApproved = true;
    if (!window.isDestroyed()) window.destroy();
    app.quit();
  }, QUIT_RENDERER_ACK_TIMEOUT_MS);
  quitRendererAckTimer.unref?.();
}
const EXTERNAL_APPLICATION_COMMAND_TIMEOUT_MS = 5_000;
const EXTERNAL_APPLICATION_OUTPUT_LIMIT = 256 * 1024;
// Bounds Desktop Entry metadata reads initiated by Terminal link inspection.
const TERMINAL_APPLICATION_METADATA_LIMIT = 64 * 1024;
// Native window state stays in Electron Main and is bounded by the active display topology.
const DEFAULT_WINDOW_SIZE: WindowSize = { width: 1100, height: 780 };
const MINIMUM_WINDOW_SIZE: WindowSize = { width: 840, height: 620 };
const WINDOW_SIZE_SAVE_DELAY_MS = 250;
const WINDOW_SIZE_FILE_NAME = 'window-size.json';

const externalApplications = new ExternalApplicationHost({
  platform: process.platform,
  environment: process.env,
  homeDirectory: homedir(),
  runCommand: (command, args) => runExternalApplicationCommand(command, args),
  readShortcutTarget: async (shortcutPath) =>
    shell.readShortcutLink(shortcutPath).target || undefined,
  readIconDataUrl: async (targetPath) => {
    if (!targetPath) return null;
    if (process.platform === 'darwin' && targetPath.toLowerCase().endsWith('.app')) {
      return readMacApplicationIconDataUrl(targetPath, {
        makeTemporaryDirectory: () => mkdtemp(path.join(tmpdir(), 'hearth-application-icon-')),
        readFile,
        removeTemporaryDirectory: (directory) => rm(directory, { recursive: true, force: true }),
        runCommand: runExternalApplicationCommand,
      });
    }
    const icon = await app.getFileIcon(targetPath, { size: 'normal' });
    if (icon.isEmpty()) return null;
    const dataUrl = icon.resize({ width: 32, height: 32 }).toDataURL();
    return dataUrl.length <= 131_072 ? dataUrl : null;
  },
  spawnDetached: (command, args) => spawnExternalApplication(command, args),
  openPath: (targetPath) => shell.openPath(targetPath),
  showItemInFolder: (targetPath) => shell.showItemInFolder(targetPath),
});

/** Resolves one native target to a canonical regular file or directory. */
async function inspectTerminalLinkTarget(
  absolutePath: string,
): Promise<TerminalLinkTargetMetadata> {
  const canonicalPath = await realpath(absolutePath);
  const metadata = await stat(canonicalPath);
  const kind = metadata.isFile() ? 'file' : metadata.isDirectory() ? 'directory' : undefined;
  if (!kind) throw new Error('Terminal path is unavailable.');
  return {
    absolutePath: canonicalPath,
    kind,
    device: metadata.dev,
    inode: metadata.ino,
    mode: metadata.mode,
  };
}

/** Reads only the bounded file prefix needed to identify a Linux executable. */
async function readFilePrefix(filePath: string, byteLength: number): Promise<Uint8Array> {
  const handle = await openFile(filePath, 'r');
  try {
    const bytes = Buffer.alloc(byteLength);
    const { bytesRead } = await handle.read(bytes, 0, byteLength, 0);
    return bytes.subarray(0, bytesRead);
  } finally {
    await handle.close();
  }
}

/** Reads the platform-owned application icon and falls back to bundle metadata on macOS. */
async function readTerminalApplicationIcon(
  targetPath: string,
): Promise<Electron.NativeImage | undefined> {
  const icon = await app.getFileIcon(targetPath, { size: 'large' });
  if (!icon.isEmpty()) return icon;
  if (process.platform !== 'darwin' || !targetPath.toLowerCase().endsWith('.app')) return undefined;
  const dataUrl = await readMacApplicationIconDataUrl(targetPath, {
    makeTemporaryDirectory: () => mkdtemp(path.join(tmpdir(), 'hearth-terminal-app-icon-')),
    readFile,
    removeTemporaryDirectory: (directory) => rm(directory, { recursive: true, force: true }),
    runCommand: runExternalApplicationCommand,
  });
  if (!dataUrl) return undefined;
  const fallback = nativeImage.createFromDataURL(dataUrl);
  return fallback.isEmpty() ? undefined : fallback;
}

/** Presents native authorization for Terminal targets and external file references. */
async function confirmTerminalLinkAccess(
  request: TerminalLinkConfirmation<Electron.NativeImage>,
  externalFile = false,
): Promise<boolean> {
  const messages = terminalLinkMessages(desktopLocale);
  const directoryDetail = request.directoryPath
    ? `\n\n${messages.directoryGrant(displayNativePath(request.directoryPath))}`
    : '';
  const options: Electron.MessageBoxOptions =
    request.kind === 'authorize-directory'
      ? {
          type: 'question',
          title: externalFile
            ? mainI18n.t('nativeDialogs.externalFileAccess.title')
            : messages.allowTitle,
          message: externalFile
            ? mainI18n.t('nativeDialogs.externalFileAccess.message')
            : messages.allowMessage,
          detail: `${displayNativePath(request.directoryPath)}\n\n${externalFile ? mainI18n.t('nativeDialogs.externalFileAccess.duration') : messages.accessDuration}`,
          buttons: [messages.allowAndOpen, messages.cancel],
          defaultId: 0,
          cancelId: 1,
          noLink: true,
        }
      : request.kind === 'open-application'
        ? {
            type: 'warning',
            title: messages.openApplicationTitle(request.applicationName),
            message: messages.openApplicationTitle(request.applicationName),
            detail: `${messages.applicationRisk}\n\n${messages.applicationLabel}: ${displayNativePath(request.targetPath)}${directoryDetail}`,
            buttons: [
              request.directoryPath ? messages.allowAndOpenOnce : messages.openOnce,
              messages.cancel,
            ],
            defaultId: 0,
            cancelId: 1,
            noLink: true,
            ...(request.applicationIcon?.isEmpty() === false
              ? { icon: request.applicationIcon }
              : {}),
          }
        : {
            type: 'warning',
            title: messages.executableTitle,
            message: messages.executableRisk,
            detail: `${messages.targetLabel}: ${displayNativePath(request.targetPath)}${directoryDetail}`,
            buttons: [
              request.directoryPath ? messages.allowAndOpenOnce : messages.openOnce,
              messages.cancel,
            ],
            defaultId: 0,
            cancelId: 1,
            noLink: true,
          };
  const result = mainWindow
    ? await dialog.showMessageBox(mainWindow, options)
    : await dialog.showMessageBox(options);
  return result.response === 0;
}

/** Escapes path controls that could visually reorder security-sensitive dialog text. */
function displayNativePath(value: string): string {
  return JSON.stringify(value).replace(
    /[\u200e\u200f\u202a-\u202e\u2066-\u2069]/gu,
    (character) => `\\u${character.codePointAt(0)!.toString(16).padStart(4, '0')}`,
  );
}

/** Builds a localized native confirmation whose default action uses the system accent color. */
function providerMaintenanceDialog(
  action: 'install' | 'update',
  commandPreview: string,
): Electron.MessageBoxOptions {
  const actionKey = `nativeDialogs.providerMaintenance.${action}` as const;
  return {
    type: 'warning',
    title: mainI18n.t(`${actionKey}.title`),
    message: mainI18n.t(`${actionKey}.message`),
    detail: `${mainI18n.t('nativeDialogs.providerMaintenance.commandIntroduction')}\n\n${commandPreview}`,
    buttons: [
      mainI18n.t(`${actionKey}.confirm`),
      mainI18n.t('nativeDialogs.providerMaintenance.cancel'),
    ],
    defaultId: 0,
    cancelId: 1,
    noLink: true,
  };
}

const externalFileAccess = new ExternalFileAccessController(
  inspectTerminalLinkTarget,
  (targetPath, directoryPath) =>
    confirmTerminalLinkAccess({ kind: 'authorize-directory', targetPath, directoryPath }, true),
);

const terminalLinkAccess = new TerminalLinkAccessController<Electron.NativeImage>({
  platform: process.platform,
  resolveTarget: async (params) =>
    (await requireRuntimeClient()).request('terminal.resolveLinkTarget', params),
  resolveWorkspaceTarget: async (workspaceId, relativePath) =>
    (await requireRuntimeClient()).request('files.resolveNativeTarget', {
      workspaceId,
      relativePath,
      purpose: 'open',
    }),
  inspectTarget: inspectTerminalLinkTarget,
  describeApplication: (target) =>
    describeTerminalApplication(target, {
      platform: process.platform,
      locale: app.getLocale(),
      runCommand: runExternalApplicationCommand,
      readText: async (targetPath) =>
        new TextDecoder().decode(
          await readFilePrefix(targetPath, TERMINAL_APPLICATION_METADATA_LIMIT),
        ),
      readPrefix: readFilePrefix,
      readIcon: readTerminalApplicationIcon,
    }),
  confirm: confirmTerminalLinkAccess,
  openPath: (targetPath) => shell.openPath(targetPath),
});

/** Runs one bounded platform discovery command without invoking a shell. */
function runExternalApplicationCommand(command: string, args: readonly string[]): Promise<string> {
  return new Promise((resolve, reject) => {
    execFile(
      command,
      [...args],
      {
        timeout: EXTERNAL_APPLICATION_COMMAND_TIMEOUT_MS,
        maxBuffer: EXTERNAL_APPLICATION_OUTPUT_LIMIT,
        windowsHide: true,
        encoding: 'utf8',
      },
      (error, stdout) => {
        if (error) reject(error);
        else resolve(stdout);
      },
    );
  });
}

/** Starts one resolved application without shell interpolation or inherited stdio. */
function spawnExternalApplication(command: string, args: readonly string[]): Promise<void> {
  return new Promise((resolve, reject) => {
    const child = spawn(command, [...args], {
      detached: true,
      shell: false,
      stdio: 'ignore',
      windowsHide: true,
    });
    child.once('error', reject);
    child.once('spawn', () => {
      child.unref();
      resolve();
    });
  });
}

/** Converts Runtime failures into the bounded error vocabulary exposed to the Renderer. */
function fileOperationFailureReason(error: unknown): FileOperationFailureReason {
  return error instanceof RuntimeRequestError && error.runtimeError.code === 'FILE_ENTRY_EXISTS'
    ? 'entry-exists'
    : 'failed';
}

/** Resolves the platform-native runtime icon for the active light or dark appearance. */
function resolveApplicationIconPath(theme: ApplicationIconTheme = applicationIconTheme): string {
  const extension = process.platform === 'win32' ? 'ico' : 'png';
  const fileName = `${APPLICATION_ICON_BASE_NAMES[theme]}.${extension}`;
  return app.isPackaged
    ? path.join(process.resourcesPath, fileName)
    : path.join(app.getAppPath(), 'assets', fileName);
}

/** Updates native application surfaces without recreating the main window. */
function applyApplicationIconTheme(theme: ApplicationIconTheme): void {
  applicationIconTheme = theme;
  const iconPath = resolveApplicationIconPath(theme);
  if (process.platform === 'darwin') app.dock?.setIcon(iconPath);
  else mainWindow?.setIcon(iconPath);
}

// Keep the development Electron profile separate from the packaged Hearth profile.
const terminalTestRoot =
  !app.isPackaged &&
  process.env.HEARTH_TERMINAL_TEST_ROOT &&
  path.isAbsolute(process.env.HEARTH_TERMINAL_TEST_ROOT)
    ? process.env.HEARTH_TERMINAL_TEST_ROOT
    : undefined;
if (!app.isPackaged)
  app.setName(
    terminalTestRoot ? `Hearth Terminal Test ${path.basename(terminalTestRoot)}` : 'Hearth Dev',
  );

const applicationMenuTemplate = createApplicationMenuTemplate(app.isPackaged, process.platform);
if (applicationMenuTemplate)
  Menu.setApplicationMenu(Menu.buildFromTemplate(applicationMenuTemplate));

// Hearth-owned Runtime data remains independent from Electron's platform-managed profile.
const listSystemFontFamilies = createNativeFontCatalog(app.isPackaged, process.resourcesPath);
const hearthDataRoot = resolveHearthDataRoot(homedir(), app.isPackaged, terminalTestRoot);
const hearthWorkRoot = resolveHearthWorkRoot(homedir(), app.isPackaged, terminalTestRoot);
const browserGuests = new BrowserGuestManager(path.join(hearthDataRoot, 'browser-artifacts'));
mkdirSync(hearthDataRoot, { recursive: true });
app.setAppLogsPath();

const primaryInstance = !started && app.requestSingleInstanceLock();

if (!primaryInstance) {
  app.quit();
}

app.on('second-instance', () => {
  if (!primaryInstance || !mainWindow || mainWindow.isDestroyed()) return;
  if (mainWindow.isMinimized()) mainWindow.restore();
  mainWindow.show();
  mainWindow.focus();
});

const resourceManagement = new ResourceManagementQueue();
let manualRuntimeRestart = false;

async function restartApplicationRuntime() {
  manualRuntimeRestart = true;
  if (restartTimer) clearTimeout(restartTimer);
  restartTimer = undefined;
  const child = runtimeProcess;
  const client = runtimeClient;
  try {
    let forceKill: Awaited<ReturnType<typeof prepareRuntimeForceKill>> | undefined;
    return await restartManagedRuntime({
      child,
      prepareForceKill: async () => {
        if (child?.pid) forceKill = await prepareRuntimeForceKill(child.pid);
      },
      flush: async () => client?.request('runtime.flush', {}, 3_000),
      owns: (target) => runtimeProcess === target,
      forceKill: async () => forceKill?.(() => runtimeProcess === child),
      quitting: () => quitting,
      start: () => {
        restartAttempt = 0;
        startRuntime();
      },
      ready: async () => {
        await requireRuntimeClient(15_000);
        if (!activeRuntimeInstanceId) throw new Error('Runtime restart was interrupted.');
        return activeRuntimeInstanceId;
      },
    });
  } finally {
    manualRuntimeRestart = false;
    // A failed replacement still retains the normal supervised recovery path.
    if (!quitting && !runtimeProcess && !restartTimer) restartTimer = setTimeout(startRuntime, 250);
  }
}

/** Starts the isolated application Runtime and tracks its lifecycle. */
function startRuntime(): void {
  const child = utilityProcess.fork(path.join(__dirname, 'runtime.js'), [], {
    serviceName: 'Hearth Runtime',
    stdio: 'pipe',
    env: sanitizeRuntimeEnvironment({
      ...process.env,
      HEARTH_DATA_ROOT: hearthDataRoot,
      HEARTH_WORK_ROOT: hearthWorkRoot,
      HEARTH_SIMULATOR_HELPER: app.isPackaged
        ? path.join(process.resourcesPath, 'simulator', process.arch, 'hearth-simulator')
        : path.resolve(
            app.getAppPath(),
            '../../.native/simulator',
            process.arch,
            'hearth-simulator',
          ),
      HEARTH_RELAY_ASSETS: app.isPackaged
        ? path.join(process.resourcesPath, '.remote-relay')
        : path.join(app.getAppPath(), '.remote-relay'),
      NODE_PATH: resolveRuntimeModuleSearchPath(
        app.isPackaged,
        process.resourcesPath,
        process.env.NODE_PATH,
      ),
    }),
  });

  child.stdout?.on('data', (chunk: Buffer) =>
    console.debug('[runtime]', chunk.toString().trimEnd()),
  );
  child.stderr?.on('data', (chunk: Buffer) =>
    console.error('[runtime]', chunk.toString().trimEnd()),
  );

  const skillsCli = new SkillsCliHost(
    path.join(__dirname, 'skills-cli-worker.js'),
    app.isPackaged
      ? path.join(process.resourcesPath, '.skills-cli')
      : path.join(app.getAppPath(), '.skills-cli'),
  );
  skillsCliHosts.add(skillsCli);
  child.once('exit', () => {
    void skillsCli.close().finally(() => skillsCliHosts.delete(skillsCli));
  });
  child.on('message', (message: unknown) => {
    if (
      message &&
      typeof message === 'object' &&
      'type' in message &&
      message.type === 'mcp.vault.request'
    ) {
      const job = message as { id?: unknown; operation?: unknown; value?: unknown };
      if (
        runtimeProcess !== child ||
        typeof job.id !== 'string' ||
        typeof job.value !== 'string' ||
        job.value.length > 12 * 1024 * 1024
      )
        return;
      const id = job.id;
      const value = job.value;
      if (quitting) {
        child.postMessage({ type: 'mcp.vault.result', id, error: 'MCP_CLOSED' });
        return;
      }
      void (async () => {
        try {
          let result: string;
          if (job.operation === 'openAuthorization') {
            const url = new URL(value);
            if (
              url.protocol !== 'https:' &&
              !(
                url.protocol === 'http:' &&
                ['127.0.0.1', 'localhost', '[::1]'].includes(url.hostname)
              )
            )
              throw new Error('Invalid URL');
            await shell.openExternal(url.href);
            result = '';
          } else {
            if (
              !safeStorage.isEncryptionAvailable() ||
              (process.platform === 'linux' &&
                safeStorage.getSelectedStorageBackend() === 'basic_text')
            )
              throw new Error('Secure storage unavailable');
            if (job.operation === 'encrypt')
              result = safeStorage.encryptString(value).toString('base64');
            else if (job.operation === 'decrypt')
              result = safeStorage.decryptString(Buffer.from(value, 'base64'));
            else throw new Error('Invalid operation');
          }
          if (runtimeProcess === child) child.postMessage({ type: 'mcp.vault.result', id, result });
        } catch {
          if (runtimeProcess === child)
            child.postMessage({
              type: 'mcp.vault.result',
              id,
              error: 'MCP_SECURE_STORAGE_UNAVAILABLE',
            });
        }
      })();
      return;
    }

    if (
      message &&
      typeof message === 'object' &&
      'type' in message &&
      message.type === 'skills.cli.run'
    ) {
      const job = message as unknown as {
        id: string;
        args: string[];
        environment: Record<string, string>;
      };
      if (quitting) {
        child.postMessage({
          type: 'skills.cli.result',
          id: job.id,
          error: 'Skill update interrupted.',
        });
        return;
      }
      if (
        runtimeProcess !== child ||
        typeof job.id !== 'string' ||
        !Array.isArray(job.args) ||
        (job.args[0] !== 'add' &&
          JSON.stringify(job.args) !== JSON.stringify(['list', '-g', '--json'])) ||
        job.args.some((arg) => typeof arg !== 'string')
      )
        return;
      void skillsCli.run(job.args, job.environment).then(
        (result) => {
          if (runtimeProcess === child)
            child.postMessage({ type: 'skills.cli.result', id: job.id, result });
        },
        () => {
          if (runtimeProcess === child)
            child.postMessage({
              type: 'skills.cli.result',
              id: job.id,
              error: 'Skills CLI execution failed.',
            });
        },
      );
      return;
    }
    if (runtimeProcess === child && isRuntimeReadyEvent(message)) {
      const recovering = runtimeReadyCount > 0;
      runtimeReadyCount += 1;
      terminalLinkAccess.clear();
      externalFileAccess.clear();
      const { port1, port2 } = new MessageChannelMain();
      child.postMessage({ type: 'runtime.connect' }, [port1]);
      if (mcpRendererReady) child.postMessage({ type: 'mcp.renderer.ready' });
      runtimeClient?.close();
      runtimeClient = new RuntimeClient(port2);
      powerAgents.connect(runtimeClient, message.runtimeInstanceId);
      updateProviderHostPower();
      activeRuntimeInstanceId = message.runtimeInstanceId;
      if (recovering) mainWindow?.webContents.send('hearth:lifecycle:runtime-restart');
      for (const resolve of runtimeWaiters) resolve(runtimeClient);
      runtimeWaiters.clear();
      runtimeClient.subscribe((event) => {
        if (event.event.type === 'runtime.error')
          console.error('Hearth runtime error', event.event.payload);
        if (event.event.type === 'terminal.exit')
          terminalLinkAccess.revokeSession(event.event.sessionId);
        if (event.event.type.startsWith('terminal.'))
          mainWindow?.webContents.send('hearth:terminal:event', event.event);
        if (event.event.type === 'project.clone.progress')
          mainWindow?.webContents.send('hearth:project:clone-progress', event.event);
        if (event.event.type === 'script.runs.changed')
          mainWindow?.webContents.send('hearth:script:runs-changed', event.event);
        if (event.event.type === 'files.changed')
          mainWindow?.webContents.send('hearth:files:changed', event.event);
        if (event.event.type === 'simulator.changed')
          mainWindow?.webContents.send('hearth:simulator:changed', event.event);
        if (event.event.type === 'git.changed')
          mainWindow?.webContents.send('hearth:git:changed', event.event);
        if (event.event.type === 'provider.mcp.changed')
          mainWindow?.webContents.send('hearth:provider:mcp:changed', event.event.payload);
        if (event.event.type === 'plugins.changed')
          mainWindow?.webContents.send('hearth:plugins:changed');
        if (event.event.type === 'provider.skills.changed')
          mainWindow?.webContents.send('hearth:provider:skills:changed');
        if (event.event.type === 'provider.changed')
          mainWindow?.webContents.send('hearth:provider:changed', event.event);
        if (event.event.type.startsWith('ssh.'))
          mainWindow?.webContents.send('hearth:ssh-connection:event', event.event);
        if (event.event.type === 'provider.accountUsage.updated')
          mainWindow?.webContents.send('hearth:provider:account-usage-updated', event.event);
        if (event.event.type === 'chat.agent.updated')
          mainWindow?.webContents.send('hearth:chat:agent-updated', event.event);
        if (event.event.type === 'chat.updated')
          mainWindow?.webContents.send('hearth:chat:updated', event.event);
        if (event.event.type === 'agent.navigation.changed')
          mainWindow?.webContents.send('hearth:agent-navigation:changed', event);
      });
      void Promise.all([
        restoreRuntimeFileWatches(runtimeClient, recovering),
        restoreRuntimeGitWatches(runtimeClient, recovering),
      ]);
      if (runtimeStabilityTimer) clearTimeout(runtimeStabilityTimer);
      runtimeStabilityTimer = setTimeout(() => {
        if (runtimeProcess === child) restartAttempt = 0;
      }, RUNTIME_STABLE_AFTER_MS);
      console.info(`Hearth runtime protocol v${message.protocolVersion} is ready.`);
    }
  });

  child.on('exit', (code) => {
    if (runtimeProcess !== child) return;
    powerAgents.disconnect();
    terminalLinkAccess.clear();
    externalFileAccess.clear();
    if (runtimeStabilityTimer) {
      clearTimeout(runtimeStabilityTimer);
      runtimeStabilityTimer = undefined;
    }
    if (runtimeProcess === child) {
      runtimeProcess = undefined;
    }
    runtimeClient?.close();
    runtimeClient = undefined;
    runtimeFileWatchedWorkspaces.clear();
    runtimeFileWatchStarts.clear();
    runtimeGitWatchedWorkspaces.clear();
    runtimeGitWatchStarts.clear();
    if (!quitting && activeRuntimeInstanceId) {
      mainWindow?.webContents.send('hearth:terminal:event', {
        eventId: crypto.randomUUID(),
        createdAt: new Date().toISOString(),
        type: 'terminal.runtimeLost',
        runtimeInstanceId: activeRuntimeInstanceId,
      });
    }
    activeRuntimeInstanceId = undefined;
    console.info(`Hearth runtime exited with code ${code}.`);
    if (!quitting && !manualRuntimeRestart) {
      const delay = Math.min(10_000, 250 * 2 ** restartAttempt++);
      restartTimer = setTimeout(startRuntime, delay);
    }
  });

  runtimeProcess = child;
}

/** Starts one Runtime watcher and deduplicates concurrent retain and recovery requests. */
async function ensureRuntimeFileWatch(
  client: RuntimeClient,
  workspaceId: WorkspaceId,
): Promise<void> {
  if (runtimeFileWatchedWorkspaces.has(workspaceId)) return;
  const starting = runtimeFileWatchStarts.get(workspaceId);
  if (starting) return starting;
  const start = client
    .request('files.watch', { workspaceId })
    .then(() => {
      runtimeFileWatchedWorkspaces.add(workspaceId);
    })
    .finally(() => {
      runtimeFileWatchStarts.delete(workspaceId);
    });
  runtimeFileWatchStarts.set(workspaceId, start);
  return start;
}

/** Stops one Runtime watcher after any in-flight start has settled. */
async function stopRuntimeFileWatch(workspaceId: WorkspaceId): Promise<void> {
  await runtimeFileWatchStarts.get(workspaceId)?.catch(() => undefined);
  if (!runtimeFileWatchedWorkspaces.delete(workspaceId) || !runtimeClient) return;
  await runtimeClient.request('files.unwatch', { workspaceId });
}

/** Starts one Runtime Git metadata poller and deduplicates concurrent requests. */
async function ensureRuntimeGitWatch(
  client: RuntimeClient,
  workspaceId: WorkspaceId,
): Promise<void> {
  if (runtimeGitWatchedWorkspaces.has(workspaceId)) return;
  const starting = runtimeGitWatchStarts.get(workspaceId);
  if (starting) return starting;
  const start = client
    .request('git.watch', { workspaceId })
    .then(() => {
      runtimeGitWatchedWorkspaces.add(workspaceId);
    })
    .finally(() => {
      runtimeGitWatchStarts.delete(workspaceId);
    });
  runtimeGitWatchStarts.set(workspaceId, start);
  return start;
}

/** Stops one Runtime Git metadata poller after an in-flight start settles. */
async function stopRuntimeGitWatch(workspaceId: WorkspaceId): Promise<void> {
  await runtimeGitWatchStarts.get(workspaceId)?.catch(() => undefined);
  if (!runtimeGitWatchedWorkspaces.delete(workspaceId) || !runtimeClient) return;
  await runtimeClient.request('git.unwatch', { workspaceId });
}

/** Restores active watches and signals consumers to reconcile changes missed during downtime. */
async function restoreRuntimeFileWatches(
  client: RuntimeClient,
  recovering: boolean,
): Promise<void> {
  await Promise.all(
    fileWatchRegistry.activeWorkspaces().map(async (workspaceId) => {
      try {
        await ensureRuntimeFileWatch(client, workspaceId);
        if (recovering) {
          mainWindow?.webContents.send('hearth:files:changed', {
            eventId: crypto.randomUUID(),
            type: 'files.changed',
            createdAt: new Date().toISOString(),
            workspaceId,
            origin: 'lifecycle',
            overflow: true,
            changes: [],
          });
        }
      } catch (error) {
        console.error(`Failed to restore file watcher for Workspace ${workspaceId}.`, error);
      }
    }),
  );
}

/** Restores retained Git metadata pollers after Runtime recovery. */
async function restoreRuntimeGitWatches(client: RuntimeClient, recovering: boolean): Promise<void> {
  await Promise.all(
    gitWatchRegistry.activeWorkspaces().map(async (workspaceId) => {
      try {
        await ensureRuntimeGitWatch(client, workspaceId);
        if (recovering) {
          mainWindow?.webContents.send('hearth:git:changed', {
            eventId: crypto.randomUUID(),
            type: 'git.changed',
            createdAt: new Date().toISOString(),
            workspaceId,
            origin: 'lifecycle',
          });
        }
      } catch (error) {
        console.error(`Failed to restore Git watcher for Workspace ${workspaceId}.`, error);
      }
    }),
  );
}

/** Releases all watcher references when their Renderer owner is destroyed. */
function bindWatchOwner(owner: Electron.WebContents): void {
  if (boundWatchOwners.has(owner.id)) return;
  boundWatchOwners.add(owner.id);
  owner.once('destroyed', () => {
    boundWatchOwners.delete(owner.id);
    for (const workspaceId of fileWatchRegistry.releaseOwner(owner.id)) {
      void stopRuntimeFileWatch(workspaceId).catch(() => undefined);
    }
    for (const workspaceId of gitWatchRegistry.releaseOwner(owner.id)) {
      void stopRuntimeGitWatch(workspaceId).catch(() => undefined);
    }
  });
}

/** Waits through a supervised runtime restart without exposing transport state to Renderer. */
async function requireRuntimeClient(timeoutMs = 10_000): Promise<RuntimeClient> {
  if (runtimeClient) return runtimeClient;
  return new Promise((resolve, reject) => {
    const onReady = (client: RuntimeClient) => {
      clearTimeout(timeout);
      runtimeWaiters.delete(onReady);
      resolve(client);
    };
    const timeout = setTimeout(() => {
      runtimeWaiters.delete(onReady);
      reject(new Error('Hearth runtime is not available.'));
    }, timeoutMs);
    runtimeWaiters.add(onReady);
  });
}

/** Rejects privileged native requests that do not originate from the active application window. */
function assertTrustedSender(event: Electron.IpcMainInvokeEvent): void {
  if (!mainWindow || event.sender !== mainWindow.webContents || event.sender.isDestroyed()) {
    throw new Error('Native file operation was rejected.');
  }
}

/** Runs a bounded clipboard helper and writes the complete payload through standard input. */
function runClipboardCommand(command: string, args: string[], payload?: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, {
      stdio: ['pipe', 'ignore', 'pipe'],
      windowsHide: true,
    });
    let stderr = '';
    const timer = setTimeout(() => {
      child.kill();
      reject(new Error('System clipboard command timed out.'));
    }, 10_000);
    child.stderr.on('data', (chunk: Buffer) => {
      stderr += chunk.toString();
    });
    child.on('error', (error) => {
      clearTimeout(timer);
      reject(error);
    });
    child.on('close', (code) => {
      clearTimeout(timer);
      if (code === 0) resolve();
      else reject(new Error(stderr.trim() || `System clipboard command exited with code ${code}.`));
    });
    child.stdin.end(payload);
  });
}

/** Writes one filesystem entry to the platform clipboard so external file managers can paste it. */
async function copyNativeEntryToClipboard(absolutePath: string): Promise<void> {
  await writeNativeFileClipboard(absolutePath, {
    platform: process.platform,
    desktop: process.env.XDG_CURRENT_DESKTOP,
    toFileUrl: (value) => pathToFileURL(value).href,
    writeBuffer: (format, value) => clipboard.writeBuffer(format, value),
    runCommand: runClipboardCommand,
  });
}

/** Registers the narrow desktop interface used by the sandboxed Renderer. */
function registerDesktopHandlers(): void {
  registerSimulatorHandlers(assertTrustedSender, requireRuntimeClient, (target, port) => {
    if (!runtimeProcess) throw new Error('The Runtime is unavailable.');
    runtimeProcess.postMessage({ type: 'simulator.connect', target }, [port]);
  });
  ipcMain.handle('hearth:power:get', (event) => {
    assertTrustedSender(event);
    return powerService!.getStatus();
  });
  ipcMain.handle('hearth:power:update', (event, patch: unknown) => {
    assertTrustedSender(event);
    return powerService!.update(PowerPreferencesPatchSchema.parse(patch));
  });
  ipcMain.handle('hearth:notification:dispatch', (event, input: unknown) => {
    assertTrustedSender(event);
    return notificationService.dispatch(SystemNotificationRequestSchema.parse(input));
  });
  ipcMain.handle('hearth:notification:get-permission-status', (event) => {
    assertTrustedSender(event);
    return notificationService.getPermissionStatus();
  });
  ipcMain.handle('hearth:notification:request-permission', (event) => {
    assertTrustedSender(event);
    return notificationService.requestPermission();
  });
  ipcMain.handle('hearth:notification:open-system-settings', (event) => {
    assertTrustedSender(event);
    return notificationService.openSystemSettings();
  });
  ipcMain.on('hearth:lifecycle:paint-ready', (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return;
    mcpRendererReady = true;
    runtimeProcess?.postMessage({ type: 'mcp.renderer.ready' });
  });
  ipcMain.on('hearth:lifecycle:ready', (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return;
    rendererReady = true;
    rendererProcessGone = false;
  });
  ipcMain.on('hearth:lifecycle:close-ack', (event, requestId: unknown) => {
    const pending = pendingCloseRequest;
    if (
      !mainWindow ||
      event.sender !== mainWindow.webContents ||
      !pending ||
      !matchesPendingCloseRequest(pending, requestId)
    )
      return;
    pending.acknowledged = true;
    if (quitRendererAckTimer) clearTimeout(quitRendererAckTimer);
    quitRendererAckTimer = undefined;
  });
  ipcMain.on('hearth:lifecycle:close-response', (event, value: unknown) => {
    const response = value as { requestId?: unknown; proceed?: unknown };
    const pending = pendingCloseRequest;
    if (
      !mainWindow ||
      event.sender !== mainWindow.webContents ||
      !pending ||
      !matchesPendingCloseRequest(pending, response.requestId)
    )
      return;
    const isQuitting = pending.isQuitting;
    clearPendingCloseRequest();
    if (response.proceed !== true) return;
    rendererCloseApproved = true;
    if (isQuitting) app.quit();
    else mainWindow.close();
  });
  ipcMain.handle('hearth:system:font-families', (event) => {
    assertTrustedSender(event);
    return listSystemFontFamilies();
  });
  ipcMain.handle('hearth:system:preferred-languages', () => app.getPreferredSystemLanguages());
  ipcMain.handle('hearth:system:window-full-screen', (event) => {
    assertTrustedSender(event);
    return mainWindow?.isFullScreen() ?? false;
  });
  ipcMain.handle('hearth:system:set-locale', async (event, input: unknown) => {
    assertTrustedSender(event);
    desktopLocale = DesktopLocaleSchema.parse(input);
    await changeMainLocale(desktopLocale);
    return null;
  });
  ipcMain.handle('hearth:system:set-application-icon-theme', (event, input: unknown) => {
    assertTrustedSender(event);
    if (input !== 'light' && input !== 'dark')
      throw new Error('Application icon theme is invalid.');
    applyApplicationIconTheme(input);
    return null;
  });
  ipcMain.handle('hearth:system:app-version', () => app.getVersion());
  ipcMain.handle('hearth:clipboard:read-text', (event) => {
    assertTrustedSender(event);
    return createClipboardReadResult(clipboard.readText());
  });
  ipcMain.handle('hearth:clipboard:write-text', (event, input: unknown) => {
    assertTrustedSender(event);
    if (
      typeof input !== 'string' ||
      measureClipboardTextBytes(input, CLIPBOARD_TEXT_MAX_BYTES).exceededLimit
    ) {
      throw new Error('Clipboard text exceeds 16 MiB.');
    }
    clipboard.writeText(input);
    return null;
  });
  ipcMain.handle('hearth:project:pick-directory', async () => {
    const options: Electron.OpenDialogOptions = {
      properties: ['openDirectory'],
    };
    const result = mainWindow
      ? await dialog.showOpenDialog(mainWindow, options)
      : await dialog.showOpenDialog(options);
    return result.canceled ? null : (result.filePaths[0] ?? null);
  });
  ipcMain.handle('hearth:project:default-parent-directory', () =>
    resolveDefaultProjectParentDirectory(homedir()),
  );
  ipcMain.handle('hearth:project:list', async () =>
    (await requireRuntimeClient()).request('project.list', {}),
  );
  ipcMain.handle('hearth:project:refresh-all', async () =>
    (await requireRuntimeClient()).request('project.refreshAll', {}, 70_000),
  );
  ipcMain.handle('hearth:project:add', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('project.add', ProjectAddInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:project:clone', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'project.clone',
      ProjectCloneInputSchema.parse(input),
      130_000,
    ),
  );
  ipcMain.handle('hearth:project:create', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'project.create',
      ProjectCreateInputSchema.parse(input),
      70_000,
    ),
  );
  ipcMain.handle('hearth:project:sync', async (_event, projectId: string) =>
    (await requireRuntimeClient()).request('project.sync', {
      projectId: ProjectIdSchema.parse(projectId),
    }),
  );
  ipcMain.handle('hearth:project:update', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('project.update', ProjectUpdateInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:website:title', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('website.title', WebsiteTitleInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:website:favicon', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'website.favicon',
      WebsiteFaviconInputSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:project:icon-read', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'project.icon.read',
      ProjectIconReadInputSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:project:remove-inspect', async (_event, projectId: string) =>
    (await requireRuntimeClient()).request(
      'project.remove.inspect',
      { projectId: ProjectIdSchema.parse(projectId) },
      // Remote Projects may need interactive authentication and relay setup before inspection.
      900_000,
    ),
  );
  ipcMain.handle('hearth:project:remove', async (_event, projectId: string) =>
    (await requireRuntimeClient()).request(
      'project.remove',
      { projectId: ProjectIdSchema.parse(projectId) },
      // Keep the outer deadline consistent with SSH host unbinding, including reconnection.
      900_000,
    ),
  );
  ipcMain.handle('hearth:script:list', async (_event, projectId: unknown) =>
    (await requireRuntimeClient()).request('script.list', {
      projectId: ProjectIdSchema.parse(projectId),
    }),
  );
  ipcMain.handle('hearth:script:create', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('script.create', ScriptCreateInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:script:update', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('script.update', ScriptUpdateInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:script:delete', async (_event, scriptId: unknown) =>
    (await requireRuntimeClient()).request('script.delete', {
      scriptId: ScriptIdSchema.parse(scriptId),
    }),
  );
  ipcMain.handle('hearth:script:run', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('script.run', ScriptRunInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:script:runs-list', async (_event, workspaceId?: unknown) =>
    (await requireRuntimeClient()).request('script.runs.list', {
      ...(workspaceId === undefined ? {} : { workspaceId: WorkspaceIdSchema.parse(workspaceId) }),
    }),
  );
  ipcMain.handle('hearth:script:stop', async (_event, input: unknown) => {
    const value = input as { scriptId?: unknown; workspaceId?: unknown };
    return (await requireRuntimeClient()).request('script.stop', {
      scriptId: ScriptIdSchema.parse(value.scriptId),
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
    });
  });
  ipcMain.handle('hearth:project:host-add', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'project.host.add',
      RemoteProjectAddInputSchema.parse(input),
      900_000,
    );
  });
  ipcMain.handle('hearth:project:host-browse', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'project.host.browse',
      RemoteProjectDirectoryInputSchema.parse(input),
      900_000,
    );
  });
  ipcMain.handle('hearth:project:host-bind', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'project.host.bind',
      ProjectHostBindInputSchema.parse(input),
      900_000,
    );
  });
  ipcMain.handle('hearth:project:host-sync', async (event, bindingId: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'project.host.sync',
      { bindingId: ProjectHostBindingIdSchema.parse(bindingId) },
      900_000,
    );
  });
  ipcMain.handle('hearth:project:host-unbind', async (event, bindingId: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'project.host.unbind',
      { bindingId: ProjectHostBindingIdSchema.parse(bindingId) },
      900_000,
    );
  });
  ipcMain.handle(
    'hearth:workspace:create-options',
    async (_event, projectId: string, bindingId?: unknown) =>
      (await requireRuntimeClient()).request(
        'workspace.createOptions',
        {
          projectId: ProjectIdSchema.parse(projectId),
          ...(bindingId ? { bindingId: ProjectHostBindingIdSchema.parse(bindingId) } : {}),
        },
        70_000,
      ),
  );
  ipcMain.handle('hearth:workspace:references-search', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'workspace.references.search',
      WorkspaceReferenceSearchInputSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:workspace:create', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'workspace.create',
      WorkspaceCreateInputSchema.parse(input),
      900_000,
    ),
  );
  ipcMain.handle('hearth:workspace:update', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'workspace.update',
      WorkspaceUpdateInputSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:workspace:detach-inspect', async (event, workspaceId: string) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'workspace.detach.inspect',
      { workspaceId: WorkspaceIdSchema.parse(workspaceId) },
      // Inspection shares the host mutation queue and may wait for SSH authentication.
      900_000,
    );
  });
  ipcMain.handle('hearth:workspace:detach', async (event, workspaceId: string) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'workspace.detach',
      { workspaceId: WorkspaceIdSchema.parse(workspaceId) },
      // Allow queued host operations and interactive authentication to settle before detaching.
      900_000,
    );
  });
  ipcMain.handle('hearth:workspace:remove-inspect', async (_event, workspaceId: string) =>
    (await requireRuntimeClient()).request('workspace.remove.inspect', {
      workspaceId: WorkspaceIdSchema.parse(workspaceId),
    }),
  );
  ipcMain.handle('hearth:workspace:remove', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'workspace.remove',
      WorkspaceRemoveInputSchema.parse(input),
      70_000,
    ),
  );
  ipcMain.handle('hearth:workspace-session:get', async (_event, workspaceId: string) =>
    (await requireRuntimeClient()).request('workspaceSession.get', {
      workspaceId: WorkspaceIdSchema.parse(workspaceId),
    }),
  );
  ipcMain.handle('hearth:workspace-session:list-agent-summaries', async () =>
    (await requireRuntimeClient()).request('workspaceSession.listAgentSummaries', {}),
  );
  ipcMain.handle('hearth:workspace-session:list-dirty-drafts', async () =>
    (await requireRuntimeClient()).request('workspaceSession.listDirtyDrafts', {}),
  );
  ipcMain.handle('hearth:agent-navigation:snapshot', async () =>
    (await requireRuntimeClient()).request('workspaceSession.agentSnapshot', {}),
  );
  ipcMain.handle('hearth:agent-navigation:history', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'workspaceSession.agentHistory',
      AgentHistoryReadSchema.parse(input),
      900_000,
    ),
  );
  ipcMain.handle('hearth:workspace-session:update', async (_event, session: unknown) =>
    (await requireRuntimeClient()).request('workspaceSession.update', {
      session: WorkspaceSessionSchema.parse(session),
    }),
  );
  ipcMain.handle('hearth:application-session:get', async () =>
    (await requireRuntimeClient()).request('applicationSession.get', {}),
  );
  ipcMain.handle('hearth:application-session:update', async (_event, session: unknown) =>
    (await requireRuntimeClient()).request('applicationSession.update', {
      session: ApplicationSessionSchema.parse(session),
    }),
  );
  ipcMain.handle('hearth:browser:shortcut-policy', (event, value: unknown) => {
    assertTrustedSender(event);
    browserGuests.setShortcutPolicy(event.sender, BrowserShortcutPolicySchema.parse(value));
    return null;
  });
  const browserNetworkRules = new Map<string, string>();
  ipcMain.handle('hearth:browser:prepare-network', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = input as { workspaceId?: unknown; tabId?: unknown; profileId?: unknown };
    const workspaceId = WorkspaceIdSchema.parse(value.workspaceId);
    const tabId = BrowserTabIdSchema.parse(value.tabId);
    if (!['default', 'workspace', 'private'].includes(String(value.profileId)))
      throw new Error('Invalid Browser profile.');
    const network = await (
      await requireRuntimeClient()
    ).request('browser.network.prepare', { workspaceId }, 600_000);
    const base =
      value.profileId === 'private'
        ? `hearth-browser-private-${tabId}`
        : value.profileId === 'workspace'
          ? `persist:hearth-browser-workspace-${workspaceId}`
          : 'persist:hearth-browser-default';
    const partition =
      network.host.kind === 'ssh' ? `${base}-ssh-${network.host.connectionProfileId}` : base;
    const guestSession = session.fromPartition(partition);
    const rules =
      network.host.kind === 'ssh' ? `socks5://127.0.0.1:${network.proxyPort}` : 'system';
    if (browserNetworkRules.get(partition) !== rules) {
      await guestSession.setProxy(
        network.host.kind === 'ssh'
          ? {
              mode: 'fixed_servers',
              proxyRules: `socks5://127.0.0.1:${network.proxyPort}`,
              proxyBypassRules: '<-loopback>',
            }
          : { mode: 'system' },
      );
      await guestSession.closeAllConnections();
      browserNetworkRules.set(partition, rules);
    }
    return partition;
  });
  ipcMain.handle('hearth:browser:register', async (event, input: unknown) => {
    assertTrustedSender(event);
    await browserGuests.register(event.sender, BrowserGuestRegistrationSchema.parse(input));
    return null;
  });
  ipcMain.handle('hearth:browser:close-tab', async (event, tabId: unknown) => {
    assertTrustedSender(event);
    await browserGuests.closeTab(event.sender, BrowserTabIdSchema.parse(tabId));
    return null;
  });
  ipcMain.handle('hearth:browser:command', async (event, input: unknown) => {
    assertTrustedSender(event);
    await browserGuests.command(event.sender, BrowserGuestCommandSchema.parse(input));
    return null;
  });
  ipcMain.handle('hearth:browser:capture', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = input as { tabId?: unknown; options?: unknown };
    return browserGuests.capture(
      event.sender,
      BrowserTabIdSchema.parse(value.tabId),
      BrowserCaptureOptionsSchema.parse(value.options),
    );
  });
  ipcMain.handle('hearth:browser:capture-frame', async (event, tabId: unknown) => {
    assertTrustedSender(event);
    return browserGuests.captureFrame(event.sender, BrowserTabIdSchema.parse(tabId));
  });
  ipcMain.handle('hearth:browser:wait-for-frame', async (event, input: unknown) => {
    assertTrustedSender(event);
    return browserGuests.waitForFrame(event.sender, BrowserFrameReadyInputSchema.parse(input));
  });
  ipcMain.handle('hearth:browser:pick-element', async (event, input: unknown) => {
    assertTrustedSender(event);
    return browserGuests.pickElement(event.sender, BrowserPickInputSchema.parse(input));
  });
  ipcMain.handle('hearth:browser:set-annotation-theme', (event, input: unknown) => {
    assertTrustedSender(event);
    const value = input as { tabId?: unknown; theme?: unknown };
    browserGuests.setAnnotationTheme(
      event.sender,
      BrowserTabIdSchema.parse(value.tabId),
      BrowserAnnotationThemeSchema.parse(value.theme),
    );
    return null;
  });
  ipcMain.handle('hearth:browser:cancel-pick-element', async (event, tabId: unknown) => {
    assertTrustedSender(event);
    await browserGuests.cancelPick(event.sender, BrowserTabIdSchema.parse(tabId));
    return null;
  });
  ipcMain.handle('hearth:browser:remove-annotation-marker', (event, input: unknown) => {
    assertTrustedSender(event);
    const value = input as { tabId?: unknown; annotationId?: unknown };
    const tabId = BrowserTabIdSchema.parse(value.tabId);
    if (typeof value.annotationId !== 'string') throw new Error('Annotation id is invalid.');
    browserGuests.removeAnnotationMarker(event.sender, tabId, value.annotationId);
    return null;
  });
  ipcMain.handle('hearth:browser:toggle-preview', async (event, tabId: unknown) => {
    assertTrustedSender(event);
    if (typeof tabId !== 'string' || !tabId) throw new Error('Browser tab id is invalid.');
    return browserGuests.togglePreview(event.sender, tabId);
  });
  ipcMain.handle('hearth:browser:local-servers', async (event, workspaceId: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('browser.localServers.list', {
      workspaceId: WorkspaceIdSchema.parse(workspaceId),
    });
  });
  const sampleApplicationResources = createApplicationResourceSampler(() => app.getAppMetrics());
  ipcMain.handle('hearth:resources:restart', async (event) => {
    assertTrustedSender(event);
    if (quitting) throw new Error('Application is shutting down.');
    return resourceManagement.run('restart', restartApplicationRuntime);
  });
  ipcMain.handle('hearth:resources:terminate-all', async (event) => {
    assertTrustedSender(event);
    if (quitting) throw new Error('Application is shutting down.');
    return resourceManagement.run('terminate', async () =>
      (await requireRuntimeClient()).request('terminal.terminateAll', {}),
    );
  });
  ipcMain.handle('hearth:resources:snapshot', async (event) => {
    assertTrustedSender(event);
    const client = await requireRuntimeClient();
    return client.request('resources.getSnapshot', {
      applicationProcesses: sampleApplicationResources(),
    });
  });
  ipcMain.handle('hearth:provider:host-request', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = input as { host?: unknown; method?: unknown; params?: unknown };
    if (
      ![
        'provider.list',
        'provider.update',
        'provider.refresh',
        'provider.accounts.loginProgress',
        'provider.accounts.loginInput',
        'provider.accounts.list',
        'provider.accounts.add',
        'provider.accounts.cancelAdd',
        'provider.accounts.reauthenticate',
        'provider.accounts.select',
        'provider.accounts.remove',
      ].includes(String(value.method))
    )
      throw new Error('Unavailable host Provider operation.');
    const request = RuntimeRequestSchema.parse({
      kind: 'request',
      id: randomUUID(),
      method: value.method,
      params: value.params,
      host: ExecutionHostSchema.parse(value.host),
    });
    return (await requireRuntimeClient()).request(
      request.method,
      request.params,
      REMOTE_PROVIDER_LOGIN_TIMEOUT_MS + 120_000,
      request.host,
    );
  });
  ipcMain.handle('hearth:provider:list', async () =>
    (await requireRuntimeClient()).request('provider.list', {}),
  );
  ipcMain.handle('hearth:provider:mcp:authorize', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.mcp.authorize',
      McpAuthorizeInputSchema.parse(input),
      30_000,
    );
  });
  ipcMain.handle('hearth:provider:mcp:adopt', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.mcp.adopt',
      McpEditReadInputSchema.parse(input),
      120_000,
    );
  });
  ipcMain.handle('hearth:provider:mcp:list', async (event, providerInstanceId: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.mcp.list',
      McpListInputSchema.parse({ providerInstanceId }),
      90_000,
    );
  });
  ipcMain.handle('hearth:provider:mcp:edit-read', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.mcp.editRead',
      McpEditReadInputSchema.parse(input),
      120_000,
    );
  });
  ipcMain.handle('hearth:provider:mcp:edit-release', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.mcp.editRelease',
      McpEditReleaseInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:provider:mcp:edit-update', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.mcp.editUpdate',
      McpEditUpdateInputSchema.parse(input),
      300_000,
    );
  });
  ipcMain.handle('hearth:provider:mcp:edit-retry', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.mcp.editRetry',
      McpEditRetryInputSchema.parse(input),
      300_000,
    );
  });
  ipcMain.handle('hearth:provider:mcp:remove', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.mcp.remove',
      McpRemoveInputSchema.parse(input),
      300_000,
    );
  });
  ipcMain.handle('hearth:provider:mcp:add', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.mcp.add',
      McpAddInputSchema.parse(input),
      120_000,
    );
  });
  ipcMain.handle('hearth:provider:mcp:set-enabled', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.mcp.setEnabled',
      McpSetEnabledInputSchema.parse(input),
      90_000,
    );
  });
  ipcMain.handle('hearth:plugins:list', async (event) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('plugins.list', {});
  });
  ipcMain.handle('hearth:plugins:read', async (event, pluginId: unknown) => {
    assertTrustedSender(event);
    if (typeof pluginId !== 'string' || !pluginId) throw new Error('Invalid plugin id.');
    return (await requireRuntimeClient()).request('plugins.read', { pluginId });
  });
  ipcMain.handle('hearth:plugins:set-enabled', async (event, input: unknown) => {
    assertTrustedSender(event);
    const { PluginSetEnabledSchema } = await import('@hearth/contracts');
    return (await requireRuntimeClient()).request(
      'plugins.setEnabled',
      PluginSetEnabledSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:provider:skills:list', async (event, forceReload: unknown) => {
    assertTrustedSender(event);
    if (forceReload !== undefined && typeof forceReload !== 'boolean')
      throw new Error('Skill refresh flag is invalid.');
    return (await requireRuntimeClient()).request('provider.skills.list', {
      ...(forceReload === undefined ? {} : { forceReload }),
    });
  });
  ipcMain.handle('hearth:provider:skills:reveal', async (event, skillId: unknown) => {
    assertTrustedSender(event);
    if (typeof skillId !== 'string' || !skillId) throw new Error('Skill id is invalid.');
    const target = await (
      await requireRuntimeClient()
    ).request('provider.skills.resolveNativeTarget', { skillId });
    shell.showItemInFolder(target.absolutePath);
  });
  ipcMain.handle('hearth:provider:skills:check-updates', async (event, force: unknown) => {
    assertTrustedSender(event);
    if (force !== undefined && typeof force !== 'boolean')
      throw new Error('Skill check flag is invalid.');
    return (await requireRuntimeClient()).request(
      'provider.skills.checkUpdates',
      { force: force === true },
      10 * 60_000,
    );
  });
  ipcMain.handle('hearth:provider:skills:update', async (event, skillId: unknown) => {
    assertTrustedSender(event);
    if (typeof skillId !== 'string' || !skillId) throw new Error('Skill id is invalid.');
    return (await requireRuntimeClient()).request(
      'provider.skills.update',
      { skillId },
      12 * 60_000,
    );
  });
  ipcMain.handle('hearth:provider:skills:read', async (event, skillId: unknown) => {
    assertTrustedSender(event);
    if (typeof skillId !== 'string' || !skillId) throw new Error('Skill id is invalid.');
    return (await requireRuntimeClient()).request('provider.skills.read', { skillId });
  });
  ipcMain.handle('hearth:provider:skills:open', async (event, skillId: unknown) => {
    assertTrustedSender(event);
    if (typeof skillId !== 'string' || !skillId) throw new Error('Skill id is invalid.');
    const target = await (
      await requireRuntimeClient()
    ).request('provider.skills.resolveNativeTarget', { skillId });
    const error = await shell.openPath(target.absolutePath);
    if (error) throw new Error(error);
  });
  ipcMain.handle('hearth:provider:skills:set-enabled', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.skills.setEnabled',
      ProviderSkillSetEnabledInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:provider:skills:create-personal', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.skills.createPersonal',
      ProviderSkillCreatePersonalInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:provider:update', async (_event, patch: unknown) =>
    (await requireRuntimeClient()).request('provider.update', {
      patch: ProviderSettingsPatchSchema.parse(patch),
    }),
  );
  ipcMain.handle('hearth:provider:delete', async (_event, instanceId: unknown) =>
    (await requireRuntimeClient()).request('provider.delete', {
      instanceId: ProviderInstanceIdSchema.parse(instanceId),
    }),
  );
  ipcMain.handle('hearth:provider:refresh', async (_event, instanceId?: unknown) =>
    (await requireRuntimeClient()).request('provider.refresh', {
      ...(instanceId === undefined
        ? {}
        : { instanceId: ProviderInstanceIdSchema.parse(instanceId) }),
    }),
  );
  ipcMain.handle('hearth:provider:background-activity', async (event, activity: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.backgroundActivity.report',
      ProviderBackgroundActivitySchema.parse(activity),
    );
  });
  ipcMain.handle('hearth:provider:application-settings:get', async () =>
    (await requireRuntimeClient()).request('provider.applicationSettings.get', {}),
  );
  ipcMain.handle('hearth:provider:application-settings:update', async (_event, patch: unknown) =>
    (await requireRuntimeClient()).request('provider.applicationSettings.update', {
      patch: ProviderApplicationSettingsPatchSchema.parse(patch),
    }),
  );
  ipcMain.handle('hearth:provider:accounts:list', async (event) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('provider.accounts.list', {});
  });
  ipcMain.handle('hearth:provider:accounts:add', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.accounts.add',
      ProviderAccountMutationInputSchema.parse(input),
      620_000,
    );
  });
  ipcMain.handle('hearth:provider:accounts:cancel-add', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.accounts.cancelAdd',
      ProviderAccountMutationInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:provider:accounts:reauthenticate', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.accounts.reauthenticate',
      ProviderAccountTargetInputSchema.parse(input),
      620_000,
    );
  });
  ipcMain.handle('hearth:provider:accounts:select', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.accounts.select',
      ProviderAccountSelectionInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:provider:accounts:remove', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.accounts.remove',
      ProviderAccountTargetInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:provider:accounts:usage:list', async (event) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('provider.accounts.usage.list', {});
  });
  ipcMain.handle('hearth:provider:accounts:usage:refresh', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'provider.accounts.usage.refresh',
      ProviderAccountUsageRefreshInputSchema.parse(input),
      70_000,
    );
  });
  ipcMain.handle(
    'hearth:provider:accounts:usage:consume-codex-reset',
    async (event, input: unknown) => {
      assertTrustedSender(event);
      return (await requireRuntimeClient()).request(
        'provider.accounts.usage.consumeCodexReset',
        CodexResetCreditConsumeInputSchema.parse(input),
        70_000,
      );
    },
  );
  ipcMain.handle('hearth:provider:maintain', async (event, input: unknown) => {
    assertTrustedSender(event);
    const client = await requireRuntimeClient();
    const preview = await client.request('provider.maintenance.prepare', {
      input: ProviderMaintenancePrepareInputSchema.parse(input),
    });
    if (!mainWindow || mainWindow.isDestroyed()) return null;
    const result = await dialog.showMessageBox(
      mainWindow,
      providerMaintenanceDialog(preview.action, preview.commandPreview),
    );
    if (result.response !== 0) return null;
    return client.request(
      'provider.maintenance.execute',
      { resolutionId: preview.resolutionId },
      610_000,
    );
  });
  ipcMain.handle('hearth:provider:generate-commit-message', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'provider.generateCommitMessage',
      GenerateCommitMessageInputSchema.parse(input),
      70_000,
    ),
  );
  ipcMain.handle(
    'hearth:provider:cancel-commit-message-generation',
    async (_event, workspaceId: unknown) =>
      (await requireRuntimeClient()).request('provider.cancelCommitMessageGeneration', {
        workspaceId: WorkspaceIdSchema.parse(workspaceId),
      }),
  );
  ipcMain.handle('hearth:terminal:agent-manage', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'terminal.agent.manage',
      TerminalAgentManageInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:manage', async (event, input: unknown) => {
    assertTrustedSender(event);
    const parsed = ChatManageInputSchema.parse(input);
    return (await requireRuntimeClient()).request(
      'chat.manage',
      parsed,
      parsed.action === 'restore' ? 900_000 : undefined,
    );
  });
  ipcMain.handle('hearth:chat:agents-action', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.agents.action',
      ChatAgentActionInputSchema.parse(input),
    );
  });
  for (const action of ['watch', 'unwatch'] as const) {
    ipcMain.handle(`hearth:chat:agents-${action}`, async (event, input: unknown) => {
      assertTrustedSender(event);
      return (await requireRuntimeClient()).request(
        `chat.agents.${action}`,
        ChatAgentWatchInputSchema.parse(input),
      );
    });
  }
  ipcMain.handle('hearth:chat:agents-read', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.agents.read',
      ChatAgentDetailInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:archived-list', async (event) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('chat.archived.list', {}, 900_000);
  });
  ipcMain.handle('hearth:chat:archived-delete', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.archived.delete',
      ArchivedChatDeleteInputSchema.parse(input),
      900_000,
    );
  });
  ipcMain.handle('hearth:chat:tab-open', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.tab.open',
      ChatTabOpenInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:branch', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.branch.create',
      ChatBranchInputSchema.parse(input),
      120_000,
    );
  });
  ipcMain.handle('hearth:chat:version-select', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.version.select',
      ChatVersionSelectInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:edit-draft', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.editDraft.update',
      ChatEditDraftInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:tab-create', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.tab.create',
      ChatTabCreateInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:tab-move-empty', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.tab.moveEmpty',
      ChatEmptyTabMoveInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:provider-history-list', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.providerHistory.list',
      ProviderHistoryListInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:provider-history-preview', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.providerHistory.preview',
      ProviderHistoryPreviewInputSchema.parse(input),
      70_000,
    );
  });
  ipcMain.handle('hearth:chat:provider-history-import', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.providerHistory.import',
      ProviderHistoryImportInputSchema.parse(input),
      70_000,
    );
  });
  ipcMain.handle('hearth:chat:session-access-inspect', async (event, threadId: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('chat.sessionAccess.inspect', {
      threadId: ThreadIdSchema.parse(threadId),
    });
  });
  const importChatAttachments = async (
    threadId: unknown,
    paths: unknown,
    imageCapacity: unknown,
  ) => {
    const parsedThreadId = ThreadIdSchema.parse(threadId);
    if (
      !Array.isArray(paths) ||
      paths.length === 0 ||
      paths.some((path) => typeof path !== 'string' || path.length === 0)
    )
      throw new Error('Attachment paths are invalid.');
    if (!Number.isInteger(imageCapacity) || Number(imageCapacity) < 0 || Number(imageCapacity) > 8)
      throw new Error('Image capacity is invalid.');
    return (await requireRuntimeClient()).request(
      'chat.attachments.import',
      { threadId: parsedThreadId, paths, imageCapacity: Number(imageCapacity) },
      900_000,
    );
  };
  ipcMain.handle(
    'hearth:chat:attachments-import',
    async (event, threadId: unknown, paths: unknown, imageCapacity: unknown) => {
      assertTrustedSender(event);
      return importChatAttachments(threadId, paths, imageCapacity);
    },
  );
  ipcMain.handle(
    'hearth:chat:attachments-pick',
    async (event, threadId: unknown, imageCapacity: unknown) => {
      assertTrustedSender(event);
      const options: Electron.OpenDialogOptions = {
        properties: ['openFile', 'multiSelections'],
      };
      const result = mainWindow
        ? await dialog.showOpenDialog(mainWindow, options)
        : await dialog.showOpenDialog(options);
      if (result.canceled || result.filePaths.length === 0) return { images: [], files: [] };
      return importChatAttachments(threadId, result.filePaths, imageCapacity);
    },
  );
  ipcMain.handle('hearth:chat:thread-states', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.thread.states',
      ChatThreadStatesInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:thread-get', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.thread.get',
      ChatThreadReadInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:thread-update-configuration', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.thread.updateConfiguration',
      ChatThreadConfigurationInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:draft-update', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.draft.update',
      ChatDraftUpdateInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:queue-action', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.queue.action',
      ChatQueueActionInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:submission-get', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.submission.get',
      ChatSubmissionKeySchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:submission-cancel', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.submission.cancel',
      ChatSendInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:submission-restore', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.submission.restore',
      ChatSubmissionRestoreInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:turn-start', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.turn.start',
      ChatSendInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:action', async (event, threadId: unknown, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.action',
      { threadId: ThreadIdSchema.parse(threadId), input: ChatActionSchema.parse(input) },
      70_000,
    );
  });
  ipcMain.handle('hearth:chat:turn-interrupt', async (event, threadId: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('chat.turn.interrupt', {
      threadId: ThreadIdSchema.parse(threadId),
    });
  });
  ipcMain.handle('hearth:chat:approval-respond', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.approval.respond',
      ApprovalResponseInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:chat:user-input-respond', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'chat.userInput.respond',
      UserInputResponseSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:git:status', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown };
    return (await requireRuntimeClient()).request('git.status', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
    });
  });
  ipcMain.handle('hearth:git:decorations', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown };
    return (await requireRuntimeClient()).request('git.decorations', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
    });
  });
  ipcMain.handle('hearth:git:compare', async (_event, input: unknown) => {
    const value = GitCompareInputSchema.parse(input);
    return (await requireRuntimeClient()).request('git.compare', value);
  });
  ipcMain.handle('hearth:git:history-context', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'git.historyContext',
      GitHistoryContextInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:git:history-count', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; scope?: unknown };
    return (await requireRuntimeClient()).request('git.historyCount', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      scope: GitHistoryScopeSchema.parse(value.scope),
    });
  });
  ipcMain.handle('hearth:git:history', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'git.history',
      GitHistoryInputSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:git:history-authors', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; scope?: unknown };
    return (await requireRuntimeClient()).request('git.historyAuthors', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      scope: GitHistoryScopeSchema.parse(value.scope),
    });
  });
  ipcMain.handle('hearth:git:commit-files', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; commit?: unknown };
    return (await requireRuntimeClient()).request('git.commitFiles', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      commit: GitRefSchema.parse(value.commit),
    });
  });
  ipcMain.handle('hearth:git:branches', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.branches', GitBranchesInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:git:branch-divergence', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'git.branchDivergence',
      GitBranchDivergenceInputSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:git:remotes', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown };
    return (await requireRuntimeClient()).request('git.remotes', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
    });
  });
  ipcMain.handle('hearth:git:export-patch', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'git.exportPatch',
      GitExportPatchInputSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:git:turn-changes', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.turnChanges', TurnChangesInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:git:diff', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; source?: unknown };
    return (await requireRuntimeClient()).request('git.diff', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      source: GitDiffSourceSchema.parse(value.source),
    });
  });
  ipcMain.handle('hearth:git:change', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.change', GitChangeInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:git:commit', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.commit', GitCommitInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:git:create-tag', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.createTag', GitTagCreateInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:git:branch', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.branch', GitBranchActionInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:git:recover', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.recover', GitRecoveryInputSchema.parse(input)),
  );
  ipcMain.handle('hearth:git:remote', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'git.remote',
      GitRemoteActionInputSchema.parse(input),
      130_000,
    ),
  );
  ipcMain.handle('hearth:files:list-directory', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; relativePath?: unknown };
    return (await requireRuntimeClient()).request('files.listDirectory', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePath: FileRelativePathSchema.parse(value.relativePath),
    });
  });
  ipcMain.handle('hearth:files:search', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('files.search', FileSearchInputSchema.parse(input)),
  );
  const previewOwners = new WeakMap<Electron.WebContents, RuntimeClient>();
  const trackFileOwner = (sender: Electron.WebContents, client: RuntimeClient) => {
    const event = { sender };
    const ownerId = String(sender.id);
    if (!previewOwners.has(event.sender)) {
      const owner = event.sender;
      const release = () => {
        externalFileAccess.revokeOwner(ownerId);
        void previewOwners
          .get(owner)
          ?.request('files.preview.closeOwner', { ownerId })
          .catch(() => undefined);
      };
      owner.once('destroyed', () => {
        release();
        previewOwners.delete(owner);
      });
      owner.on('render-process-gone', release);
      owner.on('did-navigate', release);
    }
    previewOwners.set(event.sender, client);
  };
  ipcMain.handle('hearth:files:external:inspect', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = ExternalPathInspectInputSchema.parse(input);
    await (
      await requireRuntimeClient()
    ).request('workspaceSession.get', { workspaceId: value.workspaceId });
    return (await requireRuntimeClient()).request('files.external.inspect', value);
  });
  ipcMain.handle('hearth:files:external:open', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = ExternalFileOpenInputSchema.parse(input);
    const client = await requireRuntimeClient();
    const ownerId = String(event.sender.id);
    const frame = event.senderFrame;
    const host = await client.request('files.external.context', { workspaceId: value.workspaceId });
    trackFileOwner(event.sender, client);
    const canonical =
      host.kind === 'ssh'
        ? value.absolutePath
        : await externalFileAccess.authorize(ownerId, value.workspaceId, value.absolutePath);
    if (!canonical) return null;
    if (event.sender.isDestroyed() || !frame || frame.isDestroyed())
      throw new Error('File window closed.');
    const access = await client.request('files.external.open', {
      ...value,
      absolutePath: canonical,
      ownerId,
      canonicalize: host.kind === 'ssh',
    });
    if (event.sender.isDestroyed() || frame.isDestroyed()) {
      await client.request('files.external.close', { accessId: access.accessId, ownerId });
      throw new Error('File window closed.');
    }
    return access;
  });
  ipcMain.handle('hearth:files:external:preview', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('files.external.preview', {
      ...ExternalFileAccessInputSchema.parse(input),
      ownerId: String(event.sender.id),
    });
  });
  ipcMain.handle('hearth:files:external:close', async (event, input: unknown) => {
    assertTrustedSender(event);
    await (
      await requireRuntimeClient()
    ).request('files.external.close', {
      ...ExternalFileAccessInputSchema.parse(input),
      ownerId: String(event.sender.id),
    });
    return null;
  });
  ipcMain.handle('hearth:files:external:open-with', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = input as { accessId?: unknown; applicationId?: unknown };
    const applicationId = ExternalApplicationIdSchema.parse(value.applicationId);
    const target = await (
      await requireRuntimeClient()
    ).request('files.external.target', {
      ...ExternalFileAccessInputSchema.parse(input),
      ownerId: String(event.sender.id),
    });
    await externalApplications.open(applicationId, target);
    return null;
  });
  ipcMain.handle('hearth:files:preview:open', async (event, input: unknown) => {
    assertTrustedSender(event);
    const frame = event.senderFrame;
    const client = await requireRuntimeClient();
    const ownerId = String(event.sender.id);
    trackFileOwner(event.sender, client);
    const resource = await client.request('files.preview.open', {
      ...FilePreviewOpenInputSchema.parse(input),
      ownerId,
    });
    if (event.sender.isDestroyed() || !frame || frame.isDestroyed()) {
      await client
        .request('files.preview.close', { ownerId, resourceId: resource.resourceId })
        .catch(() => undefined);
      throw new Error('Preview window closed.');
    }
    return resource;
  });
  ipcMain.handle('hearth:files:preview:read', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('files.preview.read', {
      ...FilePreviewReadInputSchema.parse(input),
      ownerId: String(event.sender.id),
    });
  });
  ipcMain.handle('hearth:files:preview:close', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('files.preview.close', {
      ...FilePreviewCloseInputSchema.parse(input),
      ownerId: String(event.sender.id),
    });
  });
  ipcMain.handle('hearth:files:read', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; relativePath?: unknown };
    return (await requireRuntimeClient()).request('files.read', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePath: FileRelativePathSchema.parse(value.relativePath),
    });
  });
  ipcMain.handle('hearth:files:resolve-references', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; relativePaths?: unknown };
    return (await requireRuntimeClient()).request('files.resolveReferences', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePaths: FileRelativePathSchema.array().max(100).parse(value.relativePaths),
    });
  });
  ipcMain.handle('hearth:files:write-text', async (_event, input: unknown) => {
    const value = input as {
      workspaceId?: unknown;
      relativePath?: unknown;
      content?: unknown;
    };
    if (typeof value.content !== 'string') throw new Error('File content must be text.');
    return (await requireRuntimeClient()).request('files.writeText', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePath: FileRelativePathSchema.parse(value.relativePath),
      content: value.content,
    });
  });
  ipcMain.handle('hearth:files:write-text-conditional', async (_event, input: unknown) => {
    const value = input as {
      workspaceId?: unknown;
      relativePath?: unknown;
      content?: unknown;
      baseline?: unknown;
    };
    if (typeof value.content !== 'string') throw new Error('File content must be text.');
    return (await requireRuntimeClient()).request('files.writeTextConditional', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePath: FileRelativePathSchema.parse(value.relativePath),
      content: value.content,
      baseline: FileDiskBaselineSchema.parse(value.baseline),
    });
  });
  ipcMain.handle('hearth:files:create-entry', async (_event, input: unknown) => {
    const value = input as {
      workspaceId?: unknown;
      parentRelativePath?: unknown;
      name?: unknown;
      kind?: unknown;
    };
    try {
      if (value.kind !== 'file' && value.kind !== 'directory')
        throw new Error('File entry kind is invalid.');
      const result = await (
        await requireRuntimeClient()
      ).request('files.createEntry', {
        workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
        parentRelativePath: FileRelativePathSchema.parse(value.parentRelativePath),
        name: FileEntryNameSchema.parse(value.name),
        kind: value.kind,
      });
      return { ok: true, result };
    } catch (error) {
      return { ok: false, reason: fileOperationFailureReason(error) };
    }
  });
  ipcMain.handle('hearth:files:rename-entry', async (_event, input: unknown) => {
    const value = input as {
      workspaceId?: unknown;
      relativePath?: unknown;
      name?: unknown;
    };
    try {
      const result = await (
        await requireRuntimeClient()
      ).request('files.renameEntry', {
        workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
        relativePath: FileRelativePathSchema.parse(value.relativePath),
        name: FileEntryNameSchema.parse(value.name),
      });
      return { ok: true, result };
    } catch (error) {
      return { ok: false, reason: fileOperationFailureReason(error) };
    }
  });
  ipcMain.handle('hearth:files:copy-entry', async (_event, input: unknown) => {
    const value = input as {
      workspaceId?: unknown;
      sourceRelativePath?: unknown;
      destinationDirectoryRelativePath?: unknown;
    };
    return (await requireRuntimeClient()).request('files.copyEntry', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      sourceRelativePath: FileRelativePathSchema.parse(value.sourceRelativePath),
      destinationDirectoryRelativePath: FileRelativePathSchema.parse(
        value.destinationDirectoryRelativePath,
      ),
    });
  });
  ipcMain.handle('hearth:files:copy-native-entry', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = input as { workspaceId?: unknown; relativePath?: unknown };
    const target = await (
      await requireRuntimeClient()
    ).request('files.resolveNativeTarget', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePath: FileRelativePathSchema.parse(value.relativePath),
      purpose: 'clipboard',
    });
    await copyNativeEntryToClipboard(target.absolutePath);
    return null;
  });
  ipcMain.handle('hearth:files:copy-text', (event, input: unknown) => {
    assertTrustedSender(event);
    if (typeof input !== 'string' || input.length > 32_768)
      throw new Error('Clipboard text is invalid.');
    clipboard.writeText(input);
    return null;
  });
  ipcMain.handle('hearth:files:download', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = input as { workspaceId?: unknown; relativePath?: unknown };
    const workspaceId = WorkspaceIdSchema.parse(value.workspaceId);
    const relativePath = FileRelativePathSchema.parse(value.relativePath);
    const save = await dialog.showSaveDialog({
      defaultPath: path.basename(relativePath),
      title: 'Download file',
    });
    if (save.canceled || !save.filePath) return null;
    const client = await requireRuntimeClient();
    const ownerId = `download:${randomUUID()}`;
    const resource = await client.request('files.preview.open', {
      workspaceId,
      relativePath,
      ownerId,
      download: true,
    });
    const temporary = path.join(path.dirname(save.filePath), `.hearth-download-${randomUUID()}`);
    let output: Awaited<ReturnType<typeof openFile>> | undefined;
    try {
      output = await openFile(temporary, 'wx', 0o600);
      for (let offset = 0; offset < resource.size;) {
        const bytes = await client.request('files.preview.read', {
          resourceId: resource.resourceId,
          version: resource.version,
          ownerId,
          offset,
          length: Math.min(1048576, resource.size - offset),
        });
        if (!bytes.length) throw new Error('The source file ended before its recorded size.');
        await output.writeFile(bytes);
        offset += bytes.length;
      }
      await output.sync();
      await output.close();
      output = undefined;
      await rename(temporary, save.filePath);
      return null;
    } finally {
      await output?.close();
      await rm(temporary, { force: true });
      await client
        .request('files.preview.close', { resourceId: resource.resourceId, ownerId })
        .catch(() => undefined);
    }
  });
  ipcMain.handle('hearth:files:reveal-entry', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = input as { workspaceId?: unknown; relativePath?: unknown };
    const target = await (
      await requireRuntimeClient()
    ).request('files.resolveNativeTarget', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePath: FileRelativePathSchema.parse(value.relativePath),
      purpose: 'reveal',
    });
    shell.showItemInFolder(target.absolutePath);
    return null;
  });
  ipcMain.handle('hearth:external-application:list', async (event) => {
    assertTrustedSender(event);
    return externalApplications.listAvailable();
  });
  ipcMain.handle('hearth:files:open-with', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = OpenWithApplicationInputSchema.parse(input);
    const target = await (
      await requireRuntimeClient()
    ).request('files.resolveNativeTarget', {
      workspaceId: value.workspaceId,
      relativePath: value.relativePath,
      purpose: 'open',
    });
    await externalApplications.open(value.applicationId, target);
    return null;
  });
  ipcMain.handle('hearth:files:trash-entry', async (event, input: unknown) => {
    assertTrustedSender(event);
    const value = input as { workspaceId?: unknown; relativePath?: unknown };
    const relativePath = FileRelativePathSchema.parse(value.relativePath);
    if (!relativePath) throw new Error('The Workspace root cannot be moved to Trash.');
    const target = await (
      await requireRuntimeClient()
    ).request('files.resolveNativeTarget', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePath,
      purpose: 'trash',
    });
    await shell.trashItem(target.absolutePath);
    return null;
  });
  ipcMain.handle('hearth:files:watch', async (event, workspaceId: unknown) => {
    const parsedWorkspaceId = WorkspaceIdSchema.parse(workspaceId);
    bindWatchOwner(event.sender);
    if (!fileWatchRegistry.retain(event.sender.id, parsedWorkspaceId)) return null;
    try {
      await ensureRuntimeFileWatch(await requireRuntimeClient(), parsedWorkspaceId);
      event.sender.send('hearth:files:changed', {
        eventId: crypto.randomUUID(),
        type: 'files.changed',
        createdAt: new Date().toISOString(),
        workspaceId: parsedWorkspaceId,
        origin: 'lifecycle',
        overflow: true,
        changes: [],
      });
      return null;
    } catch (error) {
      fileWatchRegistry.release(event.sender.id, parsedWorkspaceId);
      throw error;
    }
  });
  ipcMain.handle('hearth:files:unwatch', async (event, workspaceId: unknown) => {
    const parsedWorkspaceId = WorkspaceIdSchema.parse(workspaceId);
    if (fileWatchRegistry.release(event.sender.id, parsedWorkspaceId)) {
      await stopRuntimeFileWatch(parsedWorkspaceId);
    }
    return null;
  });
  ipcMain.handle('hearth:git:watch', async (event, workspaceId: unknown) => {
    const parsedWorkspaceId = WorkspaceIdSchema.parse(workspaceId);
    bindWatchOwner(event.sender);
    if (!gitWatchRegistry.retain(event.sender.id, parsedWorkspaceId)) return null;
    try {
      await ensureRuntimeGitWatch(await requireRuntimeClient(), parsedWorkspaceId);
      // A newly established watcher starts from a fresh baseline and cannot report changes
      // that happened while it was stopped, so force one Renderer reconciliation.
      event.sender.send('hearth:git:changed', {
        eventId: crypto.randomUUID(),
        type: 'git.changed',
        createdAt: new Date().toISOString(),
        workspaceId: parsedWorkspaceId,
        origin: 'lifecycle',
      });
      return null;
    } catch (error) {
      gitWatchRegistry.release(event.sender.id, parsedWorkspaceId);
      throw error;
    }
  });
  ipcMain.handle('hearth:git:unwatch', async (event, workspaceId: unknown) => {
    const parsedWorkspaceId = WorkspaceIdSchema.parse(workspaceId);
    if (gitWatchRegistry.release(event.sender.id, parsedWorkspaceId)) {
      await stopRuntimeGitWatch(parsedWorkspaceId);
    }
    return null;
  });
  ipcMain.handle('hearth:notebook:run-python-cell', async (_event, input: unknown) => {
    const value = input as {
      workspaceId?: unknown;
      relativePath?: unknown;
      code?: unknown;
      preamble?: unknown;
    };
    if (
      typeof value.code !== 'string' ||
      (value.preamble !== undefined && typeof value.preamble !== 'string')
    )
      throw new Error('Notebook source must be text.');
    return (await requireRuntimeClient()).request(
      'notebook.runPythonCell',
      {
        workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
        relativePath: FileRelativePathSchema.parse(value.relativePath),
        code: value.code,
        ...(value.preamble === undefined ? {} : { preamble: value.preamble }),
      },
      70_000,
    );
  });
  ipcMain.handle('hearth:ssh-target:list', async () =>
    (await requireRuntimeClient()).request('sshTarget.list', {}),
  );
  ipcMain.handle('hearth:ssh-forward:list', async (event) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('sshForward.list', {});
  });
  ipcMain.handle('hearth:ssh-forward:create', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'sshForward.create',
      SshPortForwardSchema.pick({
        connectionProfileId: true,
        remoteHost: true,
        remotePort: true,
      }).parse(input),
      600_000,
    );
  });
  ipcMain.handle('hearth:ssh-forward:remove', async (event, id: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('sshForward.remove', {
      id: SshPortForwardSchema.shape.id.parse(id),
    });
  });
  ipcMain.handle('hearth:ssh-connection:list', async (event) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('sshConnection.list', {});
  });
  ipcMain.handle('hearth:ssh-connection:prompts', async (event) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('sshConnection.prompts', {});
  });
  ipcMain.handle('hearth:ssh-connection:connect', async (event, id: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'sshConnection.connect',
      { id: SshConnectionProfileIdSchema.parse(id) },
      900_000,
    );
  });
  ipcMain.handle('hearth:ssh-connection:disconnect', async (event, id: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('sshConnection.disconnect', {
      id: SshConnectionProfileIdSchema.parse(id),
    });
  });
  ipcMain.handle('hearth:ssh-connection:answer', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'sshConnection.answer',
      SshPromptAnswerSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:ssh-passwordless:list', async (event) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('sshPasswordless.list', {});
  });
  ipcMain.handle('hearth:ssh-passwordless:start', async (event, input: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request(
      'sshPasswordless.start',
      SshPasswordlessStartSchema.parse(input),
    );
  });
  ipcMain.handle('hearth:ssh-passwordless:cancel', async (event, operationId: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('sshPasswordless.cancel', {
      operationId: SshPasswordlessOperationSchema.parse({ operationId }).operationId,
    });
  });
  ipcMain.handle('hearth:ssh-passwordless:disable', async (event, id: unknown) => {
    assertTrustedSender(event);
    return (await requireRuntimeClient()).request('sshPasswordless.disable', {
      id: SshConnectionProfileIdSchema.parse(id),
    });
  });
  ipcMain.handle('hearth:ssh-target:add', async (_event, target: unknown) =>
    (await requireRuntimeClient()).request('sshTarget.add', {
      target: SshTargetCreateSchema.parse(target),
    }),
  );
  ipcMain.handle('hearth:ssh-target:update', async (_event, input: unknown) => {
    const value = input as { id?: unknown; patch?: unknown };
    return (await requireRuntimeClient()).request('sshTarget.update', {
      id: SshConnectionProfileIdSchema.parse(value.id),
      patch: SshTargetUpdateSchema.parse(value.patch),
    });
  });
  ipcMain.handle('hearth:ssh-target:remove', async (_event, id: unknown) =>
    (await requireRuntimeClient()).request('sshTarget.remove', {
      id: SshConnectionProfileIdSchema.parse(id),
    }),
  );
  ipcMain.handle('hearth:ssh-target:list-config-hosts', async (_event, query?: unknown) =>
    (await requireRuntimeClient()).request('sshTarget.listConfigHosts', {
      ...(query === undefined ? {} : { query: String(query) }),
    }),
  );
  ipcMain.handle('hearth:ssh-target:import-config', async (_event, aliases?: unknown) =>
    (await requireRuntimeClient()).request('sshTarget.importConfig', {
      ...(aliases === undefined ? {} : { aliases: zodStringArray(aliases) }),
    }),
  );
  ipcMain.handle('hearth:ssh-target:resolve', async (_event, id: unknown) =>
    (await requireRuntimeClient()).request('sshTarget.resolve', {
      id: SshConnectionProfileIdSchema.parse(id),
    }),
  );

  ipcMain.handle('hearth:terminal:create', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.create',
      TerminalCreateParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:create-provider-tab', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.providerTab.create',
      TerminalProviderTabCreateInputSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:write', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.write',
      TerminalWriteParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:annotation-draft', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.annotationDraft.stage',
      TerminalAnnotationDraftParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:clipboard-image', async (event, input: unknown) => {
    assertTrustedSender(event);
    const image = clipboard.readImage();
    if (image.isEmpty()) return null;
    const { width, height } = image.getSize();
    if (width <= 0 || height <= 0 || width * height > 20_000_000)
      throw new Error('Clipboard image is too large.');
    const png = image.toPNG();
    if (png.length > 10 * 1024 * 1024) throw new Error('Clipboard image is too large.');
    return (await requireRuntimeClient()).request(
      'terminal.clipboardImage.stage',
      TerminalClipboardImageParamsSchema.parse({
        sessionId: input,
        dataUrl: `data:image/png;base64,${png.toString('base64')}`,
      }),
    );
  });
  ipcMain.handle('hearth:terminal:resize', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.resize',
      TerminalResizeParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:signal', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.signal',
      TerminalSignalParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:inspect-close', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.inspectClose',
      TerminalCloseGuardParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:close', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.close',
      TerminalCloseParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:close-tab', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.closeTab',
      TerminalCloseTabParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:list', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('terminal.list', TerminalListParamsSchema.parse(input)),
  );
  ipcMain.handle('hearth:terminal:get-snapshot', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.getSnapshot',
      TerminalGetSnapshotParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:ack-data', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.ackData',
      TerminalAckDataParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:ready', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.ready',
      TerminalReadyParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:set-visibility', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.setVisibility',
      TerminalSetVisibilityParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:clear', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.clear',
      TerminalClearParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:resolve-link-target', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.classifyLinkTarget',
      TerminalClassifyLinkTargetParamsSchema.parse(input),
    ),
  );
  ipcMain.handle('hearth:terminal:open-link-target', async (event, input: unknown) => {
    assertTrustedSender(event);
    const params = TerminalResolveLinkTargetParamsSchema.parse(input);
    await terminalLinkAccess.open(params);
    return null;
  });
  ipcMain.handle('hearth:external:open', async (_event, input: unknown) => {
    const url = new URL(String(input));
    if (!['http:', 'https:'].includes(url.protocol))
      throw new Error('Only HTTP and HTTPS links are supported.');
    await shell.openExternal(url.toString());
  });
}

function zodStringArray(value: unknown): string[] {
  if (
    !Array.isArray(value) ||
    value.length > 100 ||
    value.some((entry) => typeof entry !== 'string' || !entry)
  )
    throw new Error('SSH aliases are invalid.');
  return value;
}

/**
 * Creates the primary application window with an isolated renderer.
 */
function createWindow(): void {
  rendererCloseApproved = false;
  rendererReady = false;
  mcpRendererReady = false;
  rendererProcessGone = false;
  clearPendingCloseRequest();
  const windowSizePath = path.join(app.getPath('userData'), WINDOW_SIZE_FILE_NAME);
  const workAreaSize = screen.getPrimaryDisplay().workAreaSize;
  const initialState = readWindowState(windowSizePath, {
    defaultSize: DEFAULT_WINDOW_SIZE,
    minSize: MINIMUM_WINDOW_SIZE,
    maxSize: workAreaSize,
  });
  const window = new BrowserWindow({
    width: initialState.width,
    height: initialState.height,
    minWidth: MINIMUM_WINDOW_SIZE.width,
    minHeight: MINIMUM_WINDOW_SIZE.height,
    show: false,
    backgroundColor: nativeTheme.shouldUseDarkColors ? '#0a0a0a' : '#ffffff',
    ...(process.platform === 'darwin'
      ? {
          titleBarStyle: 'hiddenInset' as const,
          trafficLightPosition: { x: 16, y: 21 },
        }
      : { icon: resolveApplicationIconPath() }),
    webPreferences: {
      preload: path.join(__dirname, 'preload.js'),
      contextIsolation: true,
      devTools: !app.isPackaged,
      nodeIntegration: false,
      sandbox: true,
      webviewTag: true,
    },
  });
  if (initialState.maximized) window.maximize();
  mainWindow = window;
  if (process.env.HEARTH_TERMINAL_TRACE === '1') {
    // Forward only the bounded, content-free diagnostic channel to the development log.
    window.webContents.on('console-message', (event) => {
      if (event.message.startsWith('[terminal-trace]')) console.debug(event.message);
    });
  }
  window.webContents.on('before-input-event', (_event, input) => {
    window.webContents.setIgnoreMenuShortcuts(
      browserGuests.suppressHostMenuShortcut(window.webContents, input),
    );
  });
  const detachNativeTextContextMenu = installNativeTextContextMenu(window.webContents, window);
  window.once('closed', detachNativeTextContextMenu);
  window.once('ready-to-show', () => {
    if (!window.isDestroyed()) window.show();
  });
  installPrivilegedNavigationPolicy(
    window.webContents,
    (url) => shell.openExternal(url),
    MAIN_WINDOW_VITE_DEV_SERVER_URL,
  );
  /** Restricts every guest before Chromium creates its renderer process. */
  window.webContents.on('will-attach-webview', (event, webPreferences, params) => {
    if (
      !isAllowedBrowserPartition(params.partition ?? '') ||
      !isAllowedBrowserGuestUrl(params.src)
    ) {
      event.preventDefault();
      return;
    }
    webPreferences.preload = path.join(__dirname, 'browser-annotation.js');
    webPreferences.nodeIntegration = false;
    webPreferences.nodeIntegrationInSubFrames = false;
    // The sandboxed annotation preload shares the page world only to inspect React ownership metadata.
    webPreferences.contextIsolation = false;
    webPreferences.sandbox = true;
    webPreferences.webSecurity = true;
    webPreferences.allowRunningInsecureContent = false;
  });
  /** Keeps subsequent guest navigation and browser-created windows inside the same URL policy. */
  window.webContents.on('did-attach-webview', (_event, guest) => {
    guest.setWindowOpenHandler(({ url }) => {
      if (/^https?:\/\//i.test(url)) void shell.openExternal(url);
      return { action: 'deny' };
    });
    guest.on('will-navigate', (event, url) => {
      if (!isAllowedBrowserGuestUrl(url)) event.preventDefault();
    });
    guest.on('will-redirect', (event, url) => {
      if (!isAllowedBrowserGuestUrl(url)) event.preventDefault();
    });
    guest.session.setPermissionRequestHandler((_contents, _permission, callback) =>
      callback(false),
    );
  });
  const webContentsId = window.webContents.id;
  const recoveryPolicy = new RendererRecoveryPolicy(RENDERER_RECOVERY_WINDOW_MS);
  let windowSizeSaveTimer: ReturnType<typeof setTimeout> | undefined;

  /** Saves the latest normal bounds and whether the native window is maximized. */
  const persistWindowState = (): void => {
    if (windowSizeSaveTimer) clearTimeout(windowSizeSaveTimer);
    windowSizeSaveTimer = undefined;
    if (window.isDestroyed()) return;
    const { width, height } = window.getNormalBounds();
    if (
      !writeWindowState(windowSizePath, {
        width,
        height,
        maximized: window.isMaximized(),
      })
    ) {
      console.error('Failed to persist Hearth window state.');
    }
  };

  window.on('resize', () => {
    if (window.isMaximized() || window.isFullScreen()) return;
    if (windowSizeSaveTimer) clearTimeout(windowSizeSaveTimer);
    windowSizeSaveTimer = setTimeout(persistWindowState, WINDOW_SIZE_SAVE_DELAY_MS);
  });
  window.on('maximize', persistWindowState);
  window.on('unmaximize', persistWindowState);
  window.on('enter-full-screen', () => {
    if (!window.webContents.isDestroyed()) {
      window.webContents.send('hearth:system:window-full-screen-changed', true);
    }
  });
  window.on('leave-full-screen', () => {
    if (!window.webContents.isDestroyed()) {
      window.webContents.send('hearth:system:window-full-screen-changed', false);
    }
  });

  window.webContents.on('render-process-gone', (_event, details) => {
    rendererReady = false;
    mcpRendererReady = false;
    rendererProcessGone = true;
    const reason = details.reason as RendererExitReason;
    const action = recoveryPolicy.decide(reason, Date.now());
    console.error('Hearth Renderer exited.', {
      action,
      exitCode: details.exitCode,
      reason,
      webContentsId,
    });
    if (action === 'ignore' || window.isDestroyed()) return;
    if (action === 'reload') {
      window.webContents.reload();
      return;
    }
    void dialog
      .showMessageBox(window, {
        type: 'error',
        title: 'Hearth Renderer stopped',
        message: 'The application view crashed again shortly after recovery.',
        detail: `Reason: ${reason}. Reload the view to try again, or close this window.`,
        buttons: ['Reload', 'Close Window'],
        defaultId: 0,
        cancelId: 1,
        noLink: true,
      })
      .then(({ response }) => {
        if (window.isDestroyed()) return;
        if (response === 0) {
          recoveryPolicy.reset();
          window.webContents.reload();
        } else {
          window.close();
        }
      });
  });
  window.webContents.on('did-finish-load', () => {
    rendererProcessGone = false;
  });
  window.webContents.on('did-start-loading', () => {
    rendererReady = false;
    mcpRendererReady = false;
    clearPendingCloseRequest();
  });

  window.on('closed', () => {
    clearPendingCloseRequest();
    if (windowSizeSaveTimer) clearTimeout(windowSizeSaveTimer);
    if (mainWindow === window) mainWindow = undefined;
  });
  window.on('close', (event) => {
    persistWindowState();
    const action = resolveWindowCloseAction({
      approved: rendererCloseApproved || quitCompleted,
      rendererReady,
      rendererProcessGone,
      rendererCrashed: window.webContents.isCrashed?.() ?? false,
    });
    if (action === 'request-confirmation') {
      event.preventDefault();
      requestRendererClose(false);
      return;
    }
    void runtimeClient?.request('runtime.flush', {}, 5_000).catch(() => undefined);
  });

  if (MAIN_WINDOW_VITE_DEV_SERVER_URL) {
    void window.loadURL(MAIN_WINDOW_VITE_DEV_SERVER_URL);
  } else {
    void window.loadFile(path.join(__dirname, `../renderer/${MAIN_WINDOW_VITE_NAME}/index.html`));
  }
}

void app.whenReady().then(async () => {
  if (!primaryInstance) return;
  // Use the system appearance until the Renderer sends the persisted application preference.
  applyApplicationIconTheme(nativeTheme.shouldUseDarkColors ? 'dark' : 'light');
  desktopLocale = resolveTerminalLinkLocale(app.getPreferredSystemLanguages());
  await initializeMainI18n(desktopLocale);
  const powerFile = path.join(app.getPath('userData'), 'power-preferences.json');
  powerService = new PowerService(
    readPowerPreferences(powerFile),
    powerSaveBlocker,
    (preferences) => writePowerPreferences(powerFile, preferences),
  );
  powerService.subscribe((status) => {
    if (mainWindow && !mainWindow.isDestroyed())
      mainWindow.webContents.send('hearth:power:changed', status);
  });
  registerDesktopHandlers();
  startRuntime();
  createWindow();
  void notificationService.requestInitialPermission();
  hostThermalState = powerMonitor.getCurrentThermalState();
  powerMonitor.on('suspend', () => {
    hostSuspended = true;
    updateProviderHostPower();
  });
  powerMonitor.on('resume', () => {
    powerAgents.refresh();
    powerService?.reconcile();
    hostSuspended = false;
    updateProviderHostPower();
    mainWindow?.webContents.send('hearth:system:resume');
  });
  powerMonitor.on('lock-screen', () => {
    hostLocked = true;
    updateProviderHostPower();
  });
  powerMonitor.on('unlock-screen', () => {
    hostLocked = false;
    updateProviderHostPower();
  });
  powerMonitor.on('thermal-state-change', ({ state }) => {
    hostThermalState = state;
    updateProviderHostPower();
  });
  powerMonitor.on('speed-limit-change', ({ limit }) => {
    hostLowPower = limit < 100;
    updateProviderHostPower();
  });
});

app.on('window-all-closed', () => {
  if (process.platform !== 'darwin') {
    app.quit();
  }
});

app.on('activate', () => {
  if (!mainWindow) {
    createWindow();
  }
});

app.on('before-quit', (event) => {
  if (quitCompleted) {
    browserGuests.closeAll();
    return;
  }
  if (!rendererCloseApproved && mainWindow && !mainWindow.isDestroyed()) {
    event.preventDefault();
    if (!rendererReady || rendererProcessGone || (mainWindow.webContents.isCrashed?.() ?? false)) {
      rendererCloseApproved = true;
      app.quit();
      return;
    }
    requestRendererClose(true);
    return;
  }
  event.preventDefault();
  if (quitting) return;
  quitting = true;
  powerAgents.disconnect();
  powerService?.dispose();
  browserGuests.closeAll();
  if (restartTimer) clearTimeout(restartTimer);
  if (runtimeStabilityTimer) clearTimeout(runtimeStabilityTimer);
  void (async () => {
    await Promise.all([...skillsCliHosts].map((host) => host.close()));
    try {
      await runtimeClient?.request('runtime.flush', {}, 5_000);
    } catch {
      /* Terminal shutdown can still use the last durable Workspace snapshot. */
    }
    try {
      await runtimeClient?.request('terminal.shutdownAll', {}, 5_000);
    } catch {
      /* OS ownership helpers remain the final fallback. */
    }
    try {
      await runtimeClient?.request('runtime.flush', {}, 5_000);
    } catch {
      /* Shutdown continues after bounded persistence failure. */
    }
    runtimeClient?.close();
    runtimeClient = undefined;
    runtimeProcess?.kill();
    runtimeProcess = undefined;
    quitCompleted = true;
    app.quit();
  })();
});
import { registerSimulatorHandlers } from './simulator-handlers';

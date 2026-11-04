import { WindowsMenuService } from './windows-menu';
import {
  windowsAppIdentity,
  prepareWindowsAppIdentity,
  removeDevelopmentShortcuts,
  watchDevelopmentShortcuts,
} from './windows-app-identity';
import { SidebarPinInputSchema, SidebarMoveInputSchema } from '@hearth/contracts';
import { AppUpdateService } from './app-update-service';
import { createAppUpdateClient } from './app-update-client';
import { readLastUpdateCheck, writeLastUpdateCheck } from './app-update-preferences';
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
  ScriptCreateManyInputSchema,
  ScriptDiscoverInputSchema,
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
import { showMainWindowWhenReady } from './window-startup';
import {
  windowsChromeOptions,
  rememberWindowsHeaderAppearance,
  installWindowsChrome,
} from './windows-chrome';
import { isWindowsHeaderAppearance } from '../window-chrome';
import { installNativeTextContextMenu } from './native-text-context-menu';
import { resolveRuntimeModuleSearchPath } from './runtime-module-search-path';
import { sanitizeRuntimeEnvironment } from './runtime-environment';

const MAIN_WINDOW_VITE_DEV_SERVER_URL = app.isPackaged
  ? undefined
  : process.env.ELECTRON_RENDERER_URL;
const MAIN_WINDOW_VITE_NAME = 'main_window';

type ApplicationIconTheme = 'light' | 'dark';

const APPLICATION_ICON_BASE_NAMES: Record<ApplicationIconTheme, string> = {
  light: 'Hearth',
  dark: 'Hearth-dark',
};
let applicationIconTheme: ApplicationIconTheme = 'light';
let runtimeProcess: Electron.UtilityProcess | undefined;
let runtimeClient: RuntimeClient | undefined;
let mainWindow: BrowserWindow | undefined;
const detachedTabs = new DetachedTabManager({
  main: () => mainWindow,
  showMain: () => {
    if (!mainWindow || mainWindow.isDestroyed()) createWindow();
    mainWindow!.show();
    return mainWindow!;
  },
  session: async (workspaceId) =>
    (await requireRuntimeClient()).request('workspaceSession.get', { workspaceId }),
  geometryFile: () => path.join(app.getPath('userData'), 'detached-tab-windows.json'),
});

function sendRuntimeEvent(channel: string, value?: unknown): void {
  mainWindow?.webContents.send(channel, value);
}

/** Privileged operations originate only from the shared workbench Renderer. */
function handleDesktopInvoke(
  channel: string,
  listener: Parameters<typeof ipcMain.handle>[1],
): void {
  ipcMain.handle(channel, async (event, ...args) => {
    assertTrustedSender(event);
    if (channel !== 'hearth:system:set-locale') await desktopLocaleReady;
    const result = await listener(event, ...args);
    if (channel === 'hearth:workspace-session:update')
      detachedTabs.observeSession(WorkspaceSessionSchema.parse(result));
    if (channel === 'hearth:chat:version-select' || channel === 'hearth:chat:branch')
      detachedTabs.observeSession(
        WorkspaceSessionSchema.parse((result as { workspaceSession: unknown }).workspaceSession),
      );
    return result;
  });
}
const notificationService = new NotificationService((target) => {
  if (detachedTabs.focusNotification(target)) return;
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
let finalizingDetachedClose = false;
const skillsCliHosts = new Set<SkillsCliHost>();
let quitCompleted = false;
let rendererCloseApproved = false;
let rendererReady = false;
let mcpRendererReady = false;
let workspaceRendererReady = false;
let updateStart: ReturnType<typeof setTimeout> | undefined;
function traceStartupPhase(phase: string): void {
  if (process.env.HEARTH_STARTUP_TRACE === '1')
    console.info('[startup]', JSON.stringify({ phase, elapsedMs: process.uptime() * 1_000 }));
}
let rendererProcessGone = false;
let closeRequestSequence = 0;
let pendingCloseRequest:
  { requestId: number; isQuitting: boolean; acknowledged: boolean } | undefined;
let quitRendererAckTimer: ReturnType<typeof setTimeout> | undefined;
let activeRuntimeInstanceId: RuntimeInstanceId | undefined;
let desktopLocale: DesktopLocale = 'en';
let desktopLocaleReady: Promise<unknown> = Promise.resolve();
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
  if (isQuitting && detachedTabs.size) window.show();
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
    if (updateQuitRequested) {
      updateQuitRequested = false;
      appUpdates.abortInstall(
        new Error('The workbench did not respond. Try again after it recovers.'),
      );
      return;
    }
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
  if (process.platform === 'win32')
    mainWindow?.setAppDetails({
      appId: windowsAppIdentity(app.isPackaged).appId,
      appIconPath: iconPath,
    });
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
const windowsMenus = new WindowsMenuService({
  packaged: app.isPackaged,
  platform: process.platform,
  window: () => mainWindow,
  target: (owner, id) => browserGuests.menuTarget(owner, id),
  quit: () => app.quit(),
});
mkdirSync(hearthDataRoot, { recursive: true });
app.setAppLogsPath();

const updatePreferencesFile = path.join(app.getPath('userData'), 'app-updates.json');
let updateQuitRequested = false;
const appUpdates = new AppUpdateService({
  currentVersion: app.getVersion(),
  mode: !app.isPackaged
    ? 'disabled'
    : process.platform === 'linux' && !process.env.APPIMAGE
      ? 'manual'
      : 'automatic',
  createClient: () => createAppUpdateClient(process.platform),
  changed: (snapshot) => sendRuntimeEvent('hearth:updates:changed', snapshot),
  lastCheckedAt: readLastUpdateCheck(updatePreferencesFile),
  persistLastCheckedAt: (time) => writeLastUpdateCheck(updatePreferencesFile, time),
  openRelease: (url) => shell.openExternal(url),
  requestInstall: () => {
    if (quitting || finalizingDetachedClose)
      throw new Error('Application shutdown is already in progress.');
    updateQuitRequested = true;
    app.quit();
  },
});

const primaryInstance = app.requestSingleInstanceLock();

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
      traceStartupPhase('runtime.ready');
      const recovering = runtimeReadyCount > 0;
      runtimeReadyCount += 1;
      terminalLinkAccess.clear();
      externalFileAccess.clear();
      const { port1, port2 } = new MessageChannelMain();
      child.postMessage({ type: 'runtime.connect' }, [port1]);
      if (mcpRendererReady) child.postMessage({ type: 'mcp.renderer.ready' });
      if (workspaceRendererReady) child.postMessage({ type: 'workspace.ready' });
      runtimeClient?.close();
      runtimeClient = new RuntimeClient(port2);
      powerAgents.connect(runtimeClient, message.runtimeInstanceId);
      updateProviderHostPower();
      activeRuntimeInstanceId = message.runtimeInstanceId;
      if (recovering) sendRuntimeEvent('hearth:lifecycle:runtime-restart');
      for (const resolve of runtimeWaiters) resolve(runtimeClient);
      runtimeWaiters.clear();
      runtimeClient.subscribe((event) => {
        if (event.event.type === 'runtime.error')
          console.error('Hearth runtime error', event.event.payload);
        if (event.event.type === 'terminal.exit')
          terminalLinkAccess.revokeSession(event.event.sessionId);
        if (event.event.type.startsWith('terminal.'))
          sendRuntimeEvent('hearth:terminal:event', event.event);
        if (event.event.type === 'project.clone.progress')
          sendRuntimeEvent('hearth:project:clone-progress', event.event);
        if (event.event.type === 'script.runs.changed')
          sendRuntimeEvent('hearth:script:runs-changed', event.event);
        if (event.event.type === 'files.changed')
          sendRuntimeEvent('hearth:files:changed', event.event);
        if (event.event.type === 'sidebar.changed')
          sendRuntimeEvent('hearth:sidebar:changed', null);
        if (event.event.type === 'simulator.changed')
          sendRuntimeEvent('hearth:simulator:changed', event.event);
        if (event.event.type === 'git.changed') sendRuntimeEvent('hearth:git:changed', event.event);
        if (event.event.type === 'provider.mcp.changed')
          sendRuntimeEvent('hearth:provider:mcp:changed', event.event.payload);
        if (event.event.type === 'plugins.changed') sendRuntimeEvent('hearth:plugins:changed');
        if (event.event.type === 'provider.skills.changed')
          sendRuntimeEvent('hearth:provider:skills:changed');
        if (event.event.type === 'provider.changed')
          sendRuntimeEvent('hearth:provider:changed', event.event);
        if (event.event.type.startsWith('ssh.'))
          sendRuntimeEvent('hearth:ssh-connection:event', event.event);
        if (event.event.type === 'provider.accountUsage.updated')
          sendRuntimeEvent('hearth:provider:account-usage-updated', event.event);
        if (event.event.type === 'chat.agent.updated')
          sendRuntimeEvent('hearth:chat:agent-updated', event.event);
        if (event.event.type === 'chat.updated')
          sendRuntimeEvent('hearth:chat:updated', event.event);
        if (event.event.type === 'agent.navigation.changed')
          sendRuntimeEvent('hearth:agent-navigation:changed', event);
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
      sendRuntimeEvent('hearth:terminal:event', {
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
  handleDesktopInvoke('hearth:detached-tabs:focus-main', () => {
    detachedTabs.focusMain();
    return null;
  });
  handleDesktopInvoke('hearth:detached-tabs:list', () => detachedTabs.list());
  handleDesktopInvoke('hearth:detached-tabs:open', (_event, input) =>
    detachedTabs.open(DetachedTabTargetSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:detached-tabs:relocate', async (_event, source, destination) => {
    await detachedTabs.relocate(
      DetachedTabTargetSchema.parse(source),
      DetachedTabTargetSchema.parse(destination),
    );
    return null;
  });
  handleDesktopInvoke('hearth:detached-tabs:focus', (_event, input) => {
    detachedTabs.focus(DetachedTabTargetSchema.parse(input));
    return null;
  });
  handleDesktopInvoke('hearth:detached-tabs:header-regions', (_event, input, regions) => {
    detachedTabs.setHeaderRegions(
      DetachedTabTargetSchema.parse(input),
      DetachedHeaderRegionsSchema.parse(regions),
    );
    return null;
  });
  handleDesktopInvoke('hearth:detached-tabs:control', (_event, input, action) => {
    detachedTabs.control(DetachedTabTargetSchema.parse(input), action);
    return null;
  });
  handleDesktopInvoke('hearth:detached-tabs:restore', async (_event, input, activate) => {
    await detachedTabs.restore(DetachedTabTargetSchema.parse(input), activate === true);
    return null;
  });
  handleDesktopInvoke('hearth:detached-tabs:ready', (_event, input, ticket) => {
    if (ticket !== undefined && typeof ticket !== 'string')
      throw new Error('Invalid window ticket.');
    detachedTabs.ready(DetachedTabTargetSchema.parse(input), ticket);
    return null;
  });
  handleDesktopInvoke('hearth:detached-tabs:returned', (_event, input, success) => {
    detachedTabs.returned(DetachedTabTargetSchema.parse(input), success !== false);
    return null;
  });
  handleDesktopInvoke('hearth:detached-tabs:closing', (_event, input, closing) => {
    if (typeof closing !== 'boolean') throw new Error('Invalid closing state.');
    detachedTabs.setClosing(DetachedTabTargetSchema.parse(input), closing);
    return null;
  });
  handleDesktopInvoke('hearth:detached-tabs:cancel', (_event, input, ticket) => {
    if (ticket !== undefined && typeof ticket !== 'string')
      throw new Error('Invalid window ticket.');
    detachedTabs.cancel(DetachedTabTargetSchema.parse(input), ticket);
    return null;
  });
  handleDesktopInvoke('hearth:detached-tabs:flushed', (_event, id, success) => {
    if (typeof id === 'number') detachedTabs.flushed(id, success === true);
    return null;
  });
  registerSimulatorHandlers(assertTrustedSender, requireRuntimeClient, (target, port) => {
    if (!runtimeProcess) throw new Error('The Runtime is unavailable.');
    runtimeProcess.postMessage({ type: 'simulator.connect', target }, [port]);
  });
  handleDesktopInvoke('hearth:power:get', (_event) => {
    return powerService!.getStatus();
  });
  handleDesktopInvoke('hearth:power:update', (_event, patch: unknown) => {
    return powerService!.update(PowerPreferencesPatchSchema.parse(patch));
  });
  handleDesktopInvoke('hearth:notification:dispatch', (_event, input: unknown) => {
    return notificationService.dispatch(SystemNotificationRequestSchema.parse(input));
  });
  handleDesktopInvoke('hearth:notification:get-permission-status', (_event) => {
    return notificationService.getPermissionStatus();
  });
  handleDesktopInvoke('hearth:notification:request-permission', (_event) => {
    return notificationService.requestPermission();
  });
  handleDesktopInvoke('hearth:notification:open-system-settings', (_event) => {
    return notificationService.openSystemSettings();
  });
  ipcMain.on('hearth:lifecycle:workspace-ready', (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return;
    if (workspaceRendererReady) return;
    workspaceRendererReady = true;
    traceStartupPhase('workspace.ready');
    runtimeProcess?.postMessage({ type: 'workspace.ready' });
    updateStart = setTimeout(() => appUpdates.start(), 3_000);
    updateStart.unref();
  });
  ipcMain.on('hearth:lifecycle:paint-ready', (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return;
    mcpRendererReady = true;
    runtimeProcess?.postMessage({ type: 'mcp.renderer.ready' });
  });
  ipcMain.on('hearth:lifecycle:ready', (event) => {
    if (!mainWindow || event.sender !== mainWindow.webContents) return;
    traceStartupPhase('renderer.entry-ready');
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
    if (response.proceed !== true) {
      updateQuitRequested = false;
      appUpdates.abortInstall();
      return;
    }
    rendererCloseApproved = true;
    if (isQuitting) app.quit();
    else mainWindow.close();
  });
  handleDesktopInvoke('hearth:system:font-families', (_event) => {
    return listSystemFontFamilies();
  });
  handleDesktopInvoke('hearth:system:windows-header-appearance', (_event, input: unknown) => {
    if (process.platform !== 'win32' || !isWindowsHeaderAppearance(input))
      throw new Error('Invalid Windows header appearance.');
    rememberWindowsHeaderAppearance(input);
    return null;
  });
  handleDesktopInvoke('hearth:system:windows-detached-maximized', (_event, input: unknown) =>
    detachedTabs.isMaximized(DetachedTabTargetSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:system:windows-menu-state', (event, guestId: unknown) =>
    windowsMenus.begin(event.sender, guestId),
  );
  handleDesktopInvoke(
    'hearth:system:windows-menu-command',
    (event, sessionId: unknown, command: unknown) =>
      windowsMenus.execute(event.sender, sessionId, command),
  );
  handleDesktopInvoke('hearth:system:home-directory', () => homedir());
  handleDesktopInvoke('hearth:system:preferred-languages', () => app.getPreferredSystemLanguages());
  handleDesktopInvoke('hearth:system:window-full-screen', (_event) => {
    return mainWindow?.isFullScreen() ?? false;
  });
  handleDesktopInvoke('hearth:system:set-locale', async (_event, input: unknown) => {
    desktopLocale = DesktopLocaleSchema.parse(input);
    const changingLocale = changeMainLocale(desktopLocale);
    desktopLocaleReady = changingLocale.catch(() => undefined);
    await changingLocale;
    return null;
  });
  handleDesktopInvoke('hearth:system:set-application-icon-theme', (_event, input: unknown) => {
    if (input !== 'light' && input !== 'dark')
      throw new Error('Application icon theme is invalid.');
    applyApplicationIconTheme(input);
    return null;
  });
  handleDesktopInvoke('hearth:updates:snapshot', () => appUpdates.getSnapshot());
  handleDesktopInvoke('hearth:updates:check', () => {
    void appUpdates.check();
  });
  handleDesktopInvoke('hearth:updates:download', () => {
    void appUpdates.download();
  });
  handleDesktopInvoke('hearth:updates:install', () => {
    appUpdates.install();
  });
  handleDesktopInvoke('hearth:system:app-version', () => app.getVersion());
  handleDesktopInvoke('hearth:clipboard:read-text', (_event) => {
    return createClipboardReadResult(clipboard.readText());
  });
  handleDesktopInvoke('hearth:clipboard:write-text', (_event, input: unknown) => {
    if (
      typeof input !== 'string' ||
      measureClipboardTextBytes(input, CLIPBOARD_TEXT_MAX_BYTES).exceededLimit
    ) {
      throw new Error('Clipboard text exceeds 16 MiB.');
    }
    clipboard.writeText(input);
    return null;
  });
  handleDesktopInvoke('hearth:project:pick-directory', async () => {
    const options: Electron.OpenDialogOptions = {
      properties: ['openDirectory'],
    };
    const result = mainWindow
      ? await dialog.showOpenDialog(mainWindow, options)
      : await dialog.showOpenDialog(options);
    return result.canceled ? null : (result.filePaths[0] ?? null);
  });
  handleDesktopInvoke('hearth:project:default-parent-directory', () =>
    resolveDefaultProjectParentDirectory(homedir()),
  );
  handleDesktopInvoke('hearth:project:list', async () =>
    (await requireRuntimeClient()).request('project.list', {}),
  );
  handleDesktopInvoke('hearth:project:refresh-all', async () =>
    (await requireRuntimeClient()).request('project.refreshAll', {}, 70_000),
  );
  handleDesktopInvoke('hearth:project:add', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('project.add', ProjectAddInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:project:clone', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'project.clone',
      ProjectCloneInputSchema.parse(input),
      130_000,
    ),
  );
  handleDesktopInvoke('hearth:project:create', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'project.create',
      ProjectCreateInputSchema.parse(input),
      70_000,
    ),
  );
  handleDesktopInvoke('hearth:project:sync', async (_event, projectId: string) =>
    (await requireRuntimeClient()).request('project.sync', {
      projectId: ProjectIdSchema.parse(projectId),
    }),
  );
  handleDesktopInvoke('hearth:sidebar:get', async () =>
    (await requireRuntimeClient()).request('sidebar.get', {}),
  );
  handleDesktopInvoke('hearth:sidebar:pin', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('sidebar.pin', SidebarPinInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:sidebar:move', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('sidebar.move', SidebarMoveInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:project:update', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('project.update', ProjectUpdateInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:website:title', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('website.title', WebsiteTitleInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:website:favicon', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'website.favicon',
      WebsiteFaviconInputSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:project:icon-read', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'project.icon.read',
      ProjectIconReadInputSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:project:remove-inspect', async (_event, projectId: string) =>
    (await requireRuntimeClient()).request(
      'project.remove.inspect',
      { projectId: ProjectIdSchema.parse(projectId) },
      // Remote Projects may need interactive authentication and relay setup before inspection.
      900_000,
    ),
  );
  handleDesktopInvoke('hearth:project:remove', async (_event, projectId: string) =>
    (await requireRuntimeClient()).request(
      'project.remove',
      { projectId: ProjectIdSchema.parse(projectId) },
      // Keep the outer deadline consistent with SSH host unbinding, including reconnection.
      900_000,
    ),
  );
  handleDesktopInvoke('hearth:script:list', async (_event, projectId: unknown) =>
    (await requireRuntimeClient()).request('script.list', {
      projectId: ProjectIdSchema.parse(projectId),
    }),
  );
  handleDesktopInvoke('hearth:script:discover', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'script.discover',
      ScriptDiscoverInputSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:script:create-many', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'script.createMany',
      ScriptCreateManyInputSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:script:create', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('script.create', ScriptCreateInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:script:update', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('script.update', ScriptUpdateInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:script:delete', async (_event, scriptId: unknown) =>
    (await requireRuntimeClient()).request('script.delete', {
      scriptId: ScriptIdSchema.parse(scriptId),
    }),
  );
  handleDesktopInvoke('hearth:script:run', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('script.run', ScriptRunInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:script:runs-list', async (_event, workspaceId?: unknown) =>
    (await requireRuntimeClient()).request('script.runs.list', {
      ...(workspaceId === undefined ? {} : { workspaceId: WorkspaceIdSchema.parse(workspaceId) }),
    }),
  );
  handleDesktopInvoke('hearth:script:stop', async (_event, input: unknown) => {
    const value = input as { scriptId?: unknown; workspaceId?: unknown };
    return (await requireRuntimeClient()).request('script.stop', {
      scriptId: ScriptIdSchema.parse(value.scriptId),
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
    });
  });
  handleDesktopInvoke('hearth:project:host-add', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'project.host.add',
      RemoteProjectAddInputSchema.parse(input),
      900_000,
    );
  });
  handleDesktopInvoke('hearth:project:host-browse', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'project.host.browse',
      RemoteProjectDirectoryInputSchema.parse(input),
      900_000,
    );
  });
  handleDesktopInvoke('hearth:project:host-bind', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'project.host.bind',
      ProjectHostBindInputSchema.parse(input),
      900_000,
    );
  });
  handleDesktopInvoke('hearth:project:host-sync', async (_event, bindingId: unknown) => {
    return (await requireRuntimeClient()).request(
      'project.host.sync',
      { bindingId: ProjectHostBindingIdSchema.parse(bindingId) },
      900_000,
    );
  });
  handleDesktopInvoke('hearth:project:host-unbind', async (_event, bindingId: unknown) => {
    return (await requireRuntimeClient()).request(
      'project.host.unbind',
      { bindingId: ProjectHostBindingIdSchema.parse(bindingId) },
      900_000,
    );
  });
  handleDesktopInvoke(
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
  handleDesktopInvoke('hearth:workspace:references-search', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'workspace.references.search',
      WorkspaceReferenceSearchInputSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:workspace:create', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'workspace.create',
      WorkspaceCreateInputSchema.parse(input),
      900_000,
    ),
  );
  handleDesktopInvoke('hearth:workspace:update', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'workspace.update',
      WorkspaceUpdateInputSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:workspace:detach-inspect', async (_event, workspaceId: string) => {
    return (await requireRuntimeClient()).request(
      'workspace.detach.inspect',
      { workspaceId: WorkspaceIdSchema.parse(workspaceId) },
      // Inspection shares the host mutation queue and may wait for SSH authentication.
      900_000,
    );
  });
  handleDesktopInvoke('hearth:workspace:detach', async (_event, workspaceId: string) => {
    return (await requireRuntimeClient()).request(
      'workspace.detach',
      { workspaceId: WorkspaceIdSchema.parse(workspaceId) },
      // Allow queued host operations and interactive authentication to settle before detaching.
      900_000,
    );
  });
  handleDesktopInvoke('hearth:workspace:remove-inspect', async (_event, workspaceId: string) =>
    (await requireRuntimeClient()).request('workspace.remove.inspect', {
      workspaceId: WorkspaceIdSchema.parse(workspaceId),
    }),
  );
  handleDesktopInvoke('hearth:workspace:remove', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'workspace.remove',
      WorkspaceRemoveInputSchema.parse(input),
      70_000,
    ),
  );
  handleDesktopInvoke('hearth:workspace-session:get', async (_event, workspaceId: string) =>
    (await requireRuntimeClient()).request('workspaceSession.get', {
      workspaceId: WorkspaceIdSchema.parse(workspaceId),
    }),
  );
  handleDesktopInvoke('hearth:workspace-session:list-agent-summaries', async () =>
    (await requireRuntimeClient()).request('workspaceSession.listAgentSummaries', {}),
  );
  handleDesktopInvoke('hearth:workspace-session:list-dirty-drafts', async () =>
    (await requireRuntimeClient()).request('workspaceSession.listDirtyDrafts', {}),
  );
  handleDesktopInvoke('hearth:agent-navigation:snapshot', async () =>
    (await requireRuntimeClient()).request('workspaceSession.agentSnapshot', {}),
  );
  handleDesktopInvoke('hearth:agent-navigation:history', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'workspaceSession.agentHistory',
      AgentHistoryReadSchema.parse(input),
      900_000,
    ),
  );
  handleDesktopInvoke('hearth:workspace-session:update', async (_event, session: unknown) =>
    (await requireRuntimeClient()).request('workspaceSession.update', {
      session: WorkspaceSessionSchema.parse(session),
    }),
  );
  handleDesktopInvoke('hearth:application-session:get', async () =>
    (await requireRuntimeClient()).request('applicationSession.get', {}),
  );
  handleDesktopInvoke('hearth:application-session:update', async (_event, session: unknown) =>
    (await requireRuntimeClient()).request('applicationSession.update', {
      session: ApplicationSessionSchema.parse(session),
    }),
  );
  handleDesktopInvoke('hearth:browser:shortcut-policy', (event, value: unknown) => {
    browserGuests.setShortcutPolicy(event.sender, BrowserShortcutPolicySchema.parse(value));
    return null;
  });
  const browserNetworkRules = new Map<string, string>();
  handleDesktopInvoke('hearth:browser:prepare-network', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:browser:register', async (event, input: unknown) => {
    await browserGuests.register(event.sender, BrowserGuestRegistrationSchema.parse(input));
    return null;
  });
  handleDesktopInvoke('hearth:browser:close-tab', async (event, tabId: unknown) => {
    await browserGuests.closeTab(event.sender, BrowserTabIdSchema.parse(tabId));
    return null;
  });
  handleDesktopInvoke('hearth:browser:command', async (event, input: unknown) => {
    await browserGuests.command(event.sender, BrowserGuestCommandSchema.parse(input));
    return null;
  });
  handleDesktopInvoke('hearth:browser:capture', async (event, input: unknown) => {
    const value = input as { tabId?: unknown; options?: unknown };
    return browserGuests.capture(
      event.sender,
      BrowserTabIdSchema.parse(value.tabId),
      BrowserCaptureOptionsSchema.parse(value.options),
    );
  });
  handleDesktopInvoke('hearth:browser:capture-frame', async (event, tabId: unknown) => {
    return browserGuests.captureFrame(event.sender, BrowserTabIdSchema.parse(tabId));
  });
  handleDesktopInvoke('hearth:browser:wait-for-frame', async (event, input: unknown) => {
    return browserGuests.waitForFrame(event.sender, BrowserFrameReadyInputSchema.parse(input));
  });
  handleDesktopInvoke('hearth:browser:pick-element', async (event, input: unknown) => {
    return browserGuests.pickElement(event.sender, BrowserPickInputSchema.parse(input));
  });
  handleDesktopInvoke('hearth:browser:set-annotation-theme', (event, input: unknown) => {
    const value = input as { tabId?: unknown; theme?: unknown };
    browserGuests.setAnnotationTheme(
      event.sender,
      BrowserTabIdSchema.parse(value.tabId),
      BrowserAnnotationThemeSchema.parse(value.theme),
    );
    return null;
  });
  handleDesktopInvoke('hearth:browser:cancel-pick-element', async (event, tabId: unknown) => {
    await browserGuests.cancelPick(event.sender, BrowserTabIdSchema.parse(tabId));
    return null;
  });
  handleDesktopInvoke('hearth:browser:remove-annotation-marker', (event, input: unknown) => {
    const value = input as { tabId?: unknown; annotationId?: unknown };
    const tabId = BrowserTabIdSchema.parse(value.tabId);
    if (typeof value.annotationId !== 'string') throw new Error('Annotation id is invalid.');
    browserGuests.removeAnnotationMarker(event.sender, tabId, value.annotationId);
    return null;
  });
  handleDesktopInvoke('hearth:browser:toggle-preview', async (event, tabId: unknown) => {
    if (typeof tabId !== 'string' || !tabId) throw new Error('Browser tab id is invalid.');
    return browserGuests.togglePreview(event.sender, tabId);
  });
  handleDesktopInvoke('hearth:browser:local-servers', async (_event, workspaceId: unknown) => {
    return (await requireRuntimeClient()).request('browser.localServers.list', {
      workspaceId: WorkspaceIdSchema.parse(workspaceId),
    });
  });
  const sampleApplicationResources = createApplicationResourceSampler(() => app.getAppMetrics());
  handleDesktopInvoke('hearth:resources:restart', async (_event) => {
    if (quitting) throw new Error('Application is shutting down.');
    return resourceManagement.run('restart', restartApplicationRuntime);
  });
  handleDesktopInvoke('hearth:resources:terminate-all', async (_event) => {
    if (quitting) throw new Error('Application is shutting down.');
    return resourceManagement.run('terminate', async () =>
      (await requireRuntimeClient()).request('terminal.terminateAll', {}),
    );
  });
  handleDesktopInvoke('hearth:resources:snapshot', async (_event) => {
    const client = await requireRuntimeClient();
    return client.request('resources.getSnapshot', {
      applicationProcesses: sampleApplicationResources(),
    });
  });
  handleDesktopInvoke('hearth:provider:host-request', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:provider:list', async () =>
    (await requireRuntimeClient()).request('provider.list', {}),
  );
  handleDesktopInvoke('hearth:provider:mcp:authorize', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.mcp.authorize',
      McpAuthorizeInputSchema.parse(input),
      30_000,
    );
  });
  handleDesktopInvoke('hearth:provider:mcp:adopt', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.mcp.adopt',
      McpEditReadInputSchema.parse(input),
      120_000,
    );
  });
  handleDesktopInvoke('hearth:provider:mcp:list', async (_event, providerInstanceId: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.mcp.list',
      McpListInputSchema.parse({ providerInstanceId }),
      90_000,
    );
  });
  handleDesktopInvoke('hearth:provider:mcp:edit-read', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.mcp.editRead',
      McpEditReadInputSchema.parse(input),
      120_000,
    );
  });
  handleDesktopInvoke('hearth:provider:mcp:edit-release', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.mcp.editRelease',
      McpEditReleaseInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:provider:mcp:edit-update', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.mcp.editUpdate',
      McpEditUpdateInputSchema.parse(input),
      300_000,
    );
  });
  handleDesktopInvoke('hearth:provider:mcp:edit-retry', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.mcp.editRetry',
      McpEditRetryInputSchema.parse(input),
      300_000,
    );
  });
  handleDesktopInvoke('hearth:provider:mcp:remove', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.mcp.remove',
      McpRemoveInputSchema.parse(input),
      300_000,
    );
  });
  handleDesktopInvoke('hearth:provider:mcp:add', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.mcp.add',
      McpAddInputSchema.parse(input),
      120_000,
    );
  });
  handleDesktopInvoke('hearth:provider:mcp:set-enabled', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.mcp.setEnabled',
      McpSetEnabledInputSchema.parse(input),
      90_000,
    );
  });
  handleDesktopInvoke('hearth:github:execute', async (_event, input: unknown) => {
    const { GitHubCommandSchema } = await import('@hearth/contracts');
    return (await requireRuntimeClient()).request(
      'github.execute',
      GitHubCommandSchema.parse(input),
      // Runtime bounds individual network and Git operations in this multi-step workflow.
      null,
    );
  });
  handleDesktopInvoke('hearth:plugins:list', async (_event) => {
    return (await requireRuntimeClient()).request('plugins.list', {});
  });
  handleDesktopInvoke('hearth:plugins:read', async (_event, pluginId: unknown) => {
    if (typeof pluginId !== 'string' || !pluginId) throw new Error('Invalid plugin id.');
    return (await requireRuntimeClient()).request('plugins.read', { pluginId });
  });
  handleDesktopInvoke('hearth:plugins:set-enabled', async (_event, input: unknown) => {
    const { PluginSetEnabledSchema } = await import('@hearth/contracts');
    return (await requireRuntimeClient()).request(
      'plugins.setEnabled',
      PluginSetEnabledSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:provider:skills:list', async (_event, forceReload: unknown) => {
    if (forceReload !== undefined && typeof forceReload !== 'boolean')
      throw new Error('Skill refresh flag is invalid.');
    return (await requireRuntimeClient()).request('provider.skills.list', {
      ...(forceReload === undefined ? {} : { forceReload }),
    });
  });
  handleDesktopInvoke('hearth:provider:skills:reveal', async (_event, skillId: unknown) => {
    if (typeof skillId !== 'string' || !skillId) throw new Error('Skill id is invalid.');
    const target = await (
      await requireRuntimeClient()
    ).request('provider.skills.resolveNativeTarget', { skillId });
    shell.showItemInFolder(target.absolutePath);
  });
  handleDesktopInvoke('hearth:provider:skills:check-updates', async (_event, force: unknown) => {
    if (force !== undefined && typeof force !== 'boolean')
      throw new Error('Skill check flag is invalid.');
    return (await requireRuntimeClient()).request(
      'provider.skills.checkUpdates',
      { force: force === true },
      10 * 60_000,
    );
  });
  handleDesktopInvoke('hearth:provider:skills:update', async (_event, skillId: unknown) => {
    if (typeof skillId !== 'string' || !skillId) throw new Error('Skill id is invalid.');
    return (await requireRuntimeClient()).request(
      'provider.skills.update',
      { skillId },
      12 * 60_000,
    );
  });
  handleDesktopInvoke('hearth:provider:skills:read', async (_event, skillId: unknown) => {
    if (typeof skillId !== 'string' || !skillId) throw new Error('Skill id is invalid.');
    return (await requireRuntimeClient()).request('provider.skills.read', { skillId });
  });
  handleDesktopInvoke('hearth:provider:skills:open', async (_event, skillId: unknown) => {
    if (typeof skillId !== 'string' || !skillId) throw new Error('Skill id is invalid.');
    const target = await (
      await requireRuntimeClient()
    ).request('provider.skills.resolveNativeTarget', { skillId });
    const error = await shell.openPath(target.absolutePath);
    if (error) throw new Error(error);
  });
  handleDesktopInvoke('hearth:provider:skills:set-enabled', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.skills.setEnabled',
      ProviderSkillSetEnabledInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:provider:skills:create-personal', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.skills.createPersonal',
      ProviderSkillCreatePersonalInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:provider:update', async (_event, patch: unknown) =>
    (await requireRuntimeClient()).request('provider.update', {
      patch: ProviderSettingsPatchSchema.parse(patch),
    }),
  );
  handleDesktopInvoke('hearth:provider:delete', async (_event, instanceId: unknown) =>
    (await requireRuntimeClient()).request('provider.delete', {
      instanceId: ProviderInstanceIdSchema.parse(instanceId),
    }),
  );
  handleDesktopInvoke('hearth:provider:refresh', async (_event, instanceId?: unknown) =>
    (await requireRuntimeClient()).request('provider.refresh', {
      ...(instanceId === undefined
        ? {}
        : { instanceId: ProviderInstanceIdSchema.parse(instanceId) }),
    }),
  );
  handleDesktopInvoke('hearth:provider:background-activity', async (_event, activity: unknown) => {
    return (await requireRuntimeClient()).request('provider.backgroundActivity.report', {
      ...ProviderBackgroundActivitySchema.parse(activity),
      ...detachedTabs.activitySnapshot(),
    });
  });
  handleDesktopInvoke('hearth:provider:application-settings:get', async () =>
    (await requireRuntimeClient()).request('provider.applicationSettings.get', {}),
  );
  handleDesktopInvoke(
    'hearth:provider:application-settings:update',
    async (_event, patch: unknown) =>
      (await requireRuntimeClient()).request('provider.applicationSettings.update', {
        patch: ProviderApplicationSettingsPatchSchema.parse(patch),
      }),
  );
  handleDesktopInvoke('hearth:provider:accounts:list', async (_event) => {
    return (await requireRuntimeClient()).request('provider.accounts.list', {});
  });
  handleDesktopInvoke('hearth:provider:accounts:add', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.accounts.add',
      ProviderAccountMutationInputSchema.parse(input),
      620_000,
    );
  });
  handleDesktopInvoke('hearth:provider:accounts:cancel-add', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.accounts.cancelAdd',
      ProviderAccountMutationInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:provider:accounts:reauthenticate', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.accounts.reauthenticate',
      ProviderAccountTargetInputSchema.parse(input),
      620_000,
    );
  });
  handleDesktopInvoke('hearth:provider:accounts:select', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.accounts.select',
      ProviderAccountSelectionInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:provider:accounts:remove', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.accounts.remove',
      ProviderAccountTargetInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:provider:accounts:usage:list', async (_event) => {
    return (await requireRuntimeClient()).request('provider.accounts.usage.list', {});
  });
  handleDesktopInvoke('hearth:provider:accounts:usage:refresh', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'provider.accounts.usage.refresh',
      ProviderAccountUsageRefreshInputSchema.parse(input),
      70_000,
    );
  });
  handleDesktopInvoke(
    'hearth:provider:accounts:usage:consume-codex-reset',
    async (_event, input: unknown) => {
      return (await requireRuntimeClient()).request(
        'provider.accounts.usage.consumeCodexReset',
        CodexResetCreditConsumeInputSchema.parse(input),
        70_000,
      );
    },
  );
  handleDesktopInvoke('hearth:provider:maintain', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:provider:generate-commit-message', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'provider.generateCommitMessage',
      GenerateCommitMessageInputSchema.parse(input),
      70_000,
    ),
  );
  handleDesktopInvoke(
    'hearth:provider:cancel-commit-message-generation',
    async (_event, workspaceId: unknown) =>
      (await requireRuntimeClient()).request('provider.cancelCommitMessageGeneration', {
        workspaceId: WorkspaceIdSchema.parse(workspaceId),
      }),
  );
  handleDesktopInvoke('hearth:terminal:agent-manage', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'terminal.agent.manage',
      TerminalAgentManageInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:manage', async (_event, input: unknown) => {
    const parsed = ChatManageInputSchema.parse(input);
    return (await requireRuntimeClient()).request(
      'chat.manage',
      parsed,
      parsed.action === 'restore' ? 900_000 : undefined,
    );
  });
  handleDesktopInvoke('hearth:chat:agents-action', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.agents.action',
      ChatAgentActionInputSchema.parse(input),
    );
  });
  for (const action of ['watch', 'unwatch'] as const) {
    handleDesktopInvoke(`hearth:chat:agents-${action}`, async (_event, input: unknown) => {
      return (await requireRuntimeClient()).request(
        `chat.agents.${action}`,
        ChatAgentWatchInputSchema.parse(input),
      );
    });
  }
  handleDesktopInvoke('hearth:chat:agents-read', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.agents.read',
      ChatAgentDetailInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:archived-list', async (_event) => {
    return (await requireRuntimeClient()).request('chat.archived.list', {}, 900_000);
  });
  handleDesktopInvoke('hearth:chat:archived-delete', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.archived.delete',
      ArchivedChatDeleteInputSchema.parse(input),
      900_000,
    );
  });
  handleDesktopInvoke('hearth:chat:tab-open', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.tab.open',
      ChatTabOpenInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:branch', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.branch.create',
      ChatBranchInputSchema.parse(input),
      120_000,
    );
  });
  handleDesktopInvoke('hearth:chat:version-select', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.version.select',
      ChatVersionSelectInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:edit-draft', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.editDraft.update',
      ChatEditDraftInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:tab-create', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.tab.create',
      ChatTabCreateInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:tab-move-empty', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.tab.moveEmpty',
      ChatEmptyTabMoveInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:provider-history-list', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.providerHistory.list',
      ProviderHistoryListInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:provider-history-preview', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.providerHistory.preview',
      ProviderHistoryPreviewInputSchema.parse(input),
      70_000,
    );
  });
  handleDesktopInvoke('hearth:chat:provider-history-import', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.providerHistory.import',
      ProviderHistoryImportInputSchema.parse(input),
      70_000,
    );
  });
  handleDesktopInvoke('hearth:chat:session-access-inspect', async (_event, threadId: unknown) => {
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
  handleDesktopInvoke(
    'hearth:chat:attachments-import',
    async (_event, threadId: unknown, paths: unknown, imageCapacity: unknown) => {
      return importChatAttachments(threadId, paths, imageCapacity);
    },
  );
  handleDesktopInvoke(
    'hearth:chat:attachments-pick',
    async (_event, threadId: unknown, imageCapacity: unknown) => {
      const options: Electron.OpenDialogOptions = {
        properties: ['openFile', 'multiSelections'],
      };
      const parent = detachedTabs.windowForThread(ThreadIdSchema.parse(threadId)) ?? mainWindow;
      const result = parent
        ? await dialog.showOpenDialog(parent, options)
        : await dialog.showOpenDialog(options);
      if (result.canceled || result.filePaths.length === 0) return { images: [], files: [] };
      return importChatAttachments(threadId, result.filePaths, imageCapacity);
    },
  );
  handleDesktopInvoke('hearth:chat:thread-states', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.thread.states',
      ChatThreadStatesInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:thread-get', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.thread.get',
      ChatThreadReadInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:thread-update-configuration', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.thread.updateConfiguration',
      ChatThreadConfigurationInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:draft-update', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.draft.update',
      ChatDraftUpdateInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:queue-action', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.queue.action',
      ChatQueueActionInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:submission-get', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.submission.get',
      ChatSubmissionKeySchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:submission-cancel', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.submission.cancel',
      ChatSendInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:submission-restore', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.submission.restore',
      ChatSubmissionRestoreInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:turn-start', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.turn.start',
      ChatSendInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:action', async (_event, threadId: unknown, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.action',
      { threadId: ThreadIdSchema.parse(threadId), input: ChatActionSchema.parse(input) },
      70_000,
    );
  });
  handleDesktopInvoke('hearth:chat:turn-interrupt', async (_event, threadId: unknown) => {
    return (await requireRuntimeClient()).request('chat.turn.interrupt', {
      threadId: ThreadIdSchema.parse(threadId),
    });
  });
  handleDesktopInvoke('hearth:chat:approval-respond', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.approval.respond',
      ApprovalResponseInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:chat:user-input-respond', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'chat.userInput.respond',
      UserInputResponseSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:git:status', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown };
    return (await requireRuntimeClient()).request('git.status', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
    });
  });
  handleDesktopInvoke('hearth:git:decorations', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown };
    return (await requireRuntimeClient()).request('git.decorations', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
    });
  });
  handleDesktopInvoke('hearth:git:compare', async (_event, input: unknown) => {
    const value = GitCompareInputSchema.parse(input);
    return (await requireRuntimeClient()).request('git.compare', value);
  });
  handleDesktopInvoke('hearth:git:history-context', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'git.historyContext',
      GitHistoryContextInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:git:history-count', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; scope?: unknown };
    return (await requireRuntimeClient()).request('git.historyCount', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      scope: GitHistoryScopeSchema.parse(value.scope),
    });
  });
  handleDesktopInvoke('hearth:git:history', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'git.history',
      GitHistoryInputSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:git:history-authors', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; scope?: unknown };
    return (await requireRuntimeClient()).request('git.historyAuthors', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      scope: GitHistoryScopeSchema.parse(value.scope),
    });
  });
  handleDesktopInvoke('hearth:git:commit-files', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; commit?: unknown };
    return (await requireRuntimeClient()).request('git.commitFiles', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      commit: GitRefSchema.parse(value.commit),
    });
  });
  handleDesktopInvoke('hearth:git:branches', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.branches', GitBranchesInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:git:branch-divergence', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'git.branchDivergence',
      GitBranchDivergenceInputSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:git:remotes', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown };
    return (await requireRuntimeClient()).request('git.remotes', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
    });
  });
  handleDesktopInvoke('hearth:git:export-patch', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'git.exportPatch',
      GitExportPatchInputSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:git:turn-changes', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.turnChanges', TurnChangesInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:git:diff', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; source?: unknown };
    return (await requireRuntimeClient()).request('git.diff', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      source: GitDiffSourceSchema.parse(value.source),
    });
  });
  handleDesktopInvoke('hearth:git:change', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.change', GitChangeInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:git:commit', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.commit', GitCommitInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:git:create-tag', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.createTag', GitTagCreateInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:git:branch', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.branch', GitBranchActionInputSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:git:recover', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('git.recover', GitRecoveryInputSchema.parse(input)),
  );
  handleDesktopInvoke(
    'hearth:git:remote-notification',
    async (
      _event,
      input: unknown,
    ): Promise<import('@hearth/contracts').GitRemoteNotificationResult> => {
      const parsed = GitRemoteActionInputSchema.parse(input);
      if (!['fetch', 'fetch-all', 'pull', 'fast-forward', 'sync'].includes(parsed.action))
        throw new Error('Unsupported notification operation.');
      try {
        return {
          ok: true,
          result: await (await requireRuntimeClient()).request('git.remote', parsed, null),
        };
      } catch (error) {
        const { GitRemoteSummarySchema } = await import('@hearth/contracts');
        const summary = GitRemoteSummarySchema.safeParse(
          error instanceof RuntimeRequestError
            ? error.runtimeError.details?.remoteSummary
            : undefined,
        );
        return {
          ok: false,
          message: error instanceof Error ? error.message : String(error),
          ...(summary.success ? { summary: summary.data } : {}),
        };
      }
    },
  );
  handleDesktopInvoke('hearth:git:remote', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'git.remote',
      GitRemoteActionInputSchema.parse(input),
      // Each remote command is bounded in Runtime; a batch can exceed a single-command deadline.
      null,
    ),
  );
  handleDesktopInvoke('hearth:files:list-directory', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; relativePath?: unknown };
    return (await requireRuntimeClient()).request('files.listDirectory', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePath: FileRelativePathSchema.parse(value.relativePath),
    });
  });
  handleDesktopInvoke('hearth:files:search', async (_event, input: unknown) =>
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
  handleDesktopInvoke('hearth:files:external:inspect', async (_event, input: unknown) => {
    const value = ExternalPathInspectInputSchema.parse(input);
    await (
      await requireRuntimeClient()
    ).request('workspaceSession.get', { workspaceId: value.workspaceId });
    return (await requireRuntimeClient()).request('files.external.inspect', value);
  });
  handleDesktopInvoke('hearth:files:external:open', async (event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:external:preview', async (event, input: unknown) => {
    return (await requireRuntimeClient()).request('files.external.preview', {
      ...ExternalFileAccessInputSchema.parse(input),
      ownerId: String(event.sender.id),
    });
  });
  handleDesktopInvoke('hearth:files:external:close', async (event, input: unknown) => {
    await (
      await requireRuntimeClient()
    ).request('files.external.close', {
      ...ExternalFileAccessInputSchema.parse(input),
      ownerId: String(event.sender.id),
    });
    return null;
  });
  handleDesktopInvoke('hearth:files:external:open-with', async (event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:preview:open', async (event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:preview:read', async (event, input: unknown) => {
    return (await requireRuntimeClient()).request('files.preview.read', {
      ...FilePreviewReadInputSchema.parse(input),
      ownerId: String(event.sender.id),
    });
  });
  handleDesktopInvoke('hearth:files:preview:close', async (event, input: unknown) => {
    return (await requireRuntimeClient()).request('files.preview.close', {
      ...FilePreviewCloseInputSchema.parse(input),
      ownerId: String(event.sender.id),
    });
  });
  handleDesktopInvoke('hearth:files:read', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; relativePath?: unknown };
    return (await requireRuntimeClient()).request('files.read', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePath: FileRelativePathSchema.parse(value.relativePath),
    });
  });
  handleDesktopInvoke('hearth:files:resolve-references', async (_event, input: unknown) => {
    const value = input as { workspaceId?: unknown; relativePaths?: unknown };
    return (await requireRuntimeClient()).request('files.resolveReferences', {
      workspaceId: WorkspaceIdSchema.parse(value.workspaceId),
      relativePaths: FileRelativePathSchema.array().max(100).parse(value.relativePaths),
    });
  });
  handleDesktopInvoke('hearth:files:write-text', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:write-text-conditional', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:create-entry', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:rename-entry', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:copy-entry', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:copy-native-entry', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:copy-text', (_event, input: unknown) => {
    if (typeof input !== 'string' || input.length > 32_768)
      throw new Error('Clipboard text is invalid.');
    clipboard.writeText(input);
    return null;
  });
  handleDesktopInvoke('hearth:files:download', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:reveal-entry', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:external-application:list', async (_event) => {
    return externalApplications.listAvailable();
  });
  handleDesktopInvoke('hearth:files:open-with', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:trash-entry', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:files:watch', async (event, workspaceId: unknown) => {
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
  handleDesktopInvoke('hearth:files:unwatch', async (event, workspaceId: unknown) => {
    const parsedWorkspaceId = WorkspaceIdSchema.parse(workspaceId);
    if (fileWatchRegistry.release(event.sender.id, parsedWorkspaceId)) {
      await stopRuntimeFileWatch(parsedWorkspaceId);
    }
    return null;
  });
  handleDesktopInvoke('hearth:git:watch', async (event, workspaceId: unknown) => {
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
  handleDesktopInvoke('hearth:git:unwatch', async (event, workspaceId: unknown) => {
    const parsedWorkspaceId = WorkspaceIdSchema.parse(workspaceId);
    if (gitWatchRegistry.release(event.sender.id, parsedWorkspaceId)) {
      await stopRuntimeGitWatch(parsedWorkspaceId);
    }
    return null;
  });
  handleDesktopInvoke('hearth:notebook:run-python-cell', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:ssh-target:list', async () =>
    (await requireRuntimeClient()).request('sshTarget.list', {}),
  );
  handleDesktopInvoke('hearth:ssh-forward:list', async (_event) => {
    return (await requireRuntimeClient()).request('sshForward.list', {});
  });
  handleDesktopInvoke('hearth:ssh-forward:create', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:ssh-forward:remove', async (_event, id: unknown) => {
    return (await requireRuntimeClient()).request('sshForward.remove', {
      id: SshPortForwardSchema.shape.id.parse(id),
    });
  });
  handleDesktopInvoke('hearth:ssh-connection:list', async (_event) => {
    return (await requireRuntimeClient()).request('sshConnection.list', {});
  });
  handleDesktopInvoke('hearth:ssh-connection:prompts', async (_event) => {
    const prompts = await (await requireRuntimeClient()).request('sshConnection.prompts', {});
    return prompts;
  });
  handleDesktopInvoke('hearth:ssh-connection:connect', async (_event, id: unknown) => {
    return (await requireRuntimeClient()).request(
      'sshConnection.connect',
      { id: SshConnectionProfileIdSchema.parse(id) },
      900_000,
    );
  });
  handleDesktopInvoke('hearth:ssh-connection:disconnect', async (_event, id: unknown) => {
    return (await requireRuntimeClient()).request('sshConnection.disconnect', {
      id: SshConnectionProfileIdSchema.parse(id),
    });
  });
  handleDesktopInvoke('hearth:ssh-connection:answer', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'sshConnection.answer',
      SshPromptAnswerSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:ssh-passwordless:list', async (_event) => {
    return (await requireRuntimeClient()).request('sshPasswordless.list', {});
  });
  handleDesktopInvoke('hearth:ssh-passwordless:start', async (_event, input: unknown) => {
    return (await requireRuntimeClient()).request(
      'sshPasswordless.start',
      SshPasswordlessStartSchema.parse(input),
    );
  });
  handleDesktopInvoke('hearth:ssh-passwordless:cancel', async (_event, operationId: unknown) => {
    return (await requireRuntimeClient()).request('sshPasswordless.cancel', {
      operationId: SshPasswordlessOperationSchema.parse({ operationId }).operationId,
    });
  });
  handleDesktopInvoke('hearth:ssh-passwordless:disable', async (_event, id: unknown) => {
    return (await requireRuntimeClient()).request('sshPasswordless.disable', {
      id: SshConnectionProfileIdSchema.parse(id),
    });
  });
  handleDesktopInvoke('hearth:ssh-target:add', async (_event, target: unknown) =>
    (await requireRuntimeClient()).request('sshTarget.add', {
      target: SshTargetCreateSchema.parse(target),
    }),
  );
  handleDesktopInvoke('hearth:ssh-target:update', async (_event, input: unknown) => {
    const value = input as { id?: unknown; patch?: unknown };
    return (await requireRuntimeClient()).request('sshTarget.update', {
      id: SshConnectionProfileIdSchema.parse(value.id),
      patch: SshTargetUpdateSchema.parse(value.patch),
    });
  });
  handleDesktopInvoke('hearth:ssh-target:remove', async (_event, id: unknown) =>
    (await requireRuntimeClient()).request('sshTarget.remove', {
      id: SshConnectionProfileIdSchema.parse(id),
    }),
  );
  handleDesktopInvoke('hearth:ssh-target:list-config-hosts', async (_event, query?: unknown) =>
    (await requireRuntimeClient()).request('sshTarget.listConfigHosts', {
      ...(query === undefined ? {} : { query: String(query) }),
    }),
  );
  handleDesktopInvoke('hearth:ssh-target:import-config', async (_event, aliases?: unknown) =>
    (await requireRuntimeClient()).request('sshTarget.importConfig', {
      ...(aliases === undefined ? {} : { aliases: zodStringArray(aliases) }),
    }),
  );
  handleDesktopInvoke('hearth:ssh-target:resolve', async (_event, id: unknown) =>
    (await requireRuntimeClient()).request('sshTarget.resolve', {
      id: SshConnectionProfileIdSchema.parse(id),
    }),
  );

  handleDesktopInvoke('hearth:terminal:create', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.create',
      TerminalCreateParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:create-provider-tab', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.providerTab.create',
      TerminalProviderTabCreateInputSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:write', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.write',
      TerminalWriteParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:annotation-draft', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.annotationDraft.stage',
      TerminalAnnotationDraftParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:clipboard-image', async (_event, input: unknown) => {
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
  handleDesktopInvoke('hearth:terminal:resize', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.resize',
      TerminalResizeParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:signal', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.signal',
      TerminalSignalParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:inspect-close', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.inspectClose',
      TerminalCloseGuardParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:close', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.close',
      TerminalCloseParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:close-tab', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.closeTab',
      TerminalCloseTabParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:list', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request('terminal.list', TerminalListParamsSchema.parse(input)),
  );
  handleDesktopInvoke('hearth:terminal:get-snapshot', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.getSnapshot',
      TerminalGetSnapshotParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:ack-data', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.ackData',
      TerminalAckDataParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:ready', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.ready',
      TerminalReadyParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:set-visibility', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.setVisibility',
      TerminalSetVisibilityParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:clear', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.clear',
      TerminalClearParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:resolve-link-target', async (_event, input: unknown) =>
    (await requireRuntimeClient()).request(
      'terminal.classifyLinkTarget',
      TerminalClassifyLinkTargetParamsSchema.parse(input),
    ),
  );
  handleDesktopInvoke('hearth:terminal:open-link-target', async (_event, input: unknown) => {
    const params = TerminalResolveLinkTargetParamsSchema.parse(input);
    await terminalLinkAccess.open(params);
    return null;
  });
  handleDesktopInvoke('hearth:external:open', async (_event, input: unknown) => {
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
  workspaceRendererReady = false;
  clearTimeout(updateStart);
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
    // Until the parser reports the cached startup palette, blend with the splash.
    ...windowsChromeOptions(process.platform, true),
    ...(process.platform === 'darwin'
      ? {
          titleBarStyle: 'hiddenInset' as const,
          trafficLightPosition: { x: 16, y: 19 },
        }
      : { icon: resolveApplicationIconPath() }),
    webPreferences: {
      preload: path.join(__dirname, 'preload.js'),
      contextIsolation: true,
      devTools: !app.isPackaged,
      nodeIntegration: false,
      sandbox: true,
      webviewTag: true,
      backgroundThrottling: false,
    },
  });
  mainWindow = window;
  installWindowsChrome(window, true);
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
  showMainWindowWhenReady(window, initialState.maximized);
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

  window.webContents.setWindowOpenHandler((details) => detachedTabs.windowOpen(details));
  window.webContents.on('did-create-window', (child, details) =>
    detachedTabs.created(child, details.frameName),
  );
  window.webContents.on('render-process-gone', () => {
    if (detachedTabs.size) window.show();
    detachedTabs.shutdown();
  });
  window.webContents.on('did-start-navigation', (event) => {
    if (event.isMainFrame && !event.isSameDocument) {
      if (detachedTabs.size) window.show();
      detachedTabs.shutdown();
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
    if (detachedTabs.size && !quitting && !rendererCloseApproved) {
      event.preventDefault();
      window.hide();
      return;
    }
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
  if (process.platform === 'win32') {
    const identity = windowsAppIdentity(app.isPackaged);
    app.setAppUserModelId(identity.appId);
    await prepareWindowsAppIdentity(
      {
        packaged: app.isPackaged,
        executable: process.execPath,
        appPath: app.getAppPath(),
        appData: app.getPath('appData'),
        icon: resolveApplicationIconPath(),
      },
      shell,
    ).catch((error) => console.warn('[windows] Application identity setup failed:', error));
    if (!app.isPackaged) {
      try {
        const stopWatching = watchDevelopmentShortcuts(
          path.join(app.getPath('appData'), 'Microsoft', 'Windows', 'Start Menu', 'Programs'),
          process.execPath,
          app.getAppPath(),
          shell,
        );
        app.once('will-quit', stopWatching);
      } catch (error) {
        console.warn('[windows] Could not watch development shortcuts:', error);
      }
    }
    app.on('browser-window-created', (_event, window) => {
      window.setAppDetails({
        appId: identity.appId,
        appIconPath: resolveApplicationIconPath(),
        ...(app.isPackaged
          ? {
              relaunchDisplayName: identity.name,
              relaunchCommand: `"${process.execPath}"`,
            }
          : {}),
      });
    });
  }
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
  mainWindow?.once('ready-to-show', () => traceStartupPhase('window.first-frame'));
  void notificationService.requestInitialPermission().finally(() => {
    if (process.platform === 'win32' && !app.isPackaged) {
      removeDevelopmentShortcuts(
        path.join(app.getPath('appData'), 'Microsoft', 'Windows', 'Start Menu', 'Programs'),
        process.execPath,
        app.getAppPath(),
        shell,
      );
    }
  });
  hostThermalState = powerMonitor.getCurrentThermalState();
  powerMonitor.on('suspend', () => {
    hostSuspended = true;
    updateProviderHostPower();
  });
  powerMonitor.on('resume', () => {
    appUpdates.wake();
    powerAgents.refresh();
    powerService?.reconcile();
    hostSuspended = false;
    updateProviderHostPower();
    sendRuntimeEvent('hearth:system:resume');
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

app.on('will-quit', () => {
  clearTimeout(updateStart);
  appUpdates.dispose();
});

app.on('activate', () => {
  if (quitting || quitCompleted) return;
  if (!mainWindow) createWindow();
  mainWindow?.show();
  mainWindow?.focus();
});

app.on('before-quit', (event) => {
  if (quitCompleted) {
    detachedTabs.shutdown();
    browserGuests.closeAll();
    return;
  }
  if (!rendererCloseApproved && mainWindow && !mainWindow.isDestroyed()) {
    event.preventDefault();
    if (!rendererReady || rendererProcessGone || (mainWindow.webContents.isCrashed?.() ?? false)) {
      if (updateQuitRequested) {
        updateQuitRequested = false;
        appUpdates.abortInstall(
          new Error('The workbench is unavailable. Restart it before installing the update.'),
        );
        return;
      }
      rendererCloseApproved = true;
      app.quit();
      return;
    }
    requestRendererClose(true);
    return;
  }
  event.preventDefault();
  if (quitting || finalizingDetachedClose) return;
  finalizingDetachedClose = true;
  void (async () => {
    try {
      await detachedTabs.prepareShutdown(
        rendererReady && !rendererProcessGone && !(mainWindow?.webContents.isCrashed?.() ?? true),
      );
    } catch (error) {
      finalizingDetachedClose = false;
      rendererCloseApproved = false;
      updateQuitRequested = false;
      appUpdates.abortInstall(error);
      mainWindow?.show();
      await dialog.showMessageBox({ type: 'error', message: String(error) });
      return;
    }
    finalizingDetachedClose = false;
    quitting = true;
    detachedTabs.shutdown();
    powerAgents.disconnect();
    powerService?.dispose();
    browserGuests.closeAll();
    if (restartTimer) clearTimeout(restartTimer);
    if (runtimeStabilityTimer) clearTimeout(runtimeStabilityTimer);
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
    // The macOS native updater owns its final quit after staging; process-based installers must launch first.
    quitCompleted = process.platform === 'darwin';
    const updateInstalled = await appUpdates.commitInstall(updateQuitRequested);
    quitCompleted = true;
    if (updateInstalled) {
      app.quit();
      return;
    }
    if (updateQuitRequested) {
      await dialog.showMessageBox({
        type: 'error',
        message: 'Hearth could not install the update. Restart Hearth and try again.',
      });
      app.relaunch();
    }
    app.quit();
  })();
});
import { registerSimulatorHandlers } from './simulator-handlers';
import { DetachedTabManager } from './detached-tab-manager';
import { DetachedHeaderRegionsSchema, DetachedTabTargetSchema } from '@hearth/contracts';

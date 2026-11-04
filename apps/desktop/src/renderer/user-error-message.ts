import type { TFunction } from 'i18next';
import { desktopI18n } from './i18n';
import type en from '../i18n/locales/en.json';

type ErrorKey =
  | `sourceControl.notifications.${keyof typeof en.sourceControl.notifications}`
  | `userErrors.${keyof typeof en.userErrors}`
  | `workspaceErrors.${keyof typeof en.workspaceErrors}`
  | 'editor.saveConflict'
  | 'scripts.discoveryFailed'
  | 'scripts.discoverySaveFailed'
  | 'chatComposer.imageLimit'
  | 'chatResponse.accountRemoved'
  | 'planUi.implementationFailed'
  | 'chatComposer.draftBusy'
  | 'chatFileLink.notFound'
  | 'browser.annotationScreenshotRequired'
  | 'browser.annotationNoActiveAgent'
  | 'browser.annotationSendFailed'
  | 'providerUsage.resetCreditRequestFailed'
  | 'sourceControl.cancelCommitMessageGenerationFailed'
  | 'sourceControl.generateCommitMessageFailed'
  | `ssh.relayMessages.${keyof typeof en.ssh.relayMessages}`;

const simulatorRules: readonly [RegExp, ErrorKey][] = [
  [/\b(?:device_gone|device_not_ready|stale_attachment)\b/, 'userErrors.simulatorDisconnected'],
  [/\bdevice_in_use\b/, 'userErrors.simulatorInUse'],
  [/\battachment_limit\b/, 'userErrors.simulatorLimit'],
  [/\bunsupported_capability\b/, 'userErrors.simulatorUnsupported'],
  [/\boutcome_unknown\b/, 'userErrors.simulatorOutcomeUnknown'],
];

// Shared by direct Git actions and multi-step remote notifications.
const gitRemoteRules: readonly [RegExp, ErrorKey][] = [
  // Explicit filesystem failures take precedence over diagnostic text from remote commands.
  [/\b(?:EACCES|EPERM)\b/, 'workspaceErrors.permissionDenied'],
  [
    /could not resolve|unable to access.*(?:connect|timed out)|connection (?:refused|reset|timed out)|network is unreachable|ETIMEDOUT|ENOTFOUND/i,
    'sourceControl.notifications.networkFailure',
  ],
  [
    /authentication failed|could not read (?:Username|Password)|remote:[^\r\n]*(?:permission[^\r\n]*denied|access denied)|permission denied \((?:publickey|password|keyboard-interactive|hostbased|gssapi-with-mic|gssapi-keyex|none)(?:,\s*(?:publickey|password|keyboard-interactive|hostbased|gssapi-with-mic|gssapi-keyex|none))*\)|HTTP[^\r\n]*403/i,
    'sourceControl.notifications.authFailure',
  ],
  [/permission denied|access denied/i, 'workspaceErrors.permissionDenied'],
  [
    /protected branch|pre-receive hook declined|repository rule/i,
    'sourceControl.notifications.policyRejected',
  ],
  [
    /not possible to fast-forward|cannot fast-forward/i,
    'sourceControl.notifications.fastForwardFailed',
  ],
  [/non-fast-forward|fetch first/i, 'sourceControl.notifications.pushRejected'],
];

const rules: readonly [RegExp, ErrorKey][] = [
  [/\bCHAT_PLAN_UNAVAILABLE\b|This plan is no longer available/, 'userErrors.planUnavailable'],
  [/\bPLUGIN_DISABLED\b|Enable its plugin in Settings/, 'userErrors.pluginDisabled'],
  [
    /\bPLUGIN_NATIVE_COMMAND_CONFLICT\b|Invoke the Hearth skill in a separate message/,
    'userErrors.pluginConflict',
  ],
  [/\bPLUGIN_CLI_UNAVAILABLE\b/, 'userErrors.pluginCliUnavailable'],
  [
    /\bREMOTE_OUTCOME_UNKNOWN\b|Waiting for confirmation of the submitted message\./,
    'userErrors.outcomeUnknown',
  ],
  [/\bREMOTE_SERVICE_UNRESPONSIVE\b/, 'ssh.relayMessages.REMOTE_SERVICE_UNRESPONSIVE'],
  [/\bREMOTE_RELAY_UPGRADE_PENDING\b/, 'ssh.relayMessages.REMOTE_RELAY_UPGRADE_PENDING'],
  [/\bREMOTE_RELAY_UPGRADE_REQUIRED\b/, 'ssh.relayMessages.REMOTE_RELAY_UPGRADE_REQUIRED'],
  [/\bREMOTE_HANDSHAKE_TIMEOUT\b/, 'ssh.relayMessages.REMOTE_HANDSHAKE_TIMEOUT'],
  [/\bPROVIDER_NOT_READY\b/, 'workspaceErrors.providerUnavailable'],
  [/\bPROVIDER_DISABLED\b/, 'workspaceErrors.providerDisabled'],
  [/\bPROVIDER_NOT_FOUND\b/, 'workspaceErrors.providerMissing'],
  [/\bPROVIDER_ACCOUNT_REMOVED\b/, 'chatResponse.accountRemoved'],
  [/\bCHAT_IMAGE_(?:LIMIT|COUNT|SIZE)\b/, 'chatComposer.imageLimit'],
  [/\bCHAT_IMAGE_TYPE\b/, 'userErrors.imageType'],
  [/\bCHAT_FILE_SIZE\b/, 'userErrors.fileSize'],
  [/\bCHAT_ARCHIVE_BUSY\b/, 'userErrors.archiveBusy'],
  [/\bSSH_HOST_KEY_REJECTED\b/, 'userErrors.hostKey'],
  [
    /\b(?:SSH_AUTHENTICATION_CANCELED|SSH_PASSWORDLESS_CANCELED|REMOTE_REQUEST_CANCELED|CHAT_SUBMISSION_CANCELLED)\b/,
    'userErrors.cancelled',
  ],
  [
    /\b(?:SSH_AUTHENTICATION_[A-Z_]+|AUTHENTICATION_FAILED|UNAUTHORIZED)\b|invalid[_ ]api[_ ]key|authentication failed|HTTP\s+401\b/i,
    'userErrors.auth',
  ],
  [
    /\b(?:RATE_LIMIT[A-Z_]*|RESOURCE_EXHAUSTED)\b|rate limit|too many requests|HTTP\s+429\b/i,
    'userErrors.rateLimit',
  ],
  [/\b(?:EACCES|EPERM)\b/, 'workspaceErrors.permissionDenied'],
  [/\bENOSPC\b/, 'workspaceErrors.diskFull'],
  [
    /\b(?:CHAT_(?:BRANCH_BUSY|DRAFT_BUSY|PLAN_BUSY|REQUEST_PENDING|WRITER_CONFLICT)|TERMINAL_SERVICE_BUSY|REMOTE_BUSY|SSH_PASSWORDLESS_BUSY)\b/,
    'userErrors.busy',
  ],
  [
    /\b(?:GIT_CHANGE_STALE|GIT_OPERATION_CHANGED|CHAT_EDIT_STALE|CHAT_THREAD_CHANGED|CHAT_VERSION_CHANGED)\b/,
    'userErrors.stale',
  ],
  [/Author identity unknown|unable to auto-detect email address/i, 'userErrors.gitIdentity'],
  [/\bCONFLICT\b|unmerged files|resolve your current index/i, 'userErrors.gitConflict'],
  [/\bTERMINAL_CWD_UNAVAILABLE\b/, 'workspaceErrors.terminalDirectoryUnavailable'],
  [/\bTERMINAL_SPAWN_FAILED\b/, 'workspaceErrors.terminalStartFailed'],
  [/\bTERMINAL_SESSION_NOT_FOUND\b/, 'workspaceErrors.terminalSessionMissing'],
  [/\bTERMINAL_NOT_WRITABLE\b/, 'workspaceErrors.terminalNotWritable'],
  [/\bTERMINAL_TARGET_UNAVAILABLE\b/, 'workspaceErrors.terminalTargetUnavailable'],
  [/\bTERMINAL_SNAPSHOT_TOO_LARGE\b/, 'workspaceErrors.terminalSnapshotTooLarge'],
  [/\bTERMINAL_[A-Z_]+\b/, 'workspaceErrors.terminalUnavailable'],
  [/\bENOENT\b/, 'workspaceErrors.fileMissing'],
  [/\bWORKSPACE_(?:NOT_AVAILABLE|NOT_FOUND)\b/, 'workspaceErrors.workspaceUnavailable'],
  [
    /\b(?:ECONNRESET|ECONNREFUSED|ETIMEDOUT|ENOTFOUND|EPIPE|SSH_CONNECTION_LOST)\b|Failed to fetch|network error/i,
    'userErrors.network',
  ],
  [/\b(?:SSH|REMOTE)_[A-Z_]+\b/, 'userErrors.ssh'],
];

/** Maps failures at presentation boundaries only; callers retain raw errors for control flow. */
export function userErrorMessage(
  reason: unknown,
  fallback: ErrorKey = 'workspaceErrors.generic',
  t: TFunction = desktopI18n.t.bind(desktopI18n),
): string {
  const value =
    reason && typeof reason === 'object'
      ? (reason as { code?: unknown; message?: unknown })
      : undefined;
  const message =
    typeof reason === 'string' ? reason : typeof value?.message === 'string' ? value.message : '';
  const code = typeof value?.code === 'string' ? value.code : '';
  const activeRules = fallback.startsWith('userErrors.simulator')
    ? [...simulatorRules, ...rules]
    : fallback === 'userErrors.git'
      ? [...gitRemoteRules, ...rules]
      : rules;
  // Only explicitly curated messages may pass through, never arbitrary runtime text.
  const safeKeys: ErrorKey[] = [
    fallback,
    'editor.saveConflict',
    'planUi.implementationFailed',
    'chatComposer.draftBusy',
    'chatFileLink.notFound',
    'browser.annotationScreenshotRequired',
    'browser.annotationNoActiveAgent',
    'browser.annotationSendFailed',
    ...activeRules.map(([, key]) => key),
  ];
  for (const key of safeKeys) if (message === t(key)) return t(key);
  const match = activeRules.find(([pattern]) => pattern.test(`${code} ${message}`));
  return t(match?.[1] ?? fallback);
}

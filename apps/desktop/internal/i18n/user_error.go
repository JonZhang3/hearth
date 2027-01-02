package i18n

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	c "github.com/JonZhang3/hearth/internal/contracts"
)

type userErrorRule struct {
	pattern *regexp.Regexp
	key     string
	// broad marks a text that covers many causes, so what the host reported is
	// offered as details beside it.
	broad bool
	// detail names the one RuntimeError detail the text needs. The rule is
	// skipped without it.
	detail string
}

// UserMessage is a failure in the user's words.
type UserMessage struct {
	// Text says what is wrong and what to do next.
	Text string
	// Detail is what the host reported, without credentials, when Text alone
	// can't tell the cause. It is not translated.
	Detail string
	// Unexplained reports that no rule knew the cause, so Text only names the
	// kind of operation.
	Unexplained bool
}

var simulatorRules = []userErrorRule{
	{pattern: regexp.MustCompile(`\b(?:device_gone|device_not_ready|stale_attachment)\b`), key: "userErrors.simulatorDisconnected"},
	{pattern: regexp.MustCompile(`\bdevice_in_use\b`), key: "userErrors.simulatorInUse"},
	{pattern: regexp.MustCompile(`\battachment_limit\b`), key: "userErrors.simulatorLimit"},
	{pattern: regexp.MustCompile(`\bunsupported_capability\b`), key: "userErrors.simulatorUnsupported"},
	{pattern: regexp.MustCompile(`\boutcome_unknown\b`), key: "userErrors.simulatorOutcomeUnknown"},
}

// fileRules read what the operating system says about a path.
var fileRules = []userErrorRule{
	{pattern: regexp.MustCompile(`(?i): (?:permission denied|access is denied)\.?$`), key: "fileErrors.permissionDenied"},
	{pattern: regexp.MustCompile(`\bFILE_IN_USE\b|(?i)being used by another process|text file busy|device or resource busy`), key: "fileErrors.inUse"},
	{pattern: regexp.MustCompile(`\bFILE_KIND_UNSUPPORTED\b`), key: "fileErrors.unsupportedKind"},
	{pattern: regexp.MustCompile(`\bFILE_NAME_INVALID\b|(?i)the filename, directory name, or volume label syntax is incorrect`), key: "fileErrors.invalidName"},
	{pattern: regexp.MustCompile(`(?i): (?:no such file or directory|the system cannot find the (?:file|path) specified)\.?$`), key: "fileErrors.missing"},
}
var gitRemoteRules = []userErrorRule{
	{pattern: regexp.MustCompile(`\bGIT_TRACKING_BRANCH_NAME_EXISTS\b`), key: "sourceControl.trackingBranchNameExists"},
	{pattern: regexp.MustCompile(`\b(?:EACCES|EPERM)\b`), key: "fileErrors.permissionDenied"},
	{pattern: regexp.MustCompile(`(?i)could not resolve|unable to access.*(?:connect|timed out)|connection (?:refused|reset|timed out)|network is unreachable|ETIMEDOUT|ENOTFOUND`), key: "sourceControl.notifications.networkFailure"},
	{pattern: regexp.MustCompile(`(?i)authentication failed|could not read (?:Username|Password)|remote:[^\r\n]*(?:permission[^\r\n]*denied|access denied)|permission denied \((?:publickey|password|keyboard-interactive|hostbased|gssapi-with-mic|gssapi-keyex|none)(?:,\s*(?:publickey|password|keyboard-interactive|hostbased|gssapi-with-mic|gssapi-keyex|none))*\)|HTTP[^\r\n]*403`), key: "sourceControl.notifications.authFailure"},
	{pattern: regexp.MustCompile(`(?i)permission denied|access denied`), key: "fileErrors.permissionDenied"},
	{pattern: regexp.MustCompile(`(?i)protected branch|pre-receive hook declined|repository rule`), key: "sourceControl.notifications.policyRejected"},
	{pattern: regexp.MustCompile(`(?i)not possible to fast-forward|cannot fast-forward`), key: "sourceControl.notifications.fastForwardFailed"},
	{pattern: regexp.MustCompile(`(?i)non-fast-forward|fetch first`), key: "sourceControl.notifications.pushRejected"},
}

// chatSendRules explain why a Chat turn could not start. A failed launch
// reports a missing executable, which the generic rules read as a missing file.
var chatSendRules = []userErrorRule{
	{pattern: regexp.MustCompile(`\bPROVIDER_SESSION_OCCUPIED\b|\bCHAT_WRITER_CONFLICT\b`), key: "userErrors.chatSessionOccupied"},
	{pattern: regexp.MustCompile(`\bPROVIDER_SESSION_ARCHIVED\b|(?i) is archived\b`), key: "userErrors.chatSessionArchived"},
	{pattern: regexp.MustCompile(`\bPROVIDER_SESSION_MISSING\b`), key: "userErrors.chatSessionMissing"},
	{pattern: regexp.MustCompile(`\bPROVIDER_MODEL_UNAVAILABLE\b`), key: "userErrors.chatModelUnavailable"},
	{pattern: regexp.MustCompile(`\bMCP_[A-Z_]+\b`), key: "userErrors.chatMcp"},
	{pattern: regexp.MustCompile(`(?i)executable file not found|fork/exec|exec format error|Codex executable`), key: "userErrors.chatProviderLaunch", broad: true},
}
var userErrorRules = []userErrorRule{
	{pattern: regexp.MustCompile(`\b(?:PROJECT_PATH_OVERLAPS_WORK_ROOT)\b`), key: "userErrors.projectOverlap", detail: "path"},
	{pattern: regexp.MustCompile(`\b(?:PROJECT_PATH_OVERLAPS_WORK_ROOT)\b`), key: "userErrors.projectOverlapUnnamed"},
	{pattern: regexp.MustCompile(`\b(?:PROJECT_NOT_FOUND|PROJECT_HOST_NOT_FOUND)\b`), key: "userErrors.projectMissing"},
	{pattern: regexp.MustCompile(`\bPROJECT_FOLDER_EXISTS\b`), key: "userErrors.projectFolderExists"},
	{pattern: regexp.MustCompile(`\bPROJECT_RELINK_BUSY\b`), key: "userErrors.projectRelinkBusy"},
	{pattern: regexp.MustCompile(`\bPROJECT_FOLDER_NESTED\b`), key: "userErrors.projectFolderNested", detail: "path"},
	{pattern: regexp.MustCompile(`\bPROJECT_FOLDER_ADDED\b`), key: "userErrors.projectFolderAdded", detail: "path"},
	{pattern: regexp.MustCompile(`\bPROJECT_FOLDER_LAST\b`), key: "userErrors.projectFolderLast"},
	{pattern: regexp.MustCompile(`\bPROJECT_FOLDER_NOT_FOUND\b`), key: "userErrors.projectFolderMissing"},
	{pattern: regexp.MustCompile(`\bPROJECT_FOLDER_FIRST_GIT\b`), key: "userErrors.projectFolderFirstGit"},
	{pattern: regexp.MustCompile(`\b(?:PROJECT_REMOVE_BLOCKED)\b`), key: "userErrors.projectInUse"},
	{pattern: regexp.MustCompile(`\b(?:PROJECT_GIT_INIT_FAILED)\b`), key: "userErrors.projectGitInit", broad: true},
	{pattern: regexp.MustCompile(`\b(?:PROJECT_CREATE_GIT_IDENTITY_REQUIRED)\b`), key: "userErrors.gitIdentity"},
	{pattern: regexp.MustCompile(`\b(?:PROJECT_HOST_ALREADY_BOUND)\b`), key: "userErrors.projectHostBound"},
	{pattern: regexp.MustCompile(`\b(?:PROJECT_HOST_DUPLICATE)\b`), key: "userErrors.projectHostDuplicate"},
	{pattern: regexp.MustCompile(`\b(?:PROJECT_HOST_REMOVE_BLOCKED)\b`), key: "userErrors.projectHostInUse"},
	{pattern: regexp.MustCompile(`\b(?:NOT_GIT_REPOSITORY)\b`), key: "userErrors.repositoryRequired"},
	{pattern: regexp.MustCompile(`\b(?:WORKTREE_BRANCH_EXISTS)\b`), key: "userErrors.worktreeBranchExists", detail: "branch"},
	{pattern: regexp.MustCompile(`\b(?:WORKTREE_BRANCH_EXISTS)\b`), key: "userErrors.worktreeBranchExistsUnnamed"},
	{pattern: regexp.MustCompile(`\b(?:INVALID_WORKTREE_NAME)\b`), key: "userErrors.worktreeName"},
	{pattern: regexp.MustCompile(`\b(?:WORKTREE_BASE_REQUIRED)\b`), key: "userErrors.worktreeBase"},
	{pattern: regexp.MustCompile(`\b(?:WORKTREE_PATH_MISSING|CHAT_WORKTREE_PATH_MISSING)\b`), key: "userErrors.worktreePathMissing", detail: "path"},
	{pattern: regexp.MustCompile(`\bWORKTREE_FOLDER_EMPTY\b`), key: "userErrors.worktreeRepositoryEmpty"},
	{pattern: regexp.MustCompile(`\b(?:WORKTREE_PATH_UNAVAILABLE)\b`), key: "userErrors.worktreeFolder"},
	{pattern: regexp.MustCompile(`\b(?:WORKTREE_CREATE_FAILED)\b`), key: "userErrors.worktreeCreate", broad: true},
	{pattern: regexp.MustCompile(`\b(?:WORKTREE_REMOVE_BLOCKED)\b`), key: "userErrors.worktreeInUse"},
	{pattern: regexp.MustCompile(`\b(?:DIRECTORY_TOO_LARGE)\b`), key: "userErrors.directoryTooLarge"},
	{pattern: regexp.MustCompile(`\b(?:INVALID_DIRECTORY)\b`), key: "userErrors.directoryInvalid"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_ARCHIVED)\b`), key: "userErrors.chatArchived"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_ARCHIVE_PENDING)\b`), key: "userErrors.chatArchivePending"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_ARCHIVE_EMPTY)\b`), key: "userErrors.chatArchiveEmpty"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_THREAD_BUSY|CHAT_TURN_RUNNING|TERMINAL_AGENT_BUSY)\b`), key: "userErrors.chatRunning"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_(?:THREAD|TAB|VIEW)_NOT_FOUND)\b`), key: "userErrors.chatMissing"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_ATTACHMENT_MISSING)\b`), key: "userErrors.attachmentUnavailable"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_EDIT_BOUNDARY_UNAVAILABLE|CHAT_MESSAGE_NOT_RESTORABLE)\b`), key: "chat.branching.unavailable"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_THREAD_CONFIGURATION_LOCKED)\b`), key: "userErrors.chatConfigurationLocked"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_SIDE_NOT_STARTED)\b`), key: "userErrors.chatSideNotStarted"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_SIDE_(?:UNSUPPORTED|NESTED|DETACH_UNAVAILABLE))\b`), key: "userErrors.chatSideUnsupported"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_MOVE_NOT_EMPTY)\b`), key: "userErrors.chatMoveNotEmpty"},
	{pattern: regexp.MustCompile(`\b(?:CHAT_COMMAND_UNSUPPORTED)\b`), key: "userErrors.chatCommandUnsupported"},
	{pattern: regexp.MustCompile(`\b(?:MODEL_NOT_FOUND|PROVIDER_MODEL_UNAVAILABLE)\b`), key: "userErrors.chatModelUnavailable"},
	{pattern: regexp.MustCompile(`\bAGENT_PROFILE_NOT_FOUND\b`), key: "userErrors.agentProfileMissing"},
	{pattern: regexp.MustCompile(`\b(?:PROVIDER_NOT_INSTALLED|PROVIDER_NOT_AVAILABLE)\b`), key: "providerErrors.unavailable"},
	{pattern: regexp.MustCompile(`\b(?:GIT_AUTHENTICATION_FAILED)\b`), key: "sourceControl.notifications.authFailure"},
	{pattern: regexp.MustCompile(`\b(?:GIT_NETWORK_FAILURE)\b`), key: "sourceControl.notifications.networkFailure"},
	{pattern: regexp.MustCompile(`\b(?:GIT_REMOTE_NOT_FOUND)\b`), key: "sourceControl.notifications.remoteNotFound"},
	{pattern: regexp.MustCompile(`\b(?:GIT_POLICY_REJECTED)\b`), key: "sourceControl.notifications.policyRejected"},
	{pattern: regexp.MustCompile(`\b(?:GIT_FAST_FORWARD_FAILED)\b`), key: "sourceControl.notifications.fastForwardFailed"},
	{pattern: regexp.MustCompile(`\b(?:GIT_PUSH_REJECTED)\b`), key: "sourceControl.notifications.pushRejected"},
	{pattern: regexp.MustCompile(`\b(?:GIT_CONFLICT)\b`), key: "userErrors.gitConflict"},
	{pattern: regexp.MustCompile(`\b(?:FILE_NOT_FOUND)\b`), key: "fileErrors.missing"},
	{pattern: regexp.MustCompile(`\b(?:SCRIPT_DIRECTORY_INVALID)\b`), key: "scripts.directoryMissing"},
	{pattern: regexp.MustCompile(`\b(?:SCRIPT_NOT_FOUND)\b`), key: "userErrors.scriptMissing"},
	{pattern: regexp.MustCompile(`\b(?:SCRIPT_RUNNING)\b`), key: "userErrors.scriptRunning"},
	{pattern: regexp.MustCompile(`\b(?:SCRIPT_STOP_TIMEOUT)\b`), key: "scripts.stopTimeout"},
	{pattern: regexp.MustCompile(`\b(?:TEXT_GENERATION_(?:FAILED|TIMEOUT))\b`), key: "userErrors.commitMessage", broad: true},
	{pattern: regexp.MustCompile(`\b(?:SKILL_NOT_FOUND)\b`), key: "userErrors.skillMissing"},
	{pattern: regexp.MustCompile(`\b(?:SKILL_NOT_(?:MANAGEABLE|REMOVABLE|REMOVED))\b`), key: "userErrors.skillLocked"},
	{pattern: regexp.MustCompile(`\b(?:SKILL_NOT_READABLE)\b`), key: "userErrors.skillUnreadable"},
	{pattern: regexp.MustCompile(`\b(?:PLUGIN_NOT_FOUND)\b`), key: "userErrors.pluginMissing"},
	{pattern: regexp.MustCompile(`\b(?:SSH_CLIENT_UNAVAILABLE)\b`), key: "userErrors.sshClientMissing"},
	{pattern: regexp.MustCompile(`\b(?:SSH_(?:CONNECTION_REQUIRED|DISCONNECTED|CONNECTION_STALE))\b`), key: "userErrors.sshNotConnected"},
	{pattern: regexp.MustCompile(`\b(?:SSH_TARGET_REMOVE_BLOCKED)\b`), key: "userErrors.sshInUse"},
	{pattern: regexp.MustCompile(`\b(?:SSH_HOST_KEY_REVOKED)\b`), key: "userErrors.sshHostKeyRevoked"},
	{pattern: regexp.MustCompile(`\b(?:SSH_FORWARD_UNAVAILABLE)\b`), key: "userErrors.sshForwardLimit"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_METHOD_UNAVAILABLE)\b`), key: "userErrors.remoteMethod"},
	{pattern: regexp.MustCompile(`\b(?:TERMINAL_RETIRED)\b`), key: "terminalErrors.closed"},
	{pattern: regexp.MustCompile(`\b(?:TERMINAL_SHELL_PROFILE_UNAVAILABLE)\b`), key: "terminalErrors.shellMissing"},
	{pattern: regexp.MustCompile(`\b(?:RUNTIME_STARTUP_TIMEOUT)\b`), key: "userErrors.startupTimeout"},
	{pattern: regexp.MustCompile(`\bCHAT_ATTACHMENT_UNAVAILABLE\b`), key: "userErrors.attachmentUnavailable"},
	{pattern: regexp.MustCompile(`\bCHAT_MOVE_ATTACHMENTS_BOUND\b`), key: "chat.attachmentsMoveBlocked"},
	{pattern: regexp.MustCompile(`\bCHAT_MOVE_CONTEXT_BOUND\b`), key: "chat.worktreeMoveBlocked"},
	{pattern: regexp.MustCompile(`\bCHAT_CHECKOUT_PENDING\b`), key: "chat.checkoutPending"},
	{pattern: regexp.MustCompile(`\bGIT_SWITCH_CHAT_RUNNING\b`), key: "chat.switchChatRunning"},
	{pattern: regexp.MustCompile(`\bGIT_SWITCH_OPERATION\b`), key: "chat.switchOperation"},
	{pattern: regexp.MustCompile(`\bGIT_SWITCH_DETACHED\b`), key: "chat.switchDetached"},
	{pattern: regexp.MustCompile(`\bGIT_SWITCH_CONFLICT\b`), key: "chat.switchConflict"},
	{pattern: regexp.MustCompile(`\bGIT_BRANCH_MISSING\b`), key: "chat.branchMissing"},
	{pattern: regexp.MustCompile(`\bGIT_BRANCH_OCCUPIED\b`), key: "sourceControl.checkedOut"},
	{pattern: regexp.MustCompile(`\bGIT_TRACKING_BRANCH_NAME_EXISTS\b`), key: "sourceControl.trackingBranchNameExists"},
	{pattern: regexp.MustCompile(`\bCHAT_FOLDER_UNAVAILABLE\b`), key: "userErrors.chatFolder"},
	{pattern: regexp.MustCompile(`\bPROVIDER_SECRET_UNAVAILABLE\b`), key: "userErrors.providerSecretUnavailable"},
	{pattern: regexp.MustCompile(`\bPROVIDER_LOGIN_STORAGE_UNAVAILABLE\b`), key: "userErrors.providerLoginStorage"},
	{pattern: regexp.MustCompile(`\bPROVIDER_LOGIN_UNREADABLE\b`), key: "userErrors.providerLoginUnreadable"},
	{pattern: regexp.MustCompile(`\bPROVIDER_LOGIN_MISSING\b`), key: "userErrors.providerLoginMissing"},
	{pattern: regexp.MustCompile(`\bPROVIDER_LOGIN_NOT_REPLACED\b`), key: "userErrors.providerLoginNotReplaced"},
	{pattern: regexp.MustCompile(`\bCHAT_DRAFT_FILES_DIRTY\b`), key: "chat.draftFilesDirty"},
	{pattern: regexp.MustCompile(`\bFILE_ENTRY_EXISTS\b`), key: "fileExplorer.entryExists"},
	{pattern: regexp.MustCompile(`\bCHAT_VIEW_FILES_DIRTY\b`), key: "navigation.blockerDirtyDraft"},
	{pattern: regexp.MustCompile(`\bSERVICE_STOP_TIMEOUT\b`), key: "userErrors.serviceStopTimeout"},
	{pattern: regexp.MustCompile(`\bPROJECT_REMOVE_RUNNING\b`), key: "userErrors.projectRunningChanged"},
	{pattern: regexp.MustCompile(`\bCHAT_PLAN_UNAVAILABLE\b|This plan is no longer available`), key: "userErrors.planUnavailable"},
	{pattern: regexp.MustCompile(`\bPLUGIN_DISABLED\b|Enable its plugin in Settings`), key: "userErrors.pluginDisabled"},
	{pattern: regexp.MustCompile(`\bPLUGIN_NATIVE_COMMAND_CONFLICT\b|Invoke the Hearth skill in a separate message`), key: "userErrors.pluginConflict"},
	{pattern: regexp.MustCompile(`\bPLUGIN_CLI_UNAVAILABLE\b`), key: "userErrors.pluginCliUnavailable"},
	{pattern: regexp.MustCompile(`\bREMOTE_OUTCOME_UNKNOWN\b|Waiting for confirmation of the submitted message\.`), key: "userErrors.outcomeUnknown"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_CONTROL_RELAY_UNREACHABLE)\b`), key: "userErrors.remoteRelayUnreachable"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_CONTROL_NOT_FOUND)\b`), key: "userErrors.remoteNotFound"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_CONTROL_PAIRING_ENDED|REMOTE_CONTROL_BUSY)\b`), key: "userErrors.remotePairingEnded"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_CONTROL_CODE_INVALID)\b`), key: "userErrors.remoteCodeInvalid"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_CONTROL_SAME_COMPUTER)\b`), key: "userErrors.remoteSameComputer"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_CONTROL_REFUSED)\b`), key: "userErrors.remoteRefused"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_CONTROL_NOT_PAIRED)\b`), key: "userErrors.remoteNotPaired"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_CONTROL_UPDATE_HERE)\b`), key: "userErrors.remoteUpdateHere"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_CONTROL_UPDATE_THERE)\b`), key: "userErrors.remoteUpdateThere"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_COMPUTER_OFFLINE)\b`), key: "userErrors.remoteComputerOffline"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_CONTROL_NOT_ALLOWED)\b`), key: "userErrors.remoteNotAllowed"},
	{pattern: regexp.MustCompile(`\b(?:REMOTE_FILE_TOO_LARGE)\b`), key: "userErrors.remoteFileTooLarge", detail: "megabytes"},
	{pattern: regexp.MustCompile(`\bREMOTE_PLATFORM_UNSUPPORTED\b`), key: "ssh.relayMessages.REMOTE_PLATFORM_UNSUPPORTED"},
	{pattern: regexp.MustCompile(`\bREMOTE_DISK_FULL\b`), key: "ssh.relayMessages.REMOTE_DISK_FULL"},
	{pattern: regexp.MustCompile(`\bREMOTE_HOME_UNWRITABLE\b`), key: "ssh.relayMessages.REMOTE_HOME_UNWRITABLE"},
	{pattern: regexp.MustCompile(`\bREMOTE_HOME_NOEXEC\b`), key: "ssh.relayMessages.REMOTE_HOME_NOEXEC"},
	{pattern: regexp.MustCompile(`\bREMOTE_SERVICE_START_FAILED\b`), key: "ssh.relayMessages.REMOTE_SERVICE_START_FAILED"},
	{pattern: regexp.MustCompile(`\bREMOTE_SERVICE_STOP_FAILED\b`), key: "ssh.relayMessages.REMOTE_SERVICE_STOP_FAILED"},
	{pattern: regexp.MustCompile(`\bREMOTE_SERVICE_NEWER\b`), key: "ssh.relayMessages.REMOTE_SERVICE_NEWER"},
	{pattern: regexp.MustCompile(`\bREMOTE_SERVICE_MANAGED\b`), key: "ssh.relayMessages.REMOTE_SERVICE_MANAGED"},
	{pattern: regexp.MustCompile(`\bSSH_CONFIG_UNREADABLE\b`), key: "userErrors.sshConfigUnreadable"},
	{pattern: regexp.MustCompile(`\bSSH_HOST_UNRESOLVED\b`), key: "userErrors.sshHostUnresolved"},
	{pattern: regexp.MustCompile(`\bSSH_CONNECTION_REFUSED\b`), key: "userErrors.sshRefused"},
	{pattern: regexp.MustCompile(`\bSSH_HOST_UNREACHABLE\b`), key: "userErrors.sshUnreachable"},
	{pattern: regexp.MustCompile(`\bREMOTE_SERVICE_UNRESPONSIVE\b`), key: "ssh.relayMessages.REMOTE_SERVICE_UNRESPONSIVE"},
	{pattern: regexp.MustCompile(`\bREMOTE_RELAY_UPGRADE_PENDING\b`), key: "ssh.relayMessages.REMOTE_RELAY_UPGRADE_PENDING"},
	{pattern: regexp.MustCompile(`\bREMOTE_RELAY_UPGRADE_REQUIRED\b`), key: "ssh.relayMessages.REMOTE_RELAY_UPGRADE_REQUIRED"},
	{pattern: regexp.MustCompile(`\bREMOTE_HANDSHAKE_TIMEOUT\b`), key: "ssh.relayMessages.REMOTE_HANDSHAKE_TIMEOUT"},
	{pattern: regexp.MustCompile(`\bPROVIDER_NOT_READY\b`), key: "providerErrors.unavailable"},
	{pattern: regexp.MustCompile(`\bPROVIDER_OUTDATED\b`), key: "providerErrors.outdated"},
	{pattern: regexp.MustCompile(`\bPROVIDER_DISABLED\b`), key: "providerErrors.disabled"},
	{pattern: regexp.MustCompile(`\bPROVIDER_NOT_FOUND\b`), key: "providerErrors.missing"},
	{pattern: regexp.MustCompile(`\bPROVIDER_ACCOUNT_REMOVED\b`), key: "chatResponse.accountRemoved"},
	{pattern: regexp.MustCompile(`\bCHAT_IMAGE_(?:LIMIT|COUNT|SIZE)\b`), key: "chatComposer.imageLimit"},
	{pattern: regexp.MustCompile(`\bCHAT_IMAGE_TYPE\b`), key: "userErrors.imageType"},
	{pattern: regexp.MustCompile(`\bCHAT_FILE_SIZE\b`), key: "userErrors.fileSize"},
	{pattern: regexp.MustCompile(`\bCHAT_ATTACHMENT_UPLOAD_SIZE\b`), key: "userErrors.attachmentUploadSize"},
	{pattern: regexp.MustCompile(`\bCHAT_ATTACHMENT_UPLOAD_LOST\b`), key: "userErrors.attachmentUploadLost"},
	{pattern: regexp.MustCompile(`\bCHAT_ARCHIVE_BUSY\b`), key: "userErrors.archiveBusy"},
	{pattern: regexp.MustCompile(`\bCHAT_ARCHIVE_SESSION_OCCUPIED\b`), key: "userErrors.archiveSessionOccupied"},
	{pattern: regexp.MustCompile(`\bSSH_HOST_KEY_CHANGED\b`), key: "userErrors.hostKeyChanged"},
	{pattern: regexp.MustCompile(`\bSSH_HOST_KEY_REJECTED\b`), key: "userErrors.hostKey"},
	{pattern: regexp.MustCompile(`\bSSH_FORWARD_PORT_UNAVAILABLE\b`), key: "userErrors.forwardPort"},
	{pattern: regexp.MustCompile(`\bPROJECT_CLONE_FAILED\b`), key: "userErrors.clone", broad: true},
	{pattern: regexp.MustCompile(`\bPROJECT_CLONE_TIMEOUT\b`), key: "userErrors.cloneTimeout"},
	{pattern: regexp.MustCompile(`\bPROJECT_(?:CLONE_DESTINATION|CREATE_TARGET)_NOT_EMPTY\b`), key: "userErrors.projectTarget"},
	{pattern: regexp.MustCompile(`\bPROJECT_(?:CLONE_DESTINATION|CREATE_PARENT|CREATE_TARGET|PATH)_UNAVAILABLE\b`), key: "userErrors.project"},
	{pattern: regexp.MustCompile(`\bREMOTE_REPOSITORY_REQUIRED\b`), key: "userErrors.repositoryRequired"},
	{pattern: regexp.MustCompile(`\bGIT_UNAVAILABLE\b`), key: "userErrors.gitMissing"},
	{pattern: regexp.MustCompile(`\b(?:SSH_AUTHENTICATION_CANCELED|SSH_PASSWORDLESS_CANCELED|REMOTE_REQUEST_CANCELED|CHAT_SUBMISSION_CANCELLED)\b`), key: "userErrors.cancelled"},
	{pattern: regexp.MustCompile(`(?i)\b(?:SSH_AUTHENTICATION_[A-Z_]+|AUTHENTICATION_FAILED|UNAUTHORIZED)\b|invalid[_ ]api[_ ]key|authentication failed|HTTP\s+401\b`), key: "userErrors.auth"},
	{pattern: regexp.MustCompile(`(?i)\b(?:RATE_LIMIT[A-Z_]*|RESOURCE_EXHAUSTED)\b|rate limit|too many requests|HTTP\s+429\b`), key: "userErrors.rateLimit"},
	{pattern: regexp.MustCompile(`\b(?:EACCES|EPERM|SQLITE_PERM|SQLITE_READONLY)\b`), key: "fileErrors.permissionDenied"},
	{pattern: regexp.MustCompile(`\b(?:ENOSPC|SQLITE_FULL)\b|(?i)no space left on device|not enough space on the disk`), key: "fileErrors.diskFull"},
	{pattern: regexp.MustCompile(`\b(?:GIT_SWITCH_RUNNING|CHAT_SUBMISSION_PENDING|SCRIPT_STOPPING|SKILL_UPDATE_BUSY|TEXT_GENERATION_BUSY|RUNTIME_BUSY|SSH_SERVICE_BUSY|REMOTE_REQUEST_DUPLICATE|CHAT_(?:BRANCH_BUSY|DRAFT_BUSY|PLAN_BUSY|REQUEST_PENDING|WRITER_CONFLICT)|TERMINAL_SERVICE_BUSY|REMOTE_BUSY|SSH_PASSWORDLESS_BUSY)\b`), key: "userErrors.busy"},
	{pattern: regexp.MustCompile(`\b(?:GIT_CHANGE_STALE|PROVIDER_CONFIG_CONFLICT|PROVIDER_MAINTENANCE_(?:STALE|EXPIRED)|SKILL_CHANGED|GIT_OPERATION_CHANGED|CHAT_EDIT_STALE|CHAT_DRAFT_REVISION_CONFLICT|CHAT_THREAD_CHANGED|CHAT_VERSION_CHANGED)\b`), key: "userErrors.stale"},
	{pattern: regexp.MustCompile(`\bGIT_CHANGE_PARTIAL\b`), key: "userErrors.gitChangePartial"},
	{pattern: regexp.MustCompile(`(?i)Author identity unknown|unable to auto-detect email address`), key: "userErrors.gitIdentity"},
	{pattern: regexp.MustCompile(`(?i)\bCONFLICT\b|unmerged files|resolve your current index`), key: "userErrors.gitConflict"},
	{pattern: regexp.MustCompile(`\bTERMINAL_CWD_UNAVAILABLE\b`), key: "terminalErrors.directoryUnavailable"},
	{pattern: regexp.MustCompile(`\bTERMINAL_SPAWN_FAILED\b`), key: "terminalErrors.startFailed", broad: true},
	{pattern: regexp.MustCompile(`\bTERMINAL_(?:SESSION_NOT_FOUND|RECOVERY_UNAVAILABLE)\b`), key: "terminalErrors.sessionMissing"},
	{pattern: regexp.MustCompile(`\bTERMINAL_NOT_WRITABLE\b`), key: "terminalErrors.notWritable"},
	{pattern: regexp.MustCompile(`\bSCRIPT_NOT_RUNNING\b`), key: "scripts.state.stopped"},
	{pattern: regexp.MustCompile(`\bTERMINAL_TARGET_UNAVAILABLE\b`), key: "terminalErrors.targetUnavailable"},
	{pattern: regexp.MustCompile(`\bTERMINAL_SNAPSHOT_TOO_LARGE\b`), key: "terminalErrors.snapshotTooLarge"},
	{pattern: regexp.MustCompile(`\bTERMINAL_AGENT_NOT_READY\b`), key: "annotation.agentNotReady"},
	{pattern: regexp.MustCompile(`\bTERMINAL_AGENT_HOOKS_DISABLED\b`), key: "annotation.hooksRequired"},
	{pattern: regexp.MustCompile(`\bTERMINAL_ANNOTATION_TOO_LARGE\b`), key: "annotation.tooLong"},
	{pattern: regexp.MustCompile(`\bTERMINAL_[A-Z_]+\b`), key: "terminalErrors.unavailable", broad: true},
	{pattern: regexp.MustCompile(`\bENOENT\b`), key: "fileErrors.missing"},
	{pattern: regexp.MustCompile(`\bWORKTREE_(?:NOT_AVAILABLE|NOT_FOUND)\b`), key: "worktreeErrors.unavailable"},
	{pattern: regexp.MustCompile(`(?i)\b(?:ECONNRESET|ECONNREFUSED|ETIMEDOUT|ENOTFOUND|EPIPE|SSH_CONNECTION_LOST)\b|Failed to fetch|network error|no such host|network is unreachable|connection (?:refused|reset)`), key: "userErrors.network"},
	{pattern: regexp.MustCompile(`context deadline exceeded|i/o timeout`), key: "userErrors.timeout"},
	{pattern: regexp.MustCompile(`\b(?:SSH|REMOTE)_[A-Z_]+\b`), key: "userErrors.ssh", broad: true},
}

// credentialPatterns find the secrets that Git, SSH and the agents can print in
// an error. What their groups hold stays, and the rest is masked.
var credentialPatterns = []*regexp.Regexp{
	// The user name or password of a URL.
	regexp.MustCompile(`(://)[^/\s]+(@)`),
	regexp.MustCompile(`(?i)(\b(?:authorization|proxy-authorization|cookie|set-cookie)["']?\s*[:=]\s*)[^\r\n]+`),
	regexp.MustCompile(`(?i)(\bbearer\s+)[^\s"']+`),
	regexp.MustCompile(`(?i)([\w-]*(?:token|password|passwd|passphrase|secret|api[_-]?key|access[_-]?key)["']?\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s"',;&]+)`),
	// The same names as a command-line flag.
	regexp.MustCompile(`(?i)(--?[\w-]*(?:token|password|passphrase|secret|api-?key)\s+)(?:"[^"]*"|'[^']*'|\S+)`),
	// Tokens that are recognizable without a name.
	regexp.MustCompile(`()\b(?:sk-[\w-]{8,}|gh[a-z]_\w{8,}|github_pat_\w{8,}|glpat-[\w-]{8,}|xox[a-z]-[\w-]{8,}|AKIA[A-Z0-9]{12,}|AIza[\w-]{20,}|eyJ[\w-]{8,}\.[\w.-]+)`),
}

// maxErrorDetail keeps the details of an error readable in a notice.
const maxErrorDetail = 1000

// errorDetail is what the host reported, safe to show and copy.
func errorDetail(code, message string) string {
	message = strings.TrimSpace(message)
	for _, pattern := range credentialPatterns {
		message = pattern.ReplaceAllString(message, "${1}***${2}")
	}
	if len(message) > maxErrorDetail {
		end := maxErrorDetail
		for !utf8.RuneStart(message[end]) {
			end--
		}
		message = message[:end] + "…"
	}
	if message != "" && (code == "" || code == "INTERNAL_ERROR" || code == "RUNTIME_ERROR") {
		return message
	}
	if message != "" {
		return code + ": " + message
	}
	return code
}

// UserError is the text of ExplainError, for a place without room for details.
func (t Translator) UserError(reason error, fallback string) string {
	return t.ExplainError(reason, fallback).Text
}

// ExplainError puts a failure in the user's words. Text holds only curated
// messages; what the host reported goes to Detail, with its credentials masked.
// Callers retain the original error for retry.
func (t Translator) ExplainError(reason error, fallback string) UserMessage {
	rules := userErrorRules
	if strings.HasPrefix(fallback, "userErrors.simulator") {
		rules = append(append([]userErrorRule{}, simulatorRules...), rules...)
	} else if fallback == "userErrors.files" {
		rules = append(append([]userErrorRule{}, fileRules...), rules...)
	} else if fallback == "userErrors.chatSend" {
		rules = append(append([]userErrorRule{}, chatSendRules...), rules...)
	} else if fallback == "userErrors.git" {
		rules = append(append([]userErrorRule{}, gitRemoteRules...), rules...)
	}
	message, code := "", ""
	if reason != nil {
		message = reason.Error()
	}
	var typed *c.RuntimeError
	if errors.As(reason, &typed) {
		message = typed.Message
		code = typed.Code
	}
	if code == c.SSHKeyUnprotected {
		return UserMessage{Text: t.sshKeyUnprotected(typed.Details)}
	}
	// A caller can also fail with a text that is already translated.
	safe := []string{fallback, "editor.saveConflict", "planUi.implementationFailed", "chatComposer.draftBusy", "chatComposer.imageLimit", "chatComposer.fileLimit", "chatFileLink.notFound", "browser.annotationScreenshotRequired", "browser.annotationNoActiveAgent", "browser.annotationSendFailed"}
	for _, rule := range rules {
		if rule.detail == "" {
			safe = append(safe, rule.key)
		}
	}
	for _, key := range safe {
		if translated := catalog.Format(t.Locale, key, nil); message == translated {
			return UserMessage{Text: translated}
		}
	}
	for _, rule := range rules {
		if !rule.pattern.MatchString(code + " " + message) {
			continue
		}
		var args map[string]any
		if rule.detail != "" {
			if typed == nil {
				continue
			}
			value, _ := typed.Details[rule.detail].(string)
			if value == "" {
				continue
			}
			args = map[string]any{rule.detail: value}
		}
		explained := UserMessage{Text: catalog.Format(t.Locale, rule.key, args)}
		if rule.broad {
			explained.Detail = errorDetail(code, message)
		}
		return explained
	}
	return UserMessage{Text: catalog.Format(t.Locale, fallback, nil), Detail: errorDetail(code, message), Unexplained: true}
}

// sshKeyUnprotected names the private key, and who else can access it, as far as
// OpenSSH told.
func (t Translator) sshKeyUnprotected(details map[string]any) string {
	file, _ := details["file"].(string)
	account, _ := details["account"].(string)
	switch {
	case file == "":
		return t.UserErrorsSshKeyUnprotected()
	case account == "":
		return t.UserErrorsSshKeyUnprotectedFile(file)
	}
	return t.UserErrorsSshKeyUnprotectedAccount(account, file)
}

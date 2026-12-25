package i18n

import (
	"errors"
	c "github.com/JonZhang3/hearth/internal/contracts"
	"regexp"
	"strings"
)

type userErrorRule struct {
	pattern *regexp.Regexp
	key     string
}

var simulatorRules = []userErrorRule{
	{regexp.MustCompile(`\b(?:device_gone|device_not_ready|stale_attachment)\b`), "userErrors.simulatorDisconnected"},
	{regexp.MustCompile(`\bdevice_in_use\b`), "userErrors.simulatorInUse"},
	{regexp.MustCompile(`\battachment_limit\b`), "userErrors.simulatorLimit"},
	{regexp.MustCompile(`\bunsupported_capability\b`), "userErrors.simulatorUnsupported"},
	{regexp.MustCompile(`\boutcome_unknown\b`), "userErrors.simulatorOutcomeUnknown"},
}
var filePermissionRule = userErrorRule{regexp.MustCompile(`(?i): (?:permission denied|access is denied)\.?$`), "fileErrors.permissionDenied"}
var gitRemoteRules = []userErrorRule{
	{regexp.MustCompile(`\bGIT_TRACKING_BRANCH_NAME_EXISTS\b`), "sourceControl.trackingBranchNameExists"},
	{regexp.MustCompile(`\b(?:EACCES|EPERM)\b`), "fileErrors.permissionDenied"},
	{regexp.MustCompile(`(?i)could not resolve|unable to access.*(?:connect|timed out)|connection (?:refused|reset|timed out)|network is unreachable|ETIMEDOUT|ENOTFOUND`), "sourceControl.notifications.networkFailure"},
	{regexp.MustCompile(`(?i)authentication failed|could not read (?:Username|Password)|remote:[^\r\n]*(?:permission[^\r\n]*denied|access denied)|permission denied \((?:publickey|password|keyboard-interactive|hostbased|gssapi-with-mic|gssapi-keyex|none)(?:,\s*(?:publickey|password|keyboard-interactive|hostbased|gssapi-with-mic|gssapi-keyex|none))*\)|HTTP[^\r\n]*403`), "sourceControl.notifications.authFailure"},
	{regexp.MustCompile(`(?i)permission denied|access denied`), "fileErrors.permissionDenied"},
	{regexp.MustCompile(`(?i)protected branch|pre-receive hook declined|repository rule`), "sourceControl.notifications.policyRejected"},
	{regexp.MustCompile(`(?i)not possible to fast-forward|cannot fast-forward`), "sourceControl.notifications.fastForwardFailed"},
	{regexp.MustCompile(`(?i)non-fast-forward|fetch first`), "sourceControl.notifications.pushRejected"},
}

// chatSendRules explain why a Chat turn could not start. A failed launch
// reports a missing executable, which the generic rules read as a missing file.
var chatSendRules = []userErrorRule{
	{regexp.MustCompile(`\bPROVIDER_SESSION_OCCUPIED\b|\bCHAT_WRITER_CONFLICT\b`), "userErrors.chatSessionOccupied"},
	{regexp.MustCompile(`\bPROVIDER_SESSION_ARCHIVED\b|(?i) is archived\b`), "userErrors.chatSessionArchived"},
	{regexp.MustCompile(`\bPROVIDER_SESSION_MISSING\b`), "userErrors.chatSessionMissing"},
	{regexp.MustCompile(`\bPROVIDER_MODEL_UNAVAILABLE\b`), "userErrors.chatModelUnavailable"},
	{regexp.MustCompile(`\bMCP_[A-Z_]+\b`), "userErrors.chatMcp"},
	{regexp.MustCompile(`(?i)executable file not found|fork/exec|exec format error|Codex executable`), "userErrors.chatProviderLaunch"},
}
var userErrorRules = []userErrorRule{
	{regexp.MustCompile(`\bCHAT_ATTACHMENT_UNAVAILABLE\b`), "userErrors.attachmentUnavailable"},
	{regexp.MustCompile(`\bCHAT_MOVE_ATTACHMENTS_BOUND\b`), "chat.attachmentsMoveBlocked"},
	{regexp.MustCompile(`\bCHAT_MOVE_CONTEXT_BOUND\b`), "chat.worktreeMoveBlocked"},
	{regexp.MustCompile(`\bCHAT_CHECKOUT_PENDING\b`), "chat.checkoutPending"},
	{regexp.MustCompile(`\bGIT_SWITCH_CHAT_RUNNING\b`), "chat.switchChatRunning"},
	{regexp.MustCompile(`\bGIT_SWITCH_OPERATION\b`), "chat.switchOperation"},
	{regexp.MustCompile(`\bGIT_SWITCH_DETACHED\b`), "chat.switchDetached"},
	{regexp.MustCompile(`\bGIT_SWITCH_CONFLICT\b`), "chat.switchConflict"},
	{regexp.MustCompile(`\bGIT_BRANCH_MISSING\b`), "chat.branchMissing"},
	{regexp.MustCompile(`\bGIT_BRANCH_OCCUPIED\b`), "sourceControl.checkedOut"},
	{regexp.MustCompile(`\bGIT_TRACKING_BRANCH_NAME_EXISTS\b`), "sourceControl.trackingBranchNameExists"},
	{regexp.MustCompile(`\bCHAT_FOLDER_UNAVAILABLE\b`), "userErrors.chatFolder"},
	{regexp.MustCompile(`\bPROVIDER_SECRET_UNAVAILABLE\b`), "userErrors.providerSecretUnavailable"},
	{regexp.MustCompile(`\bCHAT_DRAFT_FILES_DIRTY\b`), "chat.draftFilesDirty"},
	{regexp.MustCompile(`\bFILE_ENTRY_EXISTS\b`), "fileExplorer.entryExists"},
	{regexp.MustCompile(`\bCHAT_VIEW_FILES_DIRTY\b`), "navigation.blockerDirtyDraft"},
	{regexp.MustCompile(`\bSERVICE_STOP_TIMEOUT\b`), "userErrors.serviceStopTimeout"},
	{regexp.MustCompile(`\bPROJECT_REMOVE_RUNNING\b`), "userErrors.projectRunningChanged"},
	{regexp.MustCompile(`\bCHAT_PLAN_UNAVAILABLE\b|This plan is no longer available`), "userErrors.planUnavailable"},
	{regexp.MustCompile(`\bPLUGIN_DISABLED\b|Enable its plugin in Settings`), "userErrors.pluginDisabled"},
	{regexp.MustCompile(`\bPLUGIN_NATIVE_COMMAND_CONFLICT\b|Invoke the Hearth skill in a separate message`), "userErrors.pluginConflict"},
	{regexp.MustCompile(`\bPLUGIN_CLI_UNAVAILABLE\b`), "userErrors.pluginCliUnavailable"},
	{regexp.MustCompile(`\bREMOTE_OUTCOME_UNKNOWN\b|Waiting for confirmation of the submitted message\.`), "userErrors.outcomeUnknown"},
	{regexp.MustCompile(`\bREMOTE_PLATFORM_UNSUPPORTED\b`), "ssh.relayMessages.REMOTE_PLATFORM_UNSUPPORTED"},
	{regexp.MustCompile(`\bREMOTE_DISK_FULL\b`), "ssh.relayMessages.REMOTE_DISK_FULL"},
	{regexp.MustCompile(`\bREMOTE_HOME_UNWRITABLE\b`), "ssh.relayMessages.REMOTE_HOME_UNWRITABLE"},
	{regexp.MustCompile(`\bREMOTE_HOME_NOEXEC\b`), "ssh.relayMessages.REMOTE_HOME_NOEXEC"},
	{regexp.MustCompile(`\bREMOTE_SERVICE_START_FAILED\b`), "ssh.relayMessages.REMOTE_SERVICE_START_FAILED"},
	{regexp.MustCompile(`\bREMOTE_SERVICE_STOP_FAILED\b`), "ssh.relayMessages.REMOTE_SERVICE_STOP_FAILED"},
	{regexp.MustCompile(`\bREMOTE_SERVICE_NEWER\b`), "ssh.relayMessages.REMOTE_SERVICE_NEWER"},
	{regexp.MustCompile(`\bSSH_CONFIG_UNREADABLE\b`), "userErrors.sshConfigUnreadable"},
	{regexp.MustCompile(`\bSSH_HOST_UNRESOLVED\b`), "userErrors.sshHostUnresolved"},
	{regexp.MustCompile(`\bSSH_CONNECTION_REFUSED\b`), "userErrors.sshRefused"},
	{regexp.MustCompile(`\bSSH_HOST_UNREACHABLE\b`), "userErrors.sshUnreachable"},
	{regexp.MustCompile(`\bREMOTE_SERVICE_UNRESPONSIVE\b`), "ssh.relayMessages.REMOTE_SERVICE_UNRESPONSIVE"},
	{regexp.MustCompile(`\bREMOTE_RELAY_UPGRADE_PENDING\b`), "ssh.relayMessages.REMOTE_RELAY_UPGRADE_PENDING"},
	{regexp.MustCompile(`\bREMOTE_RELAY_UPGRADE_REQUIRED\b`), "ssh.relayMessages.REMOTE_RELAY_UPGRADE_REQUIRED"},
	{regexp.MustCompile(`\bREMOTE_HANDSHAKE_TIMEOUT\b`), "ssh.relayMessages.REMOTE_HANDSHAKE_TIMEOUT"},
	{regexp.MustCompile(`\bPROVIDER_NOT_READY\b`), "providerErrors.unavailable"},
	{regexp.MustCompile(`\bPROVIDER_OUTDATED\b`), "providerErrors.outdated"},
	{regexp.MustCompile(`\bPROVIDER_DISABLED\b`), "providerErrors.disabled"},
	{regexp.MustCompile(`\bPROVIDER_NOT_FOUND\b`), "providerErrors.missing"},
	{regexp.MustCompile(`\bPROVIDER_ACCOUNT_REMOVED\b`), "chatResponse.accountRemoved"},
	{regexp.MustCompile(`\bCHAT_IMAGE_(?:LIMIT|COUNT|SIZE)\b`), "chatComposer.imageLimit"},
	{regexp.MustCompile(`\bCHAT_IMAGE_TYPE\b`), "userErrors.imageType"},
	{regexp.MustCompile(`\bCHAT_FILE_SIZE\b`), "userErrors.fileSize"},
	{regexp.MustCompile(`\bCHAT_ATTACHMENT_UPLOAD_SIZE\b`), "userErrors.attachmentUploadSize"},
	{regexp.MustCompile(`\bCHAT_ATTACHMENT_UPLOAD_LOST\b`), "userErrors.attachmentUploadLost"},
	{regexp.MustCompile(`\bCHAT_ARCHIVE_BUSY\b`), "userErrors.archiveBusy"},
	{regexp.MustCompile(`\bCHAT_ARCHIVE_SESSION_OCCUPIED\b`), "userErrors.archiveSessionOccupied"},
	{regexp.MustCompile(`\bSSH_HOST_KEY_CHANGED\b`), "userErrors.hostKeyChanged"},
	{regexp.MustCompile(`\bSSH_HOST_KEY_REJECTED\b`), "userErrors.hostKey"},
	{regexp.MustCompile(`\bSSH_FORWARD_PORT_UNAVAILABLE\b`), "userErrors.forwardPort"},
	{regexp.MustCompile(`\bPROJECT_CLONE_FAILED\b`), "userErrors.clone"},
	{regexp.MustCompile(`\bPROJECT_CLONE_TIMEOUT\b`), "userErrors.cloneTimeout"},
	{regexp.MustCompile(`\bPROJECT_(?:CLONE_DESTINATION|CREATE_TARGET)_NOT_EMPTY\b`), "userErrors.projectTarget"},
	{regexp.MustCompile(`\bPROJECT_(?:CLONE_DESTINATION|CREATE_PARENT|CREATE_TARGET|PATH)_UNAVAILABLE\b`), "userErrors.project"},
	{regexp.MustCompile(`\bREMOTE_REPOSITORY_REQUIRED\b`), "userErrors.repositoryRequired"},
	{regexp.MustCompile(`\bGIT_UNAVAILABLE\b`), "userErrors.gitMissing"},
	{regexp.MustCompile(`\b(?:SSH_AUTHENTICATION_CANCELED|SSH_PASSWORDLESS_CANCELED|REMOTE_REQUEST_CANCELED|CHAT_SUBMISSION_CANCELLED)\b`), "userErrors.cancelled"},
	{regexp.MustCompile(`(?i)\b(?:SSH_AUTHENTICATION_[A-Z_]+|AUTHENTICATION_FAILED|UNAUTHORIZED)\b|invalid[_ ]api[_ ]key|authentication failed|HTTP\s+401\b`), "userErrors.auth"},
	{regexp.MustCompile(`(?i)\b(?:RATE_LIMIT[A-Z_]*|RESOURCE_EXHAUSTED)\b|rate limit|too many requests|HTTP\s+429\b`), "userErrors.rateLimit"},
	{regexp.MustCompile(`\b(?:EACCES|EPERM|SQLITE_PERM|SQLITE_READONLY)\b`), "fileErrors.permissionDenied"},
	{regexp.MustCompile(`\b(?:ENOSPC|SQLITE_FULL)\b`), "fileErrors.diskFull"},
	{regexp.MustCompile(`\b(?:GIT_SWITCH_RUNNING|CHAT_(?:BRANCH_BUSY|DRAFT_BUSY|PLAN_BUSY|REQUEST_PENDING|WRITER_CONFLICT)|TERMINAL_SERVICE_BUSY|REMOTE_BUSY|SSH_PASSWORDLESS_BUSY)\b`), "userErrors.busy"},
	{regexp.MustCompile(`\b(?:GIT_CHANGE_STALE|GIT_OPERATION_CHANGED|CHAT_EDIT_STALE|CHAT_DRAFT_REVISION_CONFLICT|CHAT_THREAD_CHANGED|CHAT_VERSION_CHANGED)\b`), "userErrors.stale"},
	{regexp.MustCompile(`\bGIT_CHANGE_PARTIAL\b`), "userErrors.gitChangePartial"},
	{regexp.MustCompile(`(?i)Author identity unknown|unable to auto-detect email address`), "userErrors.gitIdentity"},
	{regexp.MustCompile(`(?i)\bCONFLICT\b|unmerged files|resolve your current index`), "userErrors.gitConflict"},
	{regexp.MustCompile(`\bTERMINAL_CWD_UNAVAILABLE\b`), "terminalErrors.directoryUnavailable"},
	{regexp.MustCompile(`\bTERMINAL_SPAWN_FAILED\b`), "terminalErrors.startFailed"},
	{regexp.MustCompile(`\bTERMINAL_(?:SESSION_NOT_FOUND|RECOVERY_UNAVAILABLE)\b`), "terminalErrors.sessionMissing"},
	{regexp.MustCompile(`\bTERMINAL_NOT_WRITABLE\b`), "terminalErrors.notWritable"},
	{regexp.MustCompile(`\bSCRIPT_NOT_RUNNING\b`), "scripts.state.stopped"},
	{regexp.MustCompile(`\bTERMINAL_TARGET_UNAVAILABLE\b`), "terminalErrors.targetUnavailable"},
	{regexp.MustCompile(`\bTERMINAL_SNAPSHOT_TOO_LARGE\b`), "terminalErrors.snapshotTooLarge"},
	{regexp.MustCompile(`\bTERMINAL_AGENT_NOT_READY\b`), "annotation.agentNotReady"},
	{regexp.MustCompile(`\bTERMINAL_AGENT_HOOKS_DISABLED\b`), "annotation.hooksRequired"},
	{regexp.MustCompile(`\bTERMINAL_ANNOTATION_TOO_LARGE\b`), "annotation.tooLong"},
	{regexp.MustCompile(`\bTERMINAL_[A-Z_]+\b`), "terminalErrors.unavailable"},
	{regexp.MustCompile(`\bENOENT\b`), "fileErrors.missing"},
	{regexp.MustCompile(`\bWORKTREE_(?:NOT_AVAILABLE|NOT_FOUND)\b`), "worktreeErrors.unavailable"},
	{regexp.MustCompile(`(?i)\b(?:ECONNRESET|ECONNREFUSED|ETIMEDOUT|ENOTFOUND|EPIPE|SSH_CONNECTION_LOST)\b|Failed to fetch|network error`), "userErrors.network"},
	{regexp.MustCompile(`\b(?:SSH|REMOTE)_[A-Z_]+\b`), "userErrors.ssh"},
}

// UserError formats only curated messages. Raw host errors and credentials never
// cross this presentation boundary; callers retain the original error for retry.
func (t Translator) UserError(reason error, fallback string) string {
	rules := userErrorRules
	if strings.HasPrefix(fallback, "userErrors.simulator") {
		rules = append(append([]userErrorRule{}, simulatorRules...), rules...)
	} else if fallback == "userErrors.files" {
		rules = append([]userErrorRule{filePermissionRule}, rules...)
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
		return t.sshKeyUnprotected(typed.Details)
	}
	safe := []string{fallback, "editor.saveConflict", "planUi.implementationFailed", "chatComposer.draftBusy", "chatComposer.imageLimit", "chatComposer.fileLimit", "chatFileLink.notFound", "browser.annotationScreenshotRequired", "browser.annotationNoActiveAgent", "browser.annotationSendFailed"}
	for _, rule := range rules {
		safe = append(safe, rule.key)
	}
	for _, key := range safe {
		if translated := catalog.Format(t.Locale, key, nil); message == translated {
			return translated
		}
	}
	for _, rule := range rules {
		if rule.pattern.MatchString(code + " " + message) {
			return catalog.Format(t.Locale, rule.key, nil)
		}
	}
	return catalog.Format(t.Locale, fallback, nil)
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

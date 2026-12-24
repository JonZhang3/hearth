package main

import "strings"

// Only operations that may launch a local executable wait for the shell probe.
func needsStartupPath(method string) bool {
	switch method {
	case "provider.list", "provider.applicationSettings.get", "provider.backgroundActivity.report", "provider.hostPower.update",
		"provider.cancelCommitMessageGeneration", "provider.piModels.get", "provider.piModels.save", "provider.openCodeProviders.get", "provider.openCodeProviders.save", "git.unwatch":
		return false
	case "chat.providerHistory.list", "chat.providerHistory.preview", "chat.providerHistory.import", "chat.branch.create", "chat.message.rewind", "chat.side.create", "chat.files.search", "chat.skills.list", "chat.mcp.status", "chat.thread.compact", "chat.suggestion.get", "chat.session.retry", "chat.turn.start", "chat.checkout.prepare", "chat.queue.action", "chat.manage", "chat.providerSession.unarchive", "chat.provider.prewarm", "terminal.attach",
		"project.add", "project.create", "project.clone", "project.remove", "project.remove.inspect",
		"project.refresh", "project.host.add", "project.host.bind", "project.host.sync", "project.host.unbind", "worktree.createOptions", "worktree.references.search",
		"worktree.create", "worktree.remove", "worktree.remove.inspect", "worktree.detach", "worktree.detach.inspect", "worktree.update",
		"sshPasswordless.configure", "sshPasswordless.revoke", "sshForward.create", "sshForward.ports", "sshForward.gateway", "project.host.browse", "sshConnection.connect", "sshConnection.trust", "script.discover", "files.renameEntry", "files.searchChatPaths":
		return true
	}
	return strings.HasPrefix(method, "provider.") || strings.HasPrefix(method, "git.") || strings.HasPrefix(method, "sshService.")
}

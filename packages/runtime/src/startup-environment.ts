const immediateProviderReads = new Set([
  'provider.list',
  'provider.applicationSettings.get',
  'provider.accounts.usage.list',
  'provider.backgroundActivity.report',
  'provider.hostPower.update',
]);
const environmentRequests = new Set([
  'project.refreshAll',
  'project.add',
  'project.clone',
  'project.create',
  'project.sync',
  'project.remove',
  'project.host.add',
  'project.host.bind',
  'project.host.sync',
  'workspace.createOptions',
  'workspace.create',
  'workspace.remove',
  'workspace.detach',
  'workspace.references.search',
  'script.discover',
  'script.run',
  'terminal.providerTab.create',
  'notebook.runPythonCell',
  'files.renameEntry',
  'sshPasswordless.start',
  'sshTarget.resolve',
  'workspace.remove.inspect',
  'sshConnection.connect',
  'sshForward.create',
  'browser.network.prepare',
  'project.host.browse',
  'chat.turn.start',
  'chat.queue.action',
  'chat.branch.create',
  'chat.manage',
  'chat.action',
  'chat.agents.create',
  'chat.agents.prompt',
  'chat.agents.action',
  'chat.providerHistory.list',
  'chat.providerHistory.preview',
  'chat.providerHistory.import',
  'chat.sessionAccess.inspect',
  'chat.archived.delete',
]);

/** Readiness is local to tool operations; workbench snapshots never wait for login-shell discovery. */
export function needsStartupEnvironment(method: string): boolean {
  if (method.startsWith('provider.')) return !immediateProviderReads.has(method);
  if (method.startsWith('git.') || method.startsWith('plugins.')) return true;
  if (method.startsWith('simulator.')) return method !== 'simulator.preferences';
  return environmentRequests.has(method);
}

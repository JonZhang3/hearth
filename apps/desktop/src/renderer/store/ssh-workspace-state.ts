import { desktopI18n } from '../i18n';
import { create } from 'zustand';
import type { SshConnectionEvent, SshConnectionState } from '@hearth/contracts';

type SshError = { code: string; message: string };
type WorkspaceError = { connectionProfileId: string; error: SshError };

/** Keeps host failures outside the active content area and scoped to their owning Workspace. */
export const useSshWorkspaceState = create<{
  connections: Record<string, SshConnectionState>;
  workspaceErrors: Record<string, WorkspaceError>;
  checkingWorkspaces: Record<string, boolean>;
  authenticationHosts: Record<string, number>;
  setChecking(workspaceId: string, checking: boolean): void;
  receive(event: SshConnectionEvent): void;
}>((set) => ({
  connections: {},
  workspaceErrors: {},
  checkingWorkspaces: {},
  authenticationHosts: {},
  setChecking(workspaceId, checking) {
    set((state) => {
      const checkingWorkspaces = { ...state.checkingWorkspaces };
      if (checking) checkingWorkspaces[workspaceId] = true;
      else delete checkingWorkspaces[workspaceId];
      return { checkingWorkspaces };
    });
  },
  receive(event) {
    if (event.type === 'ssh.connection') {
      set((state) => {
        const workspaceErrors = { ...state.workspaceErrors };
        if (event.state.status === 'connected')
          for (const [id, value] of Object.entries(workspaceErrors))
            if (value.connectionProfileId === event.state.connectionProfileId)
              delete workspaceErrors[id];
        return {
          connections: { ...state.connections, [event.state.connectionProfileId]: event.state },
          workspaceErrors,
        };
      });
    } else if (event.type === 'ssh.workspace.status') {
      set((state) => {
        const workspaceErrors = { ...state.workspaceErrors };
        if (event.error)
          workspaceErrors[event.workspaceId] = {
            connectionProfileId: event.connectionProfileId,
            error: { ...event.error, message: sshErrorMessage(event.error) },
          };
        else delete workspaceErrors[event.workspaceId];
        const checkingWorkspaces = { ...state.checkingWorkspaces };
        if (event.checking === true) checkingWorkspaces[event.workspaceId] = true;
        else if (event.checking === false) delete checkingWorkspaces[event.workspaceId];
        return { workspaceErrors, checkingWorkspaces };
      });
    }
  },
}));

/** Allows authentication only while an explicitly requested host operation is pending. */
export async function withSshAuthentication<T>(
  connectionProfileId: string | readonly string[],
  operation: () => Promise<T>,
): Promise<T> {
  const hostIds = new Set(
    typeof connectionProfileId === 'string' ? [connectionProfileId] : connectionProfileId,
  );
  useSshWorkspaceState.setState((state) => {
    const authenticationHosts = { ...state.authenticationHosts };
    for (const id of hostIds) authenticationHosts[id] = (authenticationHosts[id] ?? 0) + 1;
    return { authenticationHosts };
  });
  try {
    return await operation();
  } finally {
    useSshWorkspaceState.setState((state) => {
      const authenticationHosts = { ...state.authenticationHosts };
      for (const id of hostIds) {
        const remaining = (authenticationHosts[id] ?? 1) - 1;
        if (remaining > 0) authenticationHosts[id] = remaining;
        else delete authenticationHosts[id];
      }
      return { authenticationHosts };
    });
  }
}

/** Electron prefixes rejected IPC messages; match the runtime code rather than that wrapper. */
export function isSshWorkspaceError(message: string | undefined): boolean {
  if (!message) return false;
  if (/\b(?:SSH|REMOTE)_[A-Z0-9_]+\b/.test(message)) return true;
  const { connections, workspaceErrors } = useSshWorkspaceState.getState();
  return [
    ...Object.values(connections).map((state) => state.error),
    ...Object.values(workspaceErrors).map((state) => state.error),
  ].some((error) => error?.message && message.includes(error.message));
}

/** Localizes relay lifecycle errors while retaining unrelated host diagnostics. */
export function sshErrorMessage(reason: unknown): string {
  const value = reason as { code?: string; message?: string } | null;
  const message = value?.message ?? String(reason);
  for (const code of [
    'REMOTE_SERVICE_UNRESPONSIVE',
    'REMOTE_RELAY_UPGRADE_PENDING',
    'REMOTE_RELAY_UPGRADE_REQUIRED',
    'REMOTE_HANDSHAKE_TIMEOUT',
  ] as const)
    if (value?.code === code || message.includes(code))
      return desktopI18n.t(`ssh.relayMessages.${code}`);
  return message;
}

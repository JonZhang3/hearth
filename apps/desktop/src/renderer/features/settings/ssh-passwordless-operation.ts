import type {
  SshConnectionEvent,
  SshPasswordlessStart,
  SshPasswordlessAuthorization,
} from '@hearth/contracts';
import { withSshAuthentication } from '../../store/ssh-workspace-state';

/** Subscribes before starting, retaining authentication ownership until the long operation finishes. */
export async function runSshPasswordlessOperation(
  input: SshPasswordlessStart,
  onStarted: (operationId: string) => void,
): Promise<SshPasswordlessAuthorization[]> {
  return withSshAuthentication(input.id, async () => {
    let operationId: string | undefined;
    let finish:
      ((event: Extract<SshConnectionEvent, { type: 'ssh.passwordless' }>) => void) | undefined;
    const early = new Map<string, Extract<SshConnectionEvent, { type: 'ssh.passwordless' }>>();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const stop = window.hearth.sshTargets.onConnectionEvent((event) => {
      if (event.type !== 'ssh.passwordless' || !event.operationId) return;
      if (!operationId) early.set(event.operationId, event);
      else if (event.operationId === operationId) finish?.(event);
    });
    try {
      const result = await window.hearth.sshTargets.startPasswordless(input);
      operationId = result.operationId;
      const completed = new Promise<SshPasswordlessAuthorization[]>((resolve, reject) => {
        finish = (event) => {
          const failed = event.authorizations.find(
            (authorization) =>
              authorization.connectionProfileId === input.id &&
              authorization.operationId === event.operationId &&
              (authorization.status === 'failed' || authorization.status === 'revoke-failed') &&
              (!input.authorizationId || authorization.id === input.authorizationId),
          );
          if (failed?.error) reject(new Error(failed.error.message));
          else resolve(event.authorizations);
        };
        timer = setTimeout(() => {
          void window.hearth.sshTargets
            .cancelPasswordless(result.operationId)
            .catch(() => undefined);
          reject(new Error('SSH_PASSWORDLESS_TIMEOUT'));
        }, 20 * 60_000);
      });
      onStarted(operationId);
      const alreadyFinished = early.get(operationId);
      early.clear();
      if (alreadyFinished) finish!(alreadyFinished);
      return await completed;
    } finally {
      if (timer) clearTimeout(timer);
      stop();
    }
  });
}

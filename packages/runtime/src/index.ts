import {
  RUNTIME_PROTOCOL_VERSION,
  type RuntimeInstanceId,
  type RuntimeReadyEvent,
} from '@hearth/contracts';

/**
 * Creates the first event emitted by a newly started runtime process.
 */
export function createRuntimeReadyEvent(runtimeInstanceId: RuntimeInstanceId): RuntimeReadyEvent {
  return {
    type: 'runtime.ready',
    protocolVersion: RUNTIME_PROTOCOL_VERSION,
    runtimeInstanceId,
  };
}

export * from './host';
export * from './browser-local-server-manager';
export * from './chat-manager';
export * from './file-manager';
export * from './git-manager';
export * from './agent-session-bridge';
export * from './provider-adapter';
export * from './provider-registry';
export * from './process-supervisor';
export * from './rpc-server';
export * from './storage';
export * from './session-store';
export * from './ssh-config';
export * from './ssh-target-manager';
export * from './terminal-manager';
export * from './worktree-manager';

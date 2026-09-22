import type { ProviderKind, RuntimeError } from '@hearth/contracts';

export class HearthRuntimeError extends Error {
  readonly code: string;
  readonly retryable: boolean;
  readonly provider?: ProviderKind;
  readonly details?: Readonly<Record<string, unknown>>;

  constructor(
    code: string,
    message: string,
    retryable = false,
    provider?: ProviderKind,
    details?: Readonly<Record<string, unknown>>,
  ) {
    super(message);
    this.name = 'HearthRuntimeError';
    this.code = code;
    this.retryable = retryable;
    this.provider = provider;
    this.details = details;
  }
}

/** Converts unknown failures into a structured-clone-safe RPC error. */
export function toRuntimeError(error: unknown): RuntimeError {
  if (error instanceof HearthRuntimeError) {
    return {
      code: error.code,
      message: error.message,
      retryable: error.retryable,
      ...(error.provider ? { provider: error.provider } : {}),
      ...(error.details ? { details: { ...error.details } } : {}),
    };
  }
  return {
    code: 'RUNTIME_INTERNAL_ERROR',
    message: error instanceof Error ? error.message : String(error),
    retryable: false,
  };
}

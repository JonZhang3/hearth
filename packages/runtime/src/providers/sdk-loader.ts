/** Coalesces first use across adapters and permits retry after a failed module load. */
export function createSdkLoader<T>(importModule: () => Promise<T>): () => Promise<T> {
  let loading: Promise<T> | undefined;
  return () => {
    if (!loading) {
      loading = Promise.resolve()
        .then(importModule)
        .catch((error) => {
          loading = undefined;
          throw error;
        });
    }
    return loading;
  };
}

export const loadClaudeSdk = createSdkLoader(() => import('@anthropic-ai/claude-agent-sdk'));
export const loadOpenCodeSdk = createSdkLoader(() => import('@opencode-ai/sdk/v2/client'));

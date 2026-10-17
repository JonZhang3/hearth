/** Canonical user-facing invocation; native Provider spellings remain adapter-owned. */
export function pluginInvocation(pluginName: string, componentName: string): string {
  return `hearth-${pluginName}:${componentName}`;
}

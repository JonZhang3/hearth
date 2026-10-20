import type { AgentActivity } from '@hearth/contracts';

/** Shared semantic colors for Sidebar activity indicators and tab status rings. */
export const agentActivityColor: Record<AgentActivity, string> = {
  idle: 'text-muted-foreground',
  unknown: 'text-muted-foreground',
  connecting: 'text-sky-600 dark:text-sky-300/80',
  working: 'text-sky-600 dark:text-sky-300/80',
  'waiting-permission': 'text-amber-600 dark:text-amber-300/90',
  'waiting-input': 'text-amber-600 dark:text-amber-300/90',
  'plan-ready': 'text-violet-600 dark:text-violet-300/90',
  done: 'text-emerald-600 dark:text-emerald-300/90',
  failed: 'text-destructive',
  interrupted: 'text-orange-600 dark:text-orange-300/90',
};

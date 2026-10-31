import type { ReactNode } from 'react';

export type ToastId = string | number;
export type ToastType = 'default' | 'success' | 'error' | 'warning' | 'info';

/** Options shared by Hearth notifications; durations are measured only while displayed. */
export interface ToastOptions {
  id?: ToastId;
  description?: ReactNode;
  duration?: number;
  action?: { label: ReactNode; onClick: () => void };
}

export interface ToastRecord extends ToastOptions {
  id: ToastId;
  title: ReactNode;
  type: ToastType;
  revision: number;
}

interface Clock {
  now: () => number;
  schedule: (callback: () => void, delay: number) => () => void;
}

const clock: Clock = {
  now: () => performance.now(),
  schedule: (callback, delay) => {
    const timer = setTimeout(callback, delay);
    return () => clearTimeout(timer);
  },
};

/** Owns lifetimes outside React so moving the portal cannot restart a notification. */
export function createToastStore(time: Clock = clock) {
  let records: readonly ToastRecord[] = [];
  const budgets = new Map<ToastId, { remaining: number; since?: number }>();
  const listeners = new Set<() => void>();
  let sequence = 0;
  let hosts = 0;
  let paused = false;
  let cancelTimer: (() => void) | undefined;

  function settle() {
    cancelTimer?.();
    cancelTimer = undefined;
    const now = time.now();
    for (const budget of budgets.values()) {
      if (budget.since !== undefined) budget.remaining -= now - budget.since;
      budget.since = undefined;
    }
  }

  function schedule() {
    if (!hosts || paused) return;
    let delay = Infinity;
    for (const record of records.slice(0, 3)) {
      const budget = budgets.get(record.id)!;
      budget.since = time.now();
      delay = Math.min(delay, budget.remaining);
    }
    if (Number.isFinite(delay)) {
      cancelTimer = time.schedule(
        () => {
          settle();
          records = records.filter((record) => {
            if (budgets.get(record.id)!.remaining > 0) return true;
            budgets.delete(record.id);
            return false;
          });
          publish();
        },
        Math.max(0, delay),
      );
    }
  }

  function publish() {
    schedule();
    for (const listener of listeners) listener();
  }

  function show(type: ToastType, title: ReactNode, options: ToastOptions = {}) {
    settle();
    const revision = ++sequence;
    const id = options.id ?? `toast-${revision}`;
    const record = { ...options, id, title, type, revision };
    const index = records.findIndex((item) => item.id === id);
    records =
      index < 0 ? [record, ...records] : records.map((item) => (item.id === id ? record : item));
    const duration = options.duration ?? 4000;
    budgets.set(id, { remaining: duration > 0 ? duration : Infinity });
    publish();
    return id;
  }

  const dismiss = (id?: ToastId) => {
    settle();
    records = id === undefined ? [] : records.filter((record) => record.id !== id);
    if (id === undefined) budgets.clear();
    else budgets.delete(id);
    publish();
  };

  return {
    getSnapshot: () => records,
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    attach: () => {
      settle();
      hosts++;
      schedule();
      return () => {
        settle();
        hosts--;
        schedule();
      };
    },
    setPaused: (value: boolean) => {
      if (paused === value) return;
      settle();
      paused = value;
      schedule();
    },
    toast: Object.assign(
      (title: ReactNode, options?: ToastOptions) => show('default', title, options),
      {
        success: (title: ReactNode, options?: ToastOptions) => show('success', title, options),
        error: (title: ReactNode, options?: ToastOptions) => show('error', title, options),
        warning: (title: ReactNode, options?: ToastOptions) => show('warning', title, options),
        info: (title: ReactNode, options?: ToastOptions) => show('info', title, options),
        dismiss,
      },
    ),
  };
}

export const toastStore = createToastStore();
export const toast = toastStore.toast;
